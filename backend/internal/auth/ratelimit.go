// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// AuthLimiterConfig holds the per-dimension limits for auth endpoints.
type AuthLimiterConfig struct {
	LoginIPLimit      int
	LoginIPWindow     time.Duration
	LoginEmailLimit   int
	LoginEmailWindow  time.Duration
	SignupIPLimit     int
	SignupIPWindow    time.Duration
	SignupEmailLimit  int
	SignupEmailWindow time.Duration
	// Recovery reset (Stage 0.4): a password-reset attempt is the
	// offline-attacker surface for recovery codes, so it is strict —
	// 5 per IP per 15 minutes and 5 per email per hour by default.
	RecoveryResetIPLimit     int
	RecoveryResetIPWindow    time.Duration
	RecoveryResetEmailLimit  int
	RecoveryResetEmailWindow time.Duration
	// Recovery-code generation (authenticated, current password
	// required) is likewise strict: regenerating destroys the old
	// unused set, so a stolen session cannot rotate codes freely.
	RecoveryGenerateIPLimit     int
	RecoveryGenerateIPWindow    time.Duration
	RecoveryGenerateEmailLimit  int
	RecoveryGenerateEmailWindow time.Duration
}

// DefaultAuthLimiterConfig returns sensible MVP limits: login is allowed
// 10 attempts per IP and 5 per email per 5 minutes; signup 10 per IP and
// 5 per email per hour.
func DefaultAuthLimiterConfig() AuthLimiterConfig {
	return AuthLimiterConfig{
		LoginIPLimit:      10,
		LoginIPWindow:     5 * time.Minute,
		LoginEmailLimit:   5,
		LoginEmailWindow:  5 * time.Minute,
		SignupIPLimit:     10,
		SignupIPWindow:    time.Hour,
		SignupEmailLimit:  5,
		SignupEmailWindow: time.Hour,

		RecoveryResetIPLimit:     5,
		RecoveryResetIPWindow:    15 * time.Minute,
		RecoveryResetEmailLimit:  5,
		RecoveryResetEmailWindow: time.Hour,

		RecoveryGenerateIPLimit:     5,
		RecoveryGenerateIPWindow:    time.Hour,
		RecoveryGenerateEmailLimit:  5,
		RecoveryGenerateEmailWindow: time.Hour,
	}
}

func (c AuthLimiterConfig) withDefaults() AuthLimiterConfig {
	d := DefaultAuthLimiterConfig()
	if c.LoginIPLimit <= 0 {
		c.LoginIPLimit = d.LoginIPLimit
	}
	if c.LoginIPWindow <= 0 {
		c.LoginIPWindow = d.LoginIPWindow
	}
	if c.LoginEmailLimit <= 0 {
		c.LoginEmailLimit = d.LoginEmailLimit
	}
	if c.LoginEmailWindow <= 0 {
		c.LoginEmailWindow = d.LoginEmailWindow
	}
	if c.SignupIPLimit <= 0 {
		c.SignupIPLimit = d.SignupIPLimit
	}
	if c.SignupIPWindow <= 0 {
		c.SignupIPWindow = d.SignupIPWindow
	}
	if c.SignupEmailLimit <= 0 {
		c.SignupEmailLimit = d.SignupEmailLimit
	}
	if c.SignupEmailWindow <= 0 {
		c.SignupEmailWindow = d.SignupEmailWindow
	}
	if c.RecoveryResetIPLimit <= 0 {
		c.RecoveryResetIPLimit = d.RecoveryResetIPLimit
	}
	if c.RecoveryResetIPWindow <= 0 {
		c.RecoveryResetIPWindow = d.RecoveryResetIPWindow
	}
	if c.RecoveryResetEmailLimit <= 0 {
		c.RecoveryResetEmailLimit = d.RecoveryResetEmailLimit
	}
	if c.RecoveryResetEmailWindow <= 0 {
		c.RecoveryResetEmailWindow = d.RecoveryResetEmailWindow
	}
	if c.RecoveryGenerateIPLimit <= 0 {
		c.RecoveryGenerateIPLimit = d.RecoveryGenerateIPLimit
	}
	if c.RecoveryGenerateIPWindow <= 0 {
		c.RecoveryGenerateIPWindow = d.RecoveryGenerateIPWindow
	}
	if c.RecoveryGenerateEmailLimit <= 0 {
		c.RecoveryGenerateEmailLimit = d.RecoveryGenerateEmailLimit
	}
	if c.RecoveryGenerateEmailWindow <= 0 {
		c.RecoveryGenerateEmailWindow = d.RecoveryGenerateEmailWindow
	}
	return c
}

type rateWindow struct {
	start  time.Time
	count  int
	window time.Duration
}

// AuthLimiter is an in-memory fixed-window rate limiter for the auth
// endpoints, keyed separately by client IP and by (normalized) email.
//
// Limitation (MVP): state is per-process memory. It is not shared between
// replicas and resets on restart. A shared store (e.g. Postgres or Redis)
// is the follow-up if Pagr ever runs multi-instance.
type AuthLimiter struct {
	mu       sync.Mutex
	cfg      AuthLimiterConfig
	now      func() time.Time
	attempts map[string]*rateWindow
}

// NewAuthLimiter builds a limiter from cfg; zero fields fall back to
// DefaultAuthLimiterConfig.
func NewAuthLimiter(cfg AuthLimiterConfig) *AuthLimiter {
	return &AuthLimiter{
		cfg:      cfg.withDefaults(),
		now:      time.Now,
		attempts: map[string]*rateWindow{},
	}
}

