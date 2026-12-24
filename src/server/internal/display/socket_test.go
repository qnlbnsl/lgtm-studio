package display

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestPreviewRenewalWithoutSocket(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	f, err := l.Open(t.Context(), Spec{Kind: KindPreview, Owner: "site", Handler: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	c.add(8 * time.Minute)
	if _, ok := l.RenewPreview(t.Context(), f.ID, "other"); ok {
		t.Fatal("renewed wrong site")
	}
	renewed, ok := l.RenewPreview(t.Context(), f.ID, "site")
	if !ok || renewed.URL != f.URL || !renewed.ExpiresAt.After(f.ExpiresAt) {
		t.Fatal("lost quiet page")
	}
	c.add(8 * time.Minute)
	l.sweep()
	if _, ok := l.Owner(f.ID); !ok {
		t.Fatal("expired a renewed frame")
	}
	c.add(3 * time.Minute)
	if _, ok := l.RenewPreview(t.Context(), f.ID, "site"); ok {
		t.Fatal("revived an expired frame")
	}
	l.sweep()
	if _, ok := l.Owner(f.ID); ok {
		t.Fatal("abandoned frame remained open")
	}
}

func echoHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
		defer context.AfterFunc(ws.Request().Context(), func() { ws.Close() })()
		io.Copy(ws, ws)
	}))
	return mux
}

func dialFrame(t *testing.T, f Frame) *websocket.Conn {
	t.Helper()
	address, _ := url.Parse(f.URL)
	cfg, _ := websocket.NewConfig("ws://"+address.Host+"/ws", "http://"+address.Host)
	cfg.Header.Set("Cookie", cookieName(f.Port)+"="+address.Query().Get(keyParameter))
	ws, err := cfg.DialContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestPreviewSocketSurvivesIdleSweep(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	f, err := l.Open(t.Context(), Spec{Kind: KindPreview, Handler: echoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	ws := dialFrame(t, f)
	defer ws.Close()
	for _, interval := range []time.Duration{6, 6, 6} {
		c.add(interval * time.Minute)
		if _, ok := l.RenewPreview(t.Context(), f.ID, ""); !ok {
			t.Fatal("visible socket could not renew")
		}
		l.sweep()
		if _, ok := l.Owner(f.ID); !ok {
			t.Fatal("socket lost its frame during idle sweep")
		}
		ws.SetDeadline(time.Now().Add(time.Second))
		var got string
		if websocket.Message.Send(ws, "edit") != nil || websocket.Message.Receive(ws, &got) != nil || got != "edit" {
			t.Fatal("later edit was lost")
		}
	}
	// A hidden viewer stops renewing even when the product keeps a socket open.
	c.add(11 * time.Minute)
	l.sweep()
	if _, ok := l.Owner(f.ID); ok {
		t.Fatal("a background socket held the display port")
	}
}

// Nothing in Studio renews a tab of its own after Studio's window is loaded
// again. Its socket still proves that the tab exists.
func TestOwnTabLivesByItsSocket(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	f, err := l.Open(t.Context(), Spec{Kind: KindPreview, OwnTab: true, Owner: "site", Handler: echoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	ws := dialFrame(t, f)
	defer ws.Close()
	c.add(time.Hour)
	l.sweep()
	if _, ok := l.Owner(f.ID); !ok {
		t.Fatal("an open tab lost its frame")
	}
	ws.Close()
	open := func() bool { _, ok := l.Owner(f.ID); return ok }
	for deadline := time.Now().Add(5 * time.Second); open() && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		c.add(11 * time.Minute)
		l.sweep()
	}
	if open() {
		t.Fatal("a closed tab held its port")
	}

	f, err = l.Open(t.Context(), Spec{Kind: KindPreview, OwnTab: true, Owner: "site", Handler: echoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	ws = dialFrame(t, f)
	defer ws.Close()
	l.EndOwner("site")
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := ws.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("a withdrawn site kept its socket: %v", err)
	}
}

func TestReleasedTabOffersItsPort(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	site := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "site") })
	spec := Spec{Kind: KindPreview, OwnTab: true, Handler: site}
	f, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	visit := func() int {
		res, err := http.Get(f.URL)
		if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	// The tab only visited an isolated sign-in page, and returns.
	l.ReleasePreview(t.Context(), f.ID)
	if visit() != http.StatusOK {
		t.Fatal("a returning tab lost its page")
	}
	if _, err := l.Open(t.Context(), spec); err == nil {
		t.Fatal("a returned tab lost its port to another viewer")
	}
	// The tab is closed, and another viewer needs the only port.
	l.ReleasePreview(t.Context(), f.ID)
	next, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if visit() == http.StatusOK {
		t.Fatal("a closed tab kept its page")
	}
	l.ReleasePreview(t.Context(), next.ID)
	c.add(11 * time.Minute)
	l.sweep()
	if _, ok := l.Owner(next.ID); ok {
		t.Fatal("a released tab outlived its lease")
	}
}
