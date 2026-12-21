package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. A page over plain HTTP at any host name or address of the network signs in, because its
// Origin names the address that the request itself was sent to.
func TestPlainOriginAtTheRequestHostIsAdmitted(t *testing.T) {
	t.Parallel()
	p := mustPolicy(t, "http://127.0.0.1:8787", nil)
	for _, c := range []struct {
		name, origin, host string
		refuse             bool
	}{
		{name: "host name", origin: "http://studio.example.test:8787", host: "studio.example.test:8787"},
		{name: "host name upper case", origin: "http://Studio.Example.Test:8787", host: "studio.example.test:8787"},
		{name: "documentation address", origin: "http://192.0.2.10:8787", host: "192.0.2.10:8787"},
		{name: "ipv6 address", origin: "http://[2001:db8::10]:8787", host: "[2001:db8::10]:8787"},
		{name: "default port", origin: "http://studio.example.test", host: "studio.example.test:80"},
		{name: "other host", origin: "http://studio.example.test:8787", host: "other.example.test:8787", refuse: true},
		{name: "other port", origin: "http://studio.example.test:8787", host: "studio.example.test:9000", refuse: true},
		{name: "https page at the host", origin: "https://studio.example.test:8787", host: "studio.example.test:8787", refuse: true},
		{name: "no host", origin: "http://studio.example.test:8787", host: "", refuse: true},
		{name: "fully qualified name", origin: "http://studio.example.test.:8787", host: "studio.example.test.:8787"},
		{name: "final dot on the page only", origin: "http://studio.example.test.:8787", host: "studio.example.test:8787", refuse: true},
		{name: "final dot on the host only", origin: "http://studio.example.test:8787", host: "studio.example.test.:8787", refuse: true},
		{name: "two final dots", origin: "http://studio.example.test..:8787", host: "studio.example.test..:8787", refuse: true},
		{name: "only a dot", origin: "http://.:8787", host: ".:8787", refuse: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := originRequest(c.origin)
			r.Host = c.host
			mode, err := p.Check(r)
			if c.refuse {
				if err == nil {
					t.Fatalf("Origin %q at host %q was admitted with mode %+v", c.origin, c.host, mode)
				}
				return
			}
			if err != nil || mode != plainMode {
				t.Fatalf("Origin %q at host %q gave %+v, %v, want %+v", c.origin, c.host, mode, err, plainMode)
			}
			cookie := SessionCookie("token", mode)
			if cookie.Secure || cookie.Name != CookieName || cookie.SameSite != http.SameSiteStrictMode {
				t.Errorf("the session cookie is %+v, want a Strict cookie %q without Secure", cookie, CookieName)
			}
		})
	}
}

// The public origin may be a plain HTTP address of the local network.
func TestPlainNetworkPublicOrigin(t *testing.T) {
	t.Parallel()
	p := mustPolicy(t, "http://studio.example.test:8787", []string{"http://studio.example.test:9000"})
	runOriginCases(t, p, []originCase{
		{name: "public", origin: "http://studio.example.test:8787", mode: plainMode},
		{name: "loopback alias", origin: "http://127.0.0.1:8787", mode: plainMode},
		{name: "listed same-site port", origin: "http://studio.example.test:9000", mode: plainMode},
		{name: "unlisted name at another host", origin: "http://other.example.test:8787", refuse: true},
	})
}

func TestPlainSameOriginReturnsTheCanonicalOrigin(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ origin, host, want string }{
		{"http://Studio.Example.Test:8787", "studio.example.test:8787", "http://studio.example.test:8787"},
		{"http://studio.example.test:80", "studio.example.test", "http://studio.example.test"},
		{"http://[2001:db8::10]:8787", "[2001:db8::10]:8787", "http://[2001:db8::10]:8787"},
	} {
		r := originRequest(c.origin)
		r.Host = c.host
		if got, ok := PlainSameOrigin(r); !ok || got != c.want {
			t.Errorf("PlainSameOrigin(%q at %q) = %q, %v, want %q", c.origin, c.host, got, ok, c.want)
		}
	}
}

// Only a page of this computer's HTTPS listener, at the request's own host, names its loopback
// origin for its frames.
func TestLoopbackSecureSameOrigin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		origin, host, want string
	}{
		{"https://127.0.0.1:8791", "127.0.0.1:8791", "https://127.0.0.1:8791"},
		{"https://localhost:8791", "localhost:8791", "https://localhost:8791"},
		{"https://[::1]:8791", "[::1]:8791", "https://[::1]:8791"},
		{"https://127.0.0.1:8791", "127.0.0.1:8790", ""},
		{"http://127.0.0.1:8790", "127.0.0.1:8790", ""},
		{"https://studio.example.test:8791", "studio.example.test:8791", ""},
		{"https://192.0.2.10:8791", "192.0.2.10:8791", ""},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		if got, ok := LoopbackSecureSameOrigin(r); got != tc.want || ok != (tc.want != "") {
			t.Errorf("LoopbackSecureSameOrigin(%s at %s) = %q, %v; want %q.", tc.origin, tc.host, got, ok, tc.want)
		}
	}
}
