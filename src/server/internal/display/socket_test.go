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

func TestPreviewSocketSurvivesIdleSweep(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	mux := http.NewServeMux()
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
		defer context.AfterFunc(ws.Request().Context(), func() { ws.Close() })()
		io.Copy(ws, ws)
	}))
	f, err := l.Open(t.Context(), Spec{Kind: KindPreview, Handler: mux})
	if err != nil {
		t.Fatal(err)
	}
	address, _ := url.Parse(f.URL)
	cfg, _ := websocket.NewConfig("ws://"+address.Host+"/ws", "http://"+address.Host)
	cfg.Header.Set("Cookie", cookieName(f.Port)+"="+address.Query().Get(keyParameter))
	ws, err := cfg.DialContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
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
