// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeResolver maps hostnames used in tests to fixed addresses.
func fakeResolver(mapping map[string][]string) func(context.Context, string) ([]net.IP, error) {
	return func(_ context.Context, host string) ([]net.IP, error) {
		ips, ok := mapping[host]
		if !ok {
			return nil, fmt.Errorf("no such host %s", host)
		}
		out := make([]net.IP, 0, len(ips))
		for _, s := range ips {
			ip := net.ParseIP(s)
			if ip == nil {
				return nil, fmt.Errorf("bad fixture IP %q", s)
			}
			out = append(out, ip)
		}
		return out, nil
	}
}

func TestSSRFValidateURL(t *testing.T) {
	guard := &SSRFGuard{LookupIP: fakeResolver(map[string][]string{
		"public.example":  {"93.184.216.34"},
		"private.example": {"10.1.2.3"},
		"mixed.example":   {"93.184.216.34", "127.0.0.1"},
		"meta.example":    {"169.254.169.254"},
	})}
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"https public", "https://public.example/v1", false},
		{"https private dns", "https://private.example/v1", true},
		{"https mixed dns", "https://mixed.example/v1", true},
		{"https metadata dns", "https://meta.example/", true},
		{"https loopback literal", "https://127.0.0.1/v1", true},
		{"https ipv6 loopback", "https://[::1]/v1", true},
		{"https private literal", "https://192.168.1.10/v1", true},
		{"https ula literal", "https://[fd00::1]/v1", true},
		{"https link-local literal", "https://[fe80::1]/v1", true},
		{"https cgnat literal", "https://100.64.0.1/v1", true},
		{"https doc literal", "https://192.0.2.1/v1", true},
		{"http remote", "http://public.example/v1", true},
		{"http loopback", "http://127.0.0.1:8080/v1", true},
		{"ftp scheme", "ftp://public.example/v1", true},
		{"userinfo", "https://user:pass@public.example/v1", true},
		{"missing host", "https:///v1", true},
		{"bad port", "https://public.example:99999/v1", true},
		{"unresolvable", "https://unknown.example/v1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := guard.ValidateURL(context.Background(), tc.raw)
			if tc.wantErr {
				require.Error(t, err, tc.raw)
				assert.True(t, errors.Is(err, ErrSSRFBlocked), "err: %v", err)
			} else {
				require.NoError(t, err, tc.raw)
			}
		})
	}
}

func TestSSRFBlockedRanges(t *testing.T) {
	guard := &SSRFGuard{}
	blocked := []string{
		"127.0.0.1", "10.0.0.5", "172.16.0.1", "192.168.0.1",
		"169.254.169.254", "100.64.1.1", "198.18.0.1", "192.0.2.9",
		"::1", "fd00:ec2::254", "fe80::1", "ff02::1", "::",
		"2001:db8::1",
	}
	for _, s := range blocked {
		addr := netip.MustParseAddr(s)
		assert.True(t, guard.IsBlockedIP(addr), "%s should be blocked", s)
	}
	assert.False(t, guard.IsBlockedIP(netip.MustParseAddr("93.184.216.34")))
	assert.False(t, guard.IsBlockedIP(netip.MustParseAddr("8.8.8.8")))
}

func TestSSRFRedirectsRecheckedAndCapped(t *testing.T) {
	var ok atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/hop1", http.StatusFound)
		case "/hop1":
			http.Redirect(w, r, "/hop2", http.StatusFound)
		case "/hop2":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/final":
			ok.Add(1)
			_, _ = io.WriteString(w, "landed")
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "http://10.0.0.9/admin", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	// Test-only permissive guard: loopback http allowed, everything
	// else still follows the same code path.
	guard := &SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true}
	client := SafeHTTPClient(guard)

	resp, err := client.Get(server.URL + "/start")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, "landed", string(body))
	assert.Equal(t, int32(1), ok.Load())

	_, err = client.Get(server.URL + "/loop")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTooManyRedirects), "err: %v", err)

	_, err = client.Get(server.URL + "/away")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrSSRFBlocked), "err: %v", err)
}
