package display

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPSDisplayAdvertisesHTTPSForAnHTTPWebsite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		tls  bool
		want string
	}{
		{name: "standalone", want: "http"},
		{name: "behind the stack proxy", tls: true, want: "https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := New(Options{HTTPS: tc.tls, Address: func(context.Context) (string, error) {
				return "http://127.0.0.1:8787", nil
			}})
			scheme, host, err := l.displayHost(t.Context())
			if err != nil || scheme != tc.want || host != "127.0.0.1" {
				t.Fatalf("The display address was %s://%s, with error %v.", scheme, host, err)
			}
		})
	}
}

func TestHTTPSFrameCookieCanLoadAssetsFromAnHTTPWebsite(t *testing.T) {
	t.Parallel()
	l := New(Options{})
	f := &frame{
		key: "frame-key", port: 8790, secure: true, deadline: time.Now().Add(time.Minute),
		handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("The page received frame cookies.")
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	handler := l.serveFrame(f)
	reply := httptest.NewRecorder()
	handler.ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "https://127.0.0.1:8790/?lgtm_frame=frame-key", nil))
	cookies := reply.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].Partitioned || cookies[0].SameSite != http.SameSiteNoneMode {
		t.Fatalf("The HTTPS frame issued %v instead of a partitioned secure cookie.", cookies)
	}

	request := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:8790/assets/editor.js", nil)
	request.AddCookie(cookies[0])
	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, request)
	if asset.Code != http.StatusNoContent {
		t.Fatalf("The cookie-authenticated asset returned status %d.", asset.Code)
	}
}
