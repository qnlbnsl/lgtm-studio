package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

func TestVoiceCallRequiresOriginAndSession(t *testing.T) {
	t.Parallel()
	h := api.NewHandler(api.Options{Voice: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unguarded call") }), CheckOrigin: func(req *http.Request) (auth.CookieMode, error) {
		var mode auth.CookieMode
		if req.Header.Get("Origin") != "https://studio.example" {
			return mode, errors.New("blocked")
		}
		return mode, nil
	}})
	for _, tc := range []struct {
		origin string
		want   int
	}{{"", 403}, {"https://untrusted.example", 403}, {"https://studio.example", 401}} {
		req := httptest.NewRequest("GET", "/lgtm.v1.Voice/Call", nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != tc.want {
			t.Errorf("origin %q got %d, want %d", tc.origin, rr.Code, tc.want)
		}
	}
}
