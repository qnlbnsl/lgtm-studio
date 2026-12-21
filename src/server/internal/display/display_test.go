package display

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// clock is a controlled clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// seen records what the page behind a frame received.
type seen struct {
	mu      sync.Mutex
	cookies []string
	targets []string
}

func (s *seen) handler(answer func(w http.ResponseWriter)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.cookies = append(s.cookies, r.Header.Get("Cookie"))
		s.targets = append(s.targets, r.URL.RequestURI())
		s.mu.Unlock()
		if answer != nil {
			answer(w)
			return
		}
		_, _ = io.WriteString(w, "the page")
	})
}

func newListener(t *testing.T, ports int, c *clock) *Listener {
	t.Helper()
	l := New(Options{Ports: make([]int, ports), BindHost: "127.0.0.1", Now: c.Now})
	t.Cleanup(l.Close)
	return l
}

// get sends one request without following redirects and without a cookie jar.
func get(t *testing.T, address string, header http.Header) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatalf("The request to %s failed: %v", address, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

// A request without the key or its cookie gets 404. The key in the address sets the cookie of the
// frame's port, and a later request with only the cookie reaches the page without the key.
func TestFrameNeedsItsKeyThenItsCookie(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_800_000_000, 0)}
	l := newListener(t, 1, c)
	page := &seen{}
	frame, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "map", Handler: page.handler(nil)})
	if err != nil {
		t.Fatal(err)
	}
	address, _ := url.Parse(frame.URL)
	if address.Scheme != "http" || address.Hostname() != "127.0.0.1" || len(address.Query().Get("lgtm_frame")) != 52 {
		t.Fatalf("The frame's address is %s.", frame.URL)
	}
	if !frame.ExpiresAt.Equal(c.Now().Add(10 * time.Minute)) {
		t.Fatalf("The frame expires at %v.", frame.ExpiresAt)
	}
	base := "http://" + address.Host

	if res, _ := get(t, base+"/", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("A request without the key answered %d.", res.StatusCode)
	}
	if res, _ := get(t, base+"/?lgtm_frame=wrong", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("A request with a wrong key answered %d.", res.StatusCode)
	}
	res, body := get(t, frame.URL+"&page=2", nil)
	if res.StatusCode != http.StatusOK || body != "the page" {
		t.Fatalf("The key answered %d %q.", res.StatusCode, body)
	}
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "lgtm_frame_"+address.Port() {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.Value != address.Query().Get("lgtm_frame") {
		t.Fatalf("The key set the cookies %v.", res.Cookies())
	}
	if page.targets[0] != "/?page=2" {
		t.Fatalf("The page received the target %q, want the key removed.", page.targets[0])
	}
	res, _ = get(t, base+"/app.js", http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}})
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 0 {
		t.Fatalf("The cookie answered %d with cookies %v.", res.StatusCode, res.Cookies())
	}
	if res, _ := get(t, base+"/app.js", http.Header{"Cookie": {cookie.Name + "=other"}}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("A wrong cookie answered %d.", res.StatusCode)
	}
}

// The page never receives the website's session cookie or a frame's cookie, a response that sets a
// cookie of the website is refused, and a WebSocket upgrade gets 501.
func TestFrameStaysApartFromTheWebsite(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_800_000_000, 0)}
	l := newListener(t, 2, c)
	page := &seen{}
	frame, err := l.Open(t.Context(), Spec{Kind: KindPreview, Owner: "p1", Handler: page.handler(nil)})
	if err != nil {
		t.Fatal(err)
	}
	cookies := auth.CookieName + "=session; theme=dark; " + auth.SecureCookieName + "=s2; lgtm_frame_1=other; " +
		auth.CrossSiteCookieName + "=s3; cart=3"
	if res, _ := get(t, frame.URL, http.Header{"Cookie": {cookies}}); res.StatusCode != http.StatusOK {
		t.Fatalf("The frame answered %d.", res.StatusCode)
	}
	if got := page.cookies[0]; got != "theme=dark; cart=3" {
		t.Fatalf("The page received the cookies %q.", got)
	}
	if res, body := get(t, frame.URL, http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}}); res.StatusCode != http.StatusNotImplemented ||
		!strings.Contains(body, "WebSocket") {
		t.Fatalf("A WebSocket upgrade answered %d %q.", res.StatusCode, body)
	}

	setter := &seen{}
	bad, err := l.Open(t.Context(), Spec{Kind: KindPreview, Owner: "p2", Handler: setter.handler(func(w http.ResponseWriter) {
		w.Header().Add("Set-Cookie", "theme=light")
		w.Header().Add("Set-Cookie", auth.CookieName+"=stolen; Path=/")
		_, _ = io.WriteString(w, "secret page")
	})})
	if err != nil {
		t.Fatal(err)
	}
	res, body := get(t, bad.URL, nil)
	if res.StatusCode != http.StatusBadGateway || strings.Contains(body, "secret page") {
		t.Fatalf("A page that sets the session cookie answered %d %q.", res.StatusCode, body)
	}
	for _, cookie := range res.Cookies() {
		if cookie.Name == auth.CookieName || cookie.Name == "theme" {
			t.Fatalf("The refused answer set the cookie %v.", cookie)
		}
	}
}

// A page frame ends 10 minutes after it opens, a preview frame 10 minutes after its last request,
// and a released frame at once. Each frame holds one port, and a frame beyond the ports is refused.
func TestFramesEndAndFreeTheirPorts(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_800_000_000, 0)}
	l := newListener(t, 2, c)
	page, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "map", Handler: (&seen{}).handler(nil)})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := l.Open(t.Context(), Spec{Kind: KindPreview, Owner: "p1", Handler: (&seen{}).handler(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if page.Port == preview.Port {
		t.Fatalf("Two frames share the port %d.", page.Port)
	}
	_, err = l.Open(t.Context(), Spec{Kind: KindPage, Owner: "map", Handler: (&seen{}).handler(nil)})
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("A frame beyond the ports answered %v.", err)
	}

	c.add(9 * time.Minute)
	if res, _ := get(t, preview.URL, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("The preview answered %d after 9 minutes.", res.StatusCode)
	}
	c.add(2 * time.Minute)
	l.sweep()
	if res, _ := get(t, preview.URL, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("The preview answered %d 2 minutes after its last request.", res.StatusCode)
	}
	if _, ok := l.Owner(page.ID); ok {
		t.Fatal("The page frame is open 11 minutes after it opened.")
	}

	again, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "map", Handler: (&seen{}).handler(nil)})
	if err != nil {
		t.Fatalf("The freed port could not be used again: %v", err)
	}
	l.EndOwner("p1")
	if !l.Release(again.ID) || l.Release(again.ID) {
		t.Fatal("A release did not end the frame once.")
	}
	if _, ok := l.Owner(preview.ID); ok {
		t.Fatal("The preview's frame is open after its owner ended.")
	}
}
