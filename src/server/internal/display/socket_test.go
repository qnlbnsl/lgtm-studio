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

// A released tab that comes back between the choice and the end keeps its
// page, and the other released tab gives its port instead.
func TestReturningTabIsNotReclaimed(t *testing.T) {
	t.Parallel()
	for name, comeBack := range map[string]func(*testing.T, *Listener, Frame) func(){
		"renewal": func(t *testing.T, l *Listener, f Frame) func() {
			if _, ok := l.RenewPreview(t.Context(), f.ID, "site"); !ok {
				t.Error("the renewal was refused")
			}
			return func() {}
		},
		"request": func(t *testing.T, _ *Listener, f Frame) func() {
			res, err := http.Get(f.URL)
			if err != nil {
				t.Error(err)
				return func() {}
			}
			res.Body.Close()
			return func() {}
		},
		"socket": func(t *testing.T, _ *Listener, f Frame) func() {
			ws := dialFrame(t, f)
			return func() { ws.Close() }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := &clock{now: time.Now()}
			l := newListener(t, 2, c)
			spec := Spec{Kind: KindPreview, OwnTab: true, Owner: "site", Handler: echoHandler()}
			var frames [2]Frame
			for i := range frames {
				var err error
				if frames[i], err = l.Open(t.Context(), spec); err != nil {
					t.Fatal(err)
				}
				c.add(time.Minute)
				l.ReleasePreview(t.Context(), frames[i].ID)
			}
			var chosen []string
			leave := func() {}
			l.beforeReclaim = func(f *frame) {
				if chosen = append(chosen, f.id); len(chosen) == 1 {
					leave = comeBack(t, l, frames[0])
				}
			}
			if _, err := l.Open(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			defer func() { leave() }()
			if len(chosen) != 2 || chosen[0] != frames[0].ID || chosen[1] != frames[1].ID {
				t.Fatalf("tried %v, want both tabs in the order of their leases", chosen)
			}
			if _, ok := l.Owner(frames[0].ID); !ok {
				t.Error("the tab that came back was closed")
			}
			if _, ok := l.Owner(frames[1].ID); ok {
				t.Error("the abandoned tab kept its port")
			}
			// Nobody is left to give a port away.
			if _, err := l.Open(t.Context(), spec); err == nil {
				t.Error("a live tab lost its port")
			}
		})
	}
}

// A desktop can renew a frame indefinitely without knowing whether the owner
// still has the tab. Only activity in that tab should hold a team's process.
func TestExternalBrowserActivity(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 2, c)
	for _, external := range []bool{false, true} {
		f, err := l.Open(t.Context(), Spec{Kind: KindPreview, OwnTab: true, ExternalBrowser: external, Owner: "site", Handler: echoHandler()})
		if err != nil {
			t.Fatal(err)
		}
		c.add(8 * time.Minute)
		if !l.HasPreview("site") {
			t.Fatal("did not count a recently opened frame")
		}
		if _, ok := l.RenewPreview(t.Context(), f.ID, "site"); !ok {
			t.Fatal("could not renew the frame")
		}
		c.add(3 * time.Minute)
		l.sweep()
		if _, ok := l.Owner(f.ID); !ok || l.HasPreview("site") != !external {
			t.Fatal("renewal should keep the port but only count a known viewer", external)
		}
		resp, err := http.Get(f.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if !l.HasPreview("site") {
			t.Fatal("did not count a request in the tab")
		}
		ws := dialFrame(t, f)
		c.add(time.Hour)
		if !l.HasPreview("site") {
			t.Error("did not count a live socket")
		}
		ws.Close()
		l.Release(f.ID)
	}
}
