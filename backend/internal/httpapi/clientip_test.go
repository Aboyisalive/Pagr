// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
)

// testTrustedProxies trusts the private ranges Caddy sits on in
// production (plus the container network), mirroring the prod
// compose default for PAGR_TRUSTED_PROXIES.
func testTrustedProxies() []netip.Prefix {
	return []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
	}
}

func clientIPRequest(remoteAddr, xForwardedFor string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = remoteAddr
	if xForwardedFor != "" {
		req.Header.Set("X-Forwarded-For", xForwardedFor)
	}
	return req
}

func TestClientIPTrustedProxies(t *testing.T) {
	s := NewServer(Options{TrustedProxies: testTrustedProxies()})

	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		want       string
	}{
		{
			name:       "(a) spoofed XFF from untrusted peer ignored",
			remoteAddr: "203.0.113.10:1234",
			xff:        "198.51.100.7",
			want:       "203.0.113.10",
		},
		{
			name:       "(b) trusted peer takes rightmost untrusted entry",
			remoteAddr: "10.0.0.5:443",
			// Leftmost 203.0.113.99 is client-spoofable; the
			// rightmost entry is what the trusted proxy saw.
			xff:  "203.0.113.99, 198.51.100.7",
			want: "198.51.100.7",
		},
		{
			name:       "(c) trusted hops on the right are skipped",
			remoteAddr: "10.0.0.5:443",
			xff:        "198.51.100.7, 10.0.0.2, 172.16.0.9",
			want:       "198.51.100.7",
		},
		{
			name:       "(d) all-trusted chain returns leftmost",
			remoteAddr: "10.0.0.5:443",
			xff:        "10.0.0.2, 10.0.0.3, 172.16.0.4",
			want:       "10.0.0.2",
		},
		{
			name:       "(e) malformed entry encountered scanning falls back to peer",
			remoteAddr: "10.0.0.5:443",
			xff:        "198.51.100.7, not-an-ip",
			want:       "10.0.0.5",
		},
		{
			name:       "(e2) malformed entry past trusted hops falls back to peer",
			remoteAddr: "10.0.0.5:443",
			xff:        "garbage, 10.0.0.2",
			want:       "10.0.0.5",
		},
		{
			name:       "trusted peer without XFF returns peer",
			remoteAddr: "10.0.0.5:443",
			xff:        "",
			want:       "10.0.0.5",
		},
		{
			name:       "equivalent IPv6 forms normalize to one bucket",
			remoteAddr: "10.0.0.5:443",
			xff:        "2001:0db8:0000:0000:0000:0000:0000:0001",
			want:       "2001:db8::1",
		},
		{
			name:       "IPv6 peer with brackets and port",
			remoteAddr: "[2001:db8::9]:443",
			xff:        "198.51.100.7",
			want:       "2001:db8::9",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, s.clientIP(clientIPRequest(tc.remoteAddr, tc.xff)))
		})
	}
}

func TestClientIPNoTrustedProxies(t *testing.T) {
	// (f) No trusted proxies configured: RemoteAddr only, XFF ignored
	// even from a private-range peer (e.g. Caddy's container IP).
	s := NewServer(Options{})
	assert.Equal(t, "172.16.0.5",
		s.clientIP(clientIPRequest("172.16.0.5:1234", "198.51.100.7")))
	assert.Equal(t, "203.0.113.10",
		s.clientIP(clientIPRequest("203.0.113.10:1234", "198.51.100.7")))
}

func TestClientIPSeparateBucketsBehindTrustedProxy(t *testing.T) {
	// (g) Two clients behind the same trusted proxy get separate
	// per-IP login buckets keyed on s.clientIP.
	limiter := auth.NewAuthLimiter(auth.AuthLimiterConfig{
		LoginIPLimit:     2,
		LoginIPWindow:    time.Minute,
		LoginEmailLimit:  100,
		LoginEmailWindow: time.Minute,
	})
	s := NewServer(Options{TrustedProxies: testTrustedProxies(), Limiter: limiter})

	login := func(client, email string) bool {
		// Both clients arrive from the same proxy peer (Caddy);
		// only XFF differs.
		req := clientIPRequest("10.0.0.5:443", client)
		allowed, _ := limiter.AllowLogin(s.clientIP(req), email)
		return allowed
	}

	// Exhaust client A's login IP limit of 2.
	for i := 0; i < 2; i++ {
		require.True(t, login("198.51.100.7", fmt.Sprintf("a%d@example.com", i)),
			"attempt %d from client A", i)
	}
	assert.False(t, login("198.51.100.7", "a-fresh@example.com"),
		"client A stays blocked even with a fresh email")
	// Client B behind the same proxy is unaffected.
	assert.True(t, login("198.51.100.8", "b@example.com"),
		"client B has its own bucket")
	// And A remains blocked.
	assert.False(t, login("198.51.100.7", "a-again@example.com"))
}
