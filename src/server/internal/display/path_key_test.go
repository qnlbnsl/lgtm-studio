package display

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// pageServer serves frames in front of a stand-in of the server's other routes.
func pageServer(t *testing.T, options Options) (*Listener, *httptest.Server) {
	t.Helper()
	l := New(options)
	t.Cleanup(l.Close)
	server := httptest.NewServer(l.Pages(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})))
	t.Cleanup(server.Close)
	return l, server
}

// send fetches an address below a server and requires the isolation that every answer below the
// frames' path carries, also a refusal.
func send(t *testing.T, server *httptest.Server, method, address string, header http.Header) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	policy := "; " + strings.Join(res.Header.Values("Content-Security-Policy"), "; ") + ";"
	if !strings.Contains(policy, "; sandbox") || strings.Contains(policy, "allow-same-origin") {
		t.Errorf("%s %s answered %d with the policy %q, so its page could gain the website's origin.", method, address, res.StatusCode, policy)
	}
	if len(res.Cookies()) != 0 {
		t.Errorf("%s %s set the cookies %v.", method, address, res.Cookies())
	}
	return res, string(body)
}

func pageSpec(t *testing.T) (Spec, map[string]string) {
	t.Helper()
	files := map[string]string{
		"mock/index.html":   `<link rel="stylesheet" href="style.css"><img src="img/logo.png">`,
		"mock/style.css":    "body { color: black }",
		"mock/img/logo.png": "\x89PNG the image",
		"secret.txt":        "outside the mockup",
	}
	return Spec{Kind: KindPage, Owner: "mockup", KeyInPath: true, Handler: CommitPage("mock/index.html", func(_ context.Context, name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return []byte(data), nil
		}
		return nil, connect.NewError(connect.CodeNotFound, nil)
	})}, files
}

// A page whose sandbox gives it no origin needs no display port. The server's own listener serves
// it, so it is reachable wherever the calls of the website are. The page sends no cookie, so its
// relative assets carry the key in their path.
func TestASandboxedPageIsServedByTheServersOwnListener(t *testing.T) {
	t.Parallel()
	l, server := pageServer(t, Options{})
	spec, files := pageSpec(t)
	frame, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	key, ok := strings.CutPrefix(frame.URL, "/frames/")
	if key = strings.TrimSuffix(key, "/"); !ok || len(key) != 52 || frame.Port != 0 {
		t.Fatalf("The frame was %+v, want an address below /frames/ and no port.", frame)
	}
	base, err := url.Parse(frame.URL)
	if err != nil {
		t.Fatal(err)
	}
	at := func(relative string) string { return base.ResolveReference(&url.URL{Path: relative}).String() }
	for relative, want := range map[string]string{"": files["mock/index.html"], "style.css": files["mock/style.css"], "img/logo.png": files["mock/img/logo.png"]} {
		res, body := send(t, server, http.MethodGet, at(relative), nil)
		if relative == "" {
			// The website shows the frame once the page has drawn something.
			want += paintedScript
		}
		if res.StatusCode != http.StatusOK || body != want {
			t.Errorf("The asset %q answered %d with %q.", relative, res.StatusCode, body)
		}
		if relative == "" {
			policy := "; " + res.Header.Get("Content-Security-Policy") + ";"
			for _, directive := range []string{"default-src 'none'", "frame-src blob: data:", "connect-src 'none'", "sandbox allow-scripts allow-popups allow-forms"} {
				if !strings.Contains(policy, "; "+directive+";") {
					t.Errorf("The page's policy lost %q.", directive)
				}
			}
		}
	}
	// A browser asks for a module, a stylesheet and a font of the page with the origin null. A proxy
	// in front of the server can replace it, and the answer must still open the asset for the page.
	for _, origin := range []string{"null", "https://127.0.0.1:8791"} {
		res, _ := send(t, server, http.MethodGet, at("style.css"), http.Header{"Origin": {origin}})
		if got := res.Header.Get("Access-Control-Allow-Origin"); got != "*" || res.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("With the origin %q the page's own asset allows the origin %q.", origin, got)
		}
	}
	for _, refused := range []string{"/frames", "/frames/", "/frames//", "/frames/wrong-key/", "/frames/wrong-key/style.css",
		"/frames/" + strings.Repeat("a", 52) + "/", frame.URL + "missing.css", frame.URL + "../secret.txt", frame.URL + "%2e%2e/secret.txt", frame.URL + ".git/config"} {
		res, body := send(t, server, http.MethodGet, refused, http.Header{"Origin": {"null"}})
		if res.StatusCode != http.StatusNotFound || strings.Contains(body, files["secret.txt"]) || res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("The address %q answered %d with the headers %v.", refused, res.StatusCode, res.Header)
		}
	}
	if res, _ := send(t, server, http.MethodPost, frame.URL, nil); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("A POST to the frame answered %d.", res.StatusCode)
	}
	if res, _ := send(t, server, http.MethodGet, frame.URL, http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}}); res.StatusCode != http.StatusNotImplemented {
		t.Errorf("An upgrade of the frame answered %d.", res.StatusCode)
	}
	// Every other path belongs to the server's other routes.
	for _, other := range []string{"/", "/healthz", "/framesets", "/lgtm-frame/" + key + "/", "/lgtm.v1.SessionService/GetServer"} {
		req := httptest.NewRequest(http.MethodGet, other, nil)
		answer := httptest.NewRecorder()
		server.Config.Handler.ServeHTTP(answer, req)
		if answer.Code != http.StatusTeapot || answer.Header().Get("Content-Security-Policy") != "" {
			t.Errorf("The path %s answered %d instead of the server's other routes.", other, answer.Code)
		}
	}
	l.Release(frame.ID)
	if res, _ := send(t, server, http.MethodGet, frame.URL, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("A released frame answered %d.", res.StatusCode)
	}
}

