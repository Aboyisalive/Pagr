// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testLimiter() (*AuthLimiter, *time.Time) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := NewAuthLimiter(AuthLimiterConfig{
		LoginIPLimit:                3,
		LoginIPWindow:               time.Minute,
		LoginEmailLimit:             2,
		LoginEmailWindow:            time.Minute,
		SignupIPLimit:               2,
		SignupIPWindow:              time.Hour,
		SignupEmailLimit:            1,
		SignupEmailWindow:           time.Hour,
		RecoveryResetIPLimit:        3,
		RecoveryResetIPWindow:       15 * time.Minute,
		RecoveryResetEmailLimit:     2,
		RecoveryResetEmailWindow:    time.Hour,
		RecoveryGenerateIPLimit:     2,
		RecoveryGenerateIPWindow:    time.Hour,
		RecoveryGenerateEmailLimit:  1,
		RecoveryGenerateEmailWindow: time.Hour,
	})
	l.now = func() time.Time { return now }
	return l, &now
}

func TestAuthLimiterEmailDimension(t *testing.T) {
	l, _ := testLimiter()

	ok, _ := l.AllowLogin("1.2.3.4", "Alice@Example.com")
	require.True(t, ok)
	// Email is normalized: same account, different case/whitespace.
	ok, _ = l.AllowLogin("5.6.7.8", " alice@example.com ")
	require.True(t, ok)
	// Third attempt for this email exceeds the email limit of 2, even
	// from a fresh IP.
	ok, retry := l.AllowLogin("9.9.9.9", "alice@example.com")
	assert.False(t, ok)
	assert.Positive(t, retry)
	assert.LessOrEqual(t, retry, time.Minute)

	// A different email from a fresh IP is unaffected.
	ok, _ = l.AllowLogin("9.9.9.9", "bob@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterIPDimension(t *testing.T) {
	l, _ := testLimiter()
	for i := 0; i < 3; i++ {
		ok, _ := l.AllowLogin("1.2.3.4", "user"+string(rune('a'+i))+"@example.com")
		require.True(t, ok, "attempt %d", i)
	}
	// Fourth attempt from the same IP exceeds the IP limit of 3, even
	// for a brand-new email.
	ok, retry := l.AllowLogin("1.2.3.4", "fresh@example.com")
	assert.False(t, ok)
	assert.Positive(t, retry)

	ok, _ = l.AllowLogin("4.3.2.1", "fresh@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterWindowExpiry(t *testing.T) {
	l, now := testLimiter()
	ok, _ := l.AllowLogin("1.2.3.4", "a@example.com")
	require.True(t, ok)
	ok, _ = l.AllowLogin("1.2.3.4", "a@example.com")
	require.True(t, ok)
	ok, _ = l.AllowLogin("1.2.3.4", "a@example.com")
	assert.False(t, ok)

	// After the window passes, attempts are allowed again.
	*now = now.Add(2 * time.Minute)
	ok, _ = l.AllowLogin("1.2.3.4", "a@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterEndpointsAreSeparate(t *testing.T) {
	l, _ := testLimiter()
	ok, _ := l.AllowSignup("1.2.3.4", "a@example.com")
	require.True(t, ok)
	// Signup email limit is 1/hour.
	ok, _ = l.AllowSignup("5.6.7.8", "a@example.com")
	assert.False(t, ok)
	// Login for the same email/IP is a separate bucket.
	ok, _ = l.AllowLogin("1.2.3.4", "a@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterSeparateDimensions(t *testing.T) {
	l, _ := testLimiter()
	ok, _ := l.AllowIP("login", "1.2.3.4")
	require.True(t, ok)
	ok, _ = l.AllowEmail("login", "a@example.com")
	require.True(t, ok)
	ok, _ = l.AllowEmail("login", "a@example.com")
	require.True(t, ok)
	ok, _ = l.AllowEmail("login", "a@example.com")
	assert.False(t, ok)
}

func TestAuthLimiterRecoveryResetBuckets(t *testing.T) {
	l, _ := testLimiter()

	ok, _ := l.AllowRecoveryReset("1.2.3.4", "Alice@Example.com")
	require.True(t, ok)
	ok, _ = l.AllowRecoveryReset("5.6.7.8", " alice@example.com ")
	require.True(t, ok)
	// Third reset for this email exceeds the email limit of 2, even
	// from a fresh IP.
	ok, retry := l.AllowRecoveryReset("9.9.9.9", "alice@example.com")
	assert.False(t, ok)
	assert.Positive(t, retry)
	assert.LessOrEqual(t, retry, time.Hour)

	// Reset buckets are separate from login/generate buckets.
	ok, _ = l.AllowLogin("9.9.9.9", "alice@example.com")
	assert.True(t, ok)
	ok, _ = l.AllowRecoveryGenerate("9.9.9.9", "alice@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterRecoveryResetIPDimensionAndWindow(t *testing.T) {
	l2, now2 := testLimiter()
	for i := 0; i < 3; i++ {
		ok, _ := l2.AllowRecoveryReset("1.2.3.4", string(rune('a'+i))+"@example.com")
		require.True(t, ok, "attempt %d", i)
	}
	// Fourth from same IP exceeds IP limit of 3, even for a new email.
	ok, retry := l2.AllowRecoveryReset("1.2.3.4", "fresh@example.com")
	assert.False(t, ok)
	assert.Positive(t, retry)
	assert.LessOrEqual(t, retry, 15*time.Minute)

	*now2 = now2.Add(16 * time.Minute)
	ok, _ = l2.AllowRecoveryReset("1.2.3.4", "fresh@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterRecoveryGenerateBuckets(t *testing.T) {
	l, _ := testLimiter()
	ok, _ := l.AllowRecoveryGenerate("1.2.3.4", "a@example.com")
	require.True(t, ok)
	// Email limit is 1/hour for generation.
	ok, _ = l.AllowRecoveryGenerate("5.6.7.8", "a@example.com")
	assert.False(t, ok)
	// A different email from a fresh IP is unaffected; reset is separate.
	ok, _ = l.AllowRecoveryGenerate("5.6.7.8", "b@example.com")
	assert.True(t, ok)
	ok, _ = l.AllowRecoveryReset("5.6.7.8", "a@example.com")
	assert.True(t, ok)
}

func TestAuthLimiterDefaultsAndNil(t *testing.T) {
	l := NewAuthLimiter(AuthLimiterConfig{})
	assert.Equal(t, 10, l.cfg.LoginIPLimit)
	assert.Equal(t, 5, l.cfg.LoginEmailLimit)
	assert.Equal(t, time.Hour, l.cfg.SignupIPWindow)
	assert.Equal(t, 5, l.cfg.RecoveryResetIPLimit)
	assert.Equal(t, 15*time.Minute, l.cfg.RecoveryResetIPWindow)
	assert.Equal(t, 5, l.cfg.RecoveryResetEmailLimit)
	assert.Equal(t, time.Hour, l.cfg.RecoveryResetEmailWindow)
	assert.Equal(t, 5, l.cfg.RecoveryGenerateIPLimit)
	assert.Equal(t, 5, l.cfg.RecoveryGenerateEmailLimit)

	var nilLimiter *AuthLimiter
	ok, _ := nilLimiter.AllowLogin("1.1.1.1", "a@example.com")
	assert.True(t, ok)
	ok, _ = nilLimiter.AllowRecoveryReset("1.1.1.1", "a@example.com")
	assert.True(t, ok)
	ok, _ = nilLimiter.AllowRecoveryGenerate("1.1.1.1", "a@example.com")
	assert.True(t, ok)
}
