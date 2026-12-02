package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The tests of this file close points 1 to 3 of issue 1649.

func TestOriginWrapperRefusesAnotherOrigin(t *testing.T) {
	first, second := &probe{}, &probe{}
	firstOrigin := startPlain(t, "tcp4", "127.0.0.1:0", first)
	secondOrigin := startPlain(t, "tcp4", "127.0.0.1:0", second)
	c, err := NewHTTPClient(firstOrigin, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	send := func(url, host string) error {
		ctx, cancel := context.WithTimeout(context.Background(), callBudget)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("token"))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := c.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := send(secondOrigin+"/join", ""); err == nil {
		t.Error("a request to another origin went out")
	}
	if err := send(firstOrigin+"/join", strings.TrimPrefix(secondOrigin, "http://")); err == nil {
		t.Error("a request with the Host of another origin went out")
	}
	if got := first.calls.Load() + second.calls.Load(); got != 0 {
		t.Errorf("handlers ran %d times, want none", got)
	}
}

// A redirect inside the same origin is returned, not followed, so the redirect rule holds without
// the origin wrapper.
func TestRedirectInsideTheOriginIsNotFollowed(t *testing.T) {
	var targets atomic.Int32
	origin := startPlain(t, "tcp4", "127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			targets.Add(1)
			return
		}
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	}))
	c, err := NewHTTPClient(origin, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), callBudget)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/join", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || targets.Load() != 0 {
		t.Errorf("status %d and %d target calls, want the redirect itself and none", resp.StatusCode, targets.Load())
	}
}

func TestTransportHasNoProxy(t *testing.T) {
	for _, tc := range []struct {
		origin string
		pin    []byte
	}{{"http://127.0.0.1:9", nil}, {"https://example.test", make([]byte, 32)}} {
		c, err := NewHTTPClient(tc.origin, tc.pin)
		if err != nil {
			t.Fatal(err)
		}
		wrapper, ok := c.Transport.(*originTransport)
		if !ok {
			t.Fatalf("%s: the client's transport is %T, want the origin wrapper", tc.origin, c.Transport)
		}
		if wrapper.transport.Proxy != nil {
			t.Errorf("%s: the transport has a proxy function, want none", tc.origin)
		}
	}
}

// A party that has the server's certificate and not its private key does not pass the pin.
func TestStolenCertificateSendsNothing(t *testing.T) {
	key, thief := newKey(t), newKey(t)
	p := &probe{}
	origin := startTLS(t, [][]byte{selfSigned(t, validSpec(key))}, thief, p)
	wantRefused(t, origin, pinOf(t, key), p)
}

// The plain client refuses to dial an address that is not loopback before any packet leaves. The
// short deadline keeps a regression that dials from hanging the test.
func TestPlainDialRefusesAnAddressThatIsNotLoopback(t *testing.T) {
	c, err := NewHTTPClient("http://127.0.0.1:9", nil)
	if err != nil {
		t.Fatal(err)
	}
	wired := c.Transport.(*originTransport).transport.DialContext
	for name, dial := range map[string]func(context.Context, string, string) (net.Conn, error){
		"dialer": loopbackDialer(&net.Dialer{}), "client": wired,
	} {
		for _, address := range []string{"192.0.2.1:80", "[2001:db8::1]:80", "[fe80::1%lo]:80"} {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			conn, err := dial(ctx, "tcp", address)
			cancel()
			if conn != nil {
				_ = conn.Close()
			}
			if !errors.Is(err, errNotLoopback) {
				t.Errorf("%s: dialing %s gave %v, want the loopback refusal", name, address, err)
			}
		}
	}
}

func TestLeafWithoutHTTP2IsRefused(t *testing.T) {
	key := newKey(t)
	leaf, err := x509.ParseCertificate(selfSigned(t, validSpec(key)))
	if err != nil {
		t.Fatal(err)
	}
	pin := [32]byte(pinOf(t, key))
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, NegotiatedProtocol: "h2"}
	if err := verifyLeaf(state, "127.0.0.1", pin); err != nil {
		t.Fatalf("a valid leaf over HTTP/2 was refused: %v", err)
	}
	for _, protocol := range []string{"", "http/1.1"} {
		state.NegotiatedProtocol = protocol
		if verifyLeaf(state, "127.0.0.1", pin) == nil {
			t.Errorf("a connection that negotiated %q passed", protocol)
		}
	}
}

func TestHostNamesAreBounded(t *testing.T) {
	label := strings.Repeat("a", 63)
	long := strings.Repeat(label+".", 4)[:253]
	accepted := map[string]string{
		"https://example.test.":       "https://example.test",
		"https://Example.Test.:8443":  "https://example.test:8443",
		"https://" + label + ".test":  "https://" + label + ".test",
		"https://" + long:             "https://" + long,
		"https://a-b.test":            "https://a-b.test",
		"https://1.example.test":      "https://1.example.test",
		"http://localhost.:3000":      "http://localhost:3000",
		"https://192.0.2.7":           "https://192.0.2.7",
		"https://server.internal.lan": "https://server.internal.lan",
	}
	for raw, want := range accepted {
		if got, err := ParseOrigin(raw); err != nil || got != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	refused := []string{
		"https://" + long + "a",
		"https://" + label + "a.test",
		"https://-.test",
		"https://-a.test",
		"https://a-.test",
		"https://a_b.test",
		"https://example.test..",
		"https://2130706433",
		"https://0x7f.1",
		"https://127.1",
		"https://example.0x7f",
		"https://example.123",
	}
	for _, raw := range refused {
		if got, err := ParseOrigin(raw); err == nil {
			t.Errorf("ParseOrigin(%q) = %q, want an error", raw, got)
		}
	}
}
