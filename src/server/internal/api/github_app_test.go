package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestGitHubAppCallbackRequiresTheOwnerSession(t *testing.T) {
	db := migrated.NewStore(t, "github_callback_session", auth.Migrations())
	password := newTestPassword(t, testPassword)
	sessions := auth.NewSessions(db, password)
	origin := testOriginPolicy(t, "https://studio.example.com")
	called := false
	handler := api.NewHandler(api.Options{
		Sessions: sessions, Origins: origin,
		GitHubAppCallback: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			if _, ok := api.SessionVerifier(r.Context()); !ok {
				t.Error("The callback did not receive a verified session.")
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	})
	path := "/github/app/created?code=example"
	request := httptest.NewRequest(http.MethodGet, path, nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if called || res.Code != http.StatusUnauthorized {
		t.Fatal("A request without an owner session reached the callback.")
	}
	request.Header.Set("Sec-Fetch-Mode", "navigate")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if called || res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "location.replace(url)") ||
		res.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("The cross-site return did not first continue on the app origin.")
	}
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, path+"&continue=1", nil)
	request.AddCookie(&http.Cookie{Name: auth.SecureCookieName, Value: token})
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if !called || res.Code != http.StatusNoContent || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("The authenticated same-origin continuation did not reach the callback.")
	}
}
