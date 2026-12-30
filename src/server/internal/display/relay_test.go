package display

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

func TestPreviewRelaySharesOneFrame(t *testing.T) {
	c := &clock{now: time.Now()}
	l := newListener(t, 1, c)
	main := httptest.NewServer(l.Pages(http.NotFoundHandler()))
	defer main.Close()
	spec := Spec{Kind: KindPreview, Owner: "product", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "theme=dark" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Lgtm-Frame") != "" {
			t.Error("The preview received Studio credentials or lost its own cookie.")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		io.WriteString(w, r.RequestURI)
	})}
	f, err := l.Open(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(f.URL)
	key := u.Query().Get(keyParameter)
	path := "/frames/" + key + "/"
	if f.RelayPath == nil || *f.RelayPath != path {
		t.Fatal("missing relay path")
	}
	header := http.Header{"X-Lgtm-Frame": {key}, "Cookie": {"lgtm_session=test; theme=dark; lgtm_frame_other=key"}, "Authorization": {"Bearer test"}}
	if res, _ := send(t, main, "GET", path, nil); res.StatusCode != 404 {
		t.Fatal("a browser opened the relay directly")
	}
	res, body := send(t, main, "GET", path+"file%2Fname?q=%26", header)
	if res.StatusCode != 200 || body != "/file%2Fname?q=%26" || res.Header.Get("X-Lgtm-Frame-Policy") != "default-src 'self'" {
		t.Fatalf("relay answered %d %q with %v", res.StatusCode, body, res.Header)
	}
	c.add(9 * time.Minute)
	renewed, ok := l.RenewPreview(t.Context(), f.ID, spec.Owner)
	if !ok || renewed.RelayPath == nil || *renewed.RelayPath != path {
		t.Fatal("renewal lost the relay")
	}
	c.add(2 * time.Minute)
	if res, _ := send(t, main, "GET", path, header); res.StatusCode != 200 {
		t.Fatal("renewal did not extend the path")
	}
	l.ReleasePreview(t.Context(), f.ID)
	if res, _ := send(t, main, "GET", path, header); res.StatusCode != 404 {
		t.Fatal("release kept the path open")
	}
	spec.OwnTab = true
	tab, err := l.Open(t.Context(), spec)
	if err != nil || tab.RelayPath != nil {
		t.Fatal("a separate tab gained a relay")
	}
	u, _ = url.Parse(tab.URL)
	key = u.Query().Get(keyParameter)
	header.Set("X-Lgtm-Frame", key)
	if res, _ := send(t, main, "GET", "/frames/"+key+"/", header); res.StatusCode != 404 {
		t.Fatal("served the tab")
	}
}

func TestRelayEndsWithSessionOrLeaseAndUsesOneSlot(t *testing.T) {
	c := &clock{now: time.Now()}
	l := newListener(t, 2, c)
	main := httptest.NewServer(l.Pages(http.NotFoundHandler()))
	defer main.Close()
	owner := auth.Verifier{1}
	preview := Spec{Kind: KindPreview, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	open := func() Frame {
		t.Helper()
		f, err := l.open(t.Context(), preview, owner)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	check := func(f Frame, status int) {
		t.Helper()
		u, _ := url.Parse(f.URL)
		header := http.Header{"X-Lgtm-Frame": {u.Query().Get(keyParameter)}}
		if res, _ := send(t, main, "GET", *f.RelayPath, header); res.StatusCode != status {
			t.Fatalf("relay returned %d, want %d", res.StatusCode, status)
		}
	}
	f := open()
	if _, ok := l.RenewPreview(t.Context(), f.ID, ""); ok {
		t.Fatal("another viewer renewed the frame")
	}
	l.ReleasePreview(t.Context(), f.ID)
	check(f, http.StatusNoContent)
	page, _ := pageSpec(t)
	for range MaxFrames - 1 {
		if _, err := l.Open(t.Context(), page); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Open(t.Context(), preview); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatal("preview bypassed the frame limit", err)
	}
	l.EndSession(owner)
	check(f, http.StatusNotFound)
	f = open()
	c.add(defaultPreviewIdle)
	check(f, http.StatusNotFound)
}
