package clientip_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/kgh852/link/internal/clientip"
)

func TestClientIP(t *testing.T) {
	r := clientip.New([]netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")})
	cases := []struct {
		name   string
		peer   string
		header []string
		want   string
	}{
		{"untrusted peer ignores header", "203.0.113.9:5000", []string{"198.51.100.1"}, "203.0.113.9"},
		{"trusted peer without header", "10.42.0.7:5000", nil, "10.42.0.7"},
		{"trusted peer uses forwarded client", "10.42.0.7:5000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"spoofed left entries are ignored", "10.42.0.7:5000", []string{"6.6.6.6, 198.51.100.1"}, "198.51.100.1"},
		{"trusted hops are skipped from the right", "10.42.0.7:5000", []string{"198.51.100.1, 10.42.3.3"}, "198.51.100.1"},
		{"multiple header lines are one list", "10.42.0.7:5000", []string{"6.6.6.6", "198.51.100.1, 10.42.3.3"}, "198.51.100.1"},
		{"all trusted falls back to leftmost", "10.42.0.7:5000", []string{"10.42.1.1, 10.42.3.3"}, "10.42.1.1"},
		{"garbage entry stops the walk at the peer", "10.42.0.7:5000", []string{"198.51.100.1, not-an-ip"}, "10.42.0.7"},
		{"ipv6 peer", "[2001:db8::1]:5000", nil, "2001:db8::1"},
		{"ipv4-mapped ipv6 is unmapped", "[::ffff:203.0.113.9]:5000", nil, "203.0.113.9"},
		{"forwarded entry with port", "10.42.0.7:5000", []string{"198.51.100.1:443"}, "198.51.100.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.RemoteAddr = tc.peer
			for _, h := range tc.header {
				req.Header.Add("X-Forwarded-For", h)
			}
			if got := r.From(req); got != netip.MustParseAddr(tc.want) {
				t.Errorf("got %v, want %s", got, tc.want)
			}
		})
	}
}

func TestUnparsablePeerIsUnspecified(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.RemoteAddr = "pipe"
	if got := clientip.New(nil).From(req); got.IsValid() {
		t.Errorf("got %v, want the zero address", got)
	}
}