// AllowLogin records one login attempt for ip/email and reports whether it
// is within both limits. When denied it returns how long to wait before
// retrying, and records nothing.
func (l *AuthLimiter) AllowLogin(ip, email string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	return l.allow("login", ip, email,
		l.cfg.LoginIPLimit, l.cfg.LoginIPWindow,
		l.cfg.LoginEmailLimit, l.cfg.LoginEmailWindow)
}

// AllowSignup records one signup attempt for ip/email; see AllowLogin.
func (l *AuthLimiter) AllowSignup(ip, email string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	return l.allow("signup", ip, email,
		l.cfg.SignupIPLimit, l.cfg.SignupIPWindow,
		l.cfg.SignupEmailLimit, l.cfg.SignupEmailWindow)
}

// AllowRecoveryReset records one password-reset attempt for ip/email
// under its own bucket (separate from login/signup); see AllowLogin.
func (l *AuthLimiter) AllowRecoveryReset(ip, email string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	return l.allow("recovery-reset", ip, email,
		l.cfg.RecoveryResetIPLimit, l.cfg.RecoveryResetIPWindow,
		l.cfg.RecoveryResetEmailLimit, l.cfg.RecoveryResetEmailWindow)
}

// AllowRecoveryGenerate records one recovery-code generation attempt
// for ip/email under its own bucket; see AllowLogin.
func (l *AuthLimiter) AllowRecoveryGenerate(ip, email string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	return l.allow("recovery-generate", ip, email,
		l.cfg.RecoveryGenerateIPLimit, l.cfg.RecoveryGenerateIPWindow,
		l.cfg.RecoveryGenerateEmailLimit, l.cfg.RecoveryGenerateEmailWindow)
}

// AllowIP records one attempt under the IP dimension only (used when the
// request body could not be decoded, so no email is available yet).
func (l *AuthLimiter) AllowIP(endpoint, ip string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	ipLimit, ipWindow := l.limits(endpoint)
	return l.allow(endpoint, ip, "", ipLimit, ipWindow, 0, 0)
}

// AllowEmail records one attempt under the email dimension only.
func (l *AuthLimiter) AllowEmail(endpoint, email string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	_, emailLimit, _, emailWindow := l.dims(endpoint)
	return l.allow(endpoint, "", email, 0, 0, emailLimit, emailWindow)
}

func (l *AuthLimiter) limits(endpoint string) (ipLimit int, ipWindow time.Duration) {
	ipLimit, _, ipWindow, _ = l.dims(endpoint)
	return ipLimit, ipWindow
}

func (l *AuthLimiter) dims(endpoint string) (ipLimit, emailLimit int, ipWindow, emailWindow time.Duration) {
	switch endpoint {
	case "signup":
		return l.cfg.SignupIPLimit, l.cfg.SignupEmailLimit, l.cfg.SignupIPWindow, l.cfg.SignupEmailWindow
	case "recovery-reset":
		return l.cfg.RecoveryResetIPLimit, l.cfg.RecoveryResetEmailLimit, l.cfg.RecoveryResetIPWindow, l.cfg.RecoveryResetEmailWindow
	case "recovery-generate":
		return l.cfg.RecoveryGenerateIPLimit, l.cfg.RecoveryGenerateEmailLimit, l.cfg.RecoveryGenerateIPWindow, l.cfg.RecoveryGenerateEmailWindow
	}
	return l.cfg.LoginIPLimit, l.cfg.LoginEmailLimit, l.cfg.LoginIPWindow, l.cfg.LoginEmailWindow
}

type dim struct {
	key    string
	limit  int
	window time.Duration
}

func (l *AuthLimiter) allow(endpoint, ip, email string, ipLimit int, ipWindow time.Duration, emailLimit int, emailWindow time.Duration) (bool, time.Duration) {
	now := l.now()
	var dims []dim
	if ip != "" && ipLimit > 0 {
		dims = append(dims, dim{key: fmt.Sprintf("%s:ip:%s", endpoint, ip), limit: ipLimit, window: ipWindow})
	}
	if email != "" && emailLimit > 0 {
		dims = append(dims, dim{key: fmt.Sprintf("%s:email:%s", endpoint, normalizeEmail(email)), limit: emailLimit, window: emailWindow})
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now)

	var retryAfter time.Duration
	allowed := true
	for _, d := range dims {
		w := l.attempts[d.key]
		if w == nil || !now.Before(w.start.Add(w.window)) {
			continue
		}
		if w.count >= d.limit {
			allowed = false
			if wait := w.start.Add(w.window).Sub(now); wait > retryAfter {
				retryAfter = wait
			}
		}
	}
	if !allowed {
		return false, retryAfter
	}
	for _, d := range dims {
		w := l.attempts[d.key]
		if w == nil || !now.Before(w.start.Add(w.window)) {
			l.attempts[d.key] = &rateWindow{start: now, count: 1, window: d.window}
			continue
		}
		w.count++
	}
	return true, 0
}

func (l *AuthLimiter) pruneLocked(now time.Time) {
	if len(l.attempts) < 10000 {
		return
	}
	for k, w := range l.attempts {
		if !now.Before(w.start.Add(w.window)) {
			delete(l.attempts, k)
		}
	}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