// The website's cookies do not reach the page's handler, and a page cannot set one. The refusal
// keeps the isolation of the path.
func TestAPageOfTheServersListenerExchangesNoCookie(t *testing.T) {
	t.Parallel()
	l, server := pageServer(t, Options{})
	received := ""
	frame, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "mockup", KeyInPath: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.Header.Get("Cookie")
		w.Header().Set("Set-Cookie", "lgtm_session=planted")
		_, _ = w.Write([]byte("planted"))
	})})
	if err != nil {
		t.Fatal(err)
	}
	res, body := send(t, server, http.MethodGet, frame.URL, http.Header{"Cookie": {"lgtm_session=owner"}})
	if res.StatusCode != http.StatusBadGateway || strings.Contains(body, "planted") || received != "" {
		t.Fatalf("The page received %q and answered %d with %q.", received, res.StatusCode, body)
	}
}

// A page of the server's listener keeps the limits of every frame: its life, the number of open
// frames, and the end of its running requests when it ends.
func TestAPageOfTheServersListenerKeepsTheLimitsOfFrames(t *testing.T) {
	t.Parallel()
	now := time.Now()
	l, server := pageServer(t, Options{Now: func() time.Time { return now }})
	spec, _ := pageSpec(t)
	first, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	for range MaxFrames - 2 {
		if _, err := l.Open(t.Context(), spec); err != nil {
			t.Fatal(err)
		}
	}
	started, ended := make(chan struct{}), make(chan struct{})
	slow := spec
	slow.Handler = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(ended)
	})
	last, err := l.Open(t.Context(), slow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Open(t.Context(), spec); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("A frame above the limit returned %v.", err)
	}
	go server.Config.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, last.URL, nil))
	<-started
	l.Release(last.ID)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("The end of the frame left its request running.")
	}
	if _, err := l.Open(t.Context(), spec); err != nil {
		t.Fatalf("The released frame kept its place: %v.", err)
	}
	now = now.Add(defaultPageLife)
	if res, _ := send(t, server, http.MethodGet, first.URL, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("An expired frame answered %d.", res.StatusCode)
	}
}

// The review browser reaches a page on a display port, and its address keeps the key in the path.
func TestTheReviewBrowserKeepsItsDisplayPort(t *testing.T) {
	t.Parallel()
	l, server := pageServer(t, Options{Ports: []int{0}, BindHost: "127.0.0.1"})
	spec, files := pageSpec(t)
	spec.Internal = true
	frame, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(frame.URL)
	if err != nil || frame.Port == 0 || !strings.HasPrefix(address.Path, "/lgtm-frame/") {
		t.Fatalf("The frame of the review browser was %+v.", frame)
	}
	if res, body := get(t, frame.URL, nil); res.StatusCode != http.StatusOK || body != files["mock/index.html"] {
		t.Fatalf("The review browser's page answered %d with %q.", res.StatusCode, body)
	}
	key := strings.TrimPrefix(address.Path, "/lgtm-frame/")
	if res, _ := send(t, server, http.MethodGet, "/frames/"+key, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("The server's listener answered the review browser's key with %d.", res.StatusCode)
	}
}
