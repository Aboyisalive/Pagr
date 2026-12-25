// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SSRF policy defaults: short timeouts, few redirects, small bodies
// (the size caps themselves live in the adapters' readers).
const (
	DefaultMaxRedirects = 3
)

var (
	// ErrSSRFBlocked means a user-supplied base URL pointed at a blocked
	// address range or otherwise violated the SSRF policy.
	ErrSSRFBlocked = errors.New("providers: base URL blocked by SSRF policy")
	// ErrTooManyRedirects is returned past the redirect cap.
	ErrTooManyRedirects = errors.New("providers: too many redirects")
)

// reservedCIDRs are non-routable ranges netip does not classify as
// private/loopback/link-local: CGNAT, benchmarking, documentation and
// the metadata-adjacent ULA space is already covered by IsPrivate.
var reservedCIDRs = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF special registry
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("100::/64"),        // discard-only
}

// SSRFGuard validates user-supplied base URLs and pins outbound dials to
// validated IPs (defeating DNS-rebinding TOCTOU between check and dial).
//
// The zero value is strict. AllowPrivate and AllowHTTPToLoopback exist
// for tests/dev only (httptest servers live on loopback over http);
// production wiring leaves them false, which together with the
// https-only rule means plain-http remote URLs are always rejected.
type SSRFGuard struct {
	// LookupIP resolves a hostname; nil means net.DefaultResolver.
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
	// AllowPrivate permits private/loopback/link-local destinations.
	AllowPrivate bool
	// AllowHTTPToLoopback permits http:// loopback base URLs.
	AllowHTTPToLoopback bool
	// MaxRedirects caps redirect hops; 0 means DefaultMaxRedirects.
	MaxRedirects int
}

// DefaultSSRFGuard returns the strict production guard.
func DefaultSSRFGuard() *SSRFGuard { return &SSRFGuard{} }

func (g *SSRFGuard) maxRedirects() int {
	if g == nil || g.MaxRedirects <= 0 {
		return DefaultMaxRedirects
	}
	return g.MaxRedirects
}

func (g *SSRFGuard) lookup(ctx context.Context, host string) ([]net.IP, error) {
	if g != nil && g.LookupIP != nil {
		return g.LookupIP(ctx, host)
	}
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// IsBlockedIP reports whether addr falls in a blocked range.
func (g *SSRFGuard) IsBlockedIP(addr netip.Addr) bool {
	if g != nil && g.AllowPrivate {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, prefix := range reservedCIDRs {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateURL checks one absolute base URL against the policy and
// returns the parsed form. DNS is resolved here (first check); the
// transport re-checks at dial time (second check, pinned).
func (g *SSRFGuard) ValidateURL(ctx context.Context, raw string) (*url.URL, error) {
	if g == nil {
		g = DefaultSSRFGuard()
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("providers: invalid base URL: %w", err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: userinfo in URL is not allowed", ErrSSRFBlocked)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("%w: missing host", ErrSSRFBlocked)
	}
	switch u.Scheme {
	case "https":
		// ok for any host passing the IP checks below
	case "http":
		if !(g.AllowHTTPToLoopback && isLoopbackHost(host)) {
			return nil, fmt.Errorf("%w: https is required for remote hosts", ErrSSRFBlocked)
		}
	default:
		return nil, fmt.Errorf("%w: scheme %q is not allowed", ErrSSRFBlocked, u.Scheme)
	}
	if port := u.Port(); port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("%w: invalid port %q", ErrSSRFBlocked, port)
		}
	}
	ips, err := g.resolveHost(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if g.IsBlockedIP(ip) {
			return nil, fmt.Errorf("%w: %s resolves to a blocked address", ErrSSRFBlocked, host)
		}
	}
	return u, nil
}

func (g *SSRFGuard) resolveHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr.Unmap()}, nil
	}
	ips, err := g.lookup(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot resolve %s: %v", ErrSSRFBlocked, host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w: %s resolved to no addresses", ErrSSRFBlocked, host)
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		addr, ok := netipxFromNetIP(ip)
		if !ok {
			return nil, fmt.Errorf("%w: %s resolved to an invalid address", ErrSSRFBlocked, host)
		}
		out = append(out, addr)
	}
	return out, nil
}

func netipxFromNetIP(ip net.IP) (netip.Addr, bool) {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, false
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	return addr, true
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

// SafeTransport returns a transport that resolves, validates and pins
// the destination IP at dial time. Proxies are disabled so environment
// proxy settings cannot bypass the checks.
func (g *SSRFGuard) SafeTransport() *http.Transport {
	if g == nil {
		g = DefaultSSRFGuard()
	}
	base, _ := http.DefaultTransport.(*http.Transport)
	var transport *http.Transport
	if base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{Proxy: nil}
	}
	transport.Proxy = nil
	transport.DialContext = g.pinnedDial
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.ExpectContinueTimeout = 1 * time.Second
	return transport
}

func (g *SSRFGuard) pinnedDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := g.resolveHost(ctx, host)
	if err != nil {
		return nil, err
	}
	var firstErr error
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	for _, addr := range addrs {
		if g.IsBlockedIP(addr) {
			return nil, fmt.Errorf("%w: %s is a blocked address", ErrSSRFBlocked, host)
		}
		target := net.JoinHostPort(addr.String(), port)
		conn, err := dialer.DialContext(ctx, network, target)
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, fmt.Errorf("%w: no usable address for %s", ErrSSRFBlocked, host)
}

// SafeHTTPClient builds a client enforcing the guard: pinned dials,
// validated redirect targets, redirect cap. No total Timeout is set —
// streaming calls are bounded by the caller's context instead.
func SafeHTTPClient(guard *SSRFGuard) *http.Client {
	if guard == nil {
		guard = DefaultSSRFGuard()
	}
	return &http.Client{
		Transport: guard.SafeTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// via holds requests already made, so len(via) is the
			// redirect number being attempted: allow up to
			// maxRedirects hops, reject the next one.
			if len(via) > guard.maxRedirects() {
				return ErrTooManyRedirects
			}
			if _, err := guard.ValidateURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}
