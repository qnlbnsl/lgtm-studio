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
	t.Parallel()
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
	// The web server's HTTPS listener names the scheme; a browser there sends Fetch Metadata.
	request.Header.Set("X-Forwarded-Proto", "https")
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

// A browser sends no Fetch Metadata to a page over plain HTTP outside loopback. GitHub's return to a
// plain public address of the local network gets the same-origin continuation, and the continuation
// still needs the owner's session.
func TestGitHubAppReturnOverPlainHTTPContinuesOnTheOrigin(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "github_callback_plain", auth.Migrations())
	sessions := auth.NewSessions(db, newTestPassword(t, testPassword))
	called := 0
	handler := api.NewHandler(api.Options{
		Sessions: sessions, Origins: testOriginPolicy(t, "http://studio.example.test:8787"),
		GitHubAppCallback: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called++
			w.WriteHeader(http.StatusNoContent)
		}),
	})
	path := "/github/app/created?code=example&state=example"
	for _, proto := range []string{"", "http"} {
		request := httptest.NewRequest(http.MethodGet, "http://studio.example.test:8787"+path, nil)
		if proto != "" {
			request.Header.Set("X-Forwarded-Proto", proto)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, request)
		if called != 0 || res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "location.replace(url)") {
			t.Fatalf("The plain return with the scheme %q answered %d, want the continuation page.", proto, res.Code)
		}
	}

	// The continuation without a session is refused, and with the plain session it reaches the callback.
	request := httptest.NewRequest(http.MethodGet, "http://studio.example.test:8787"+path+"&continue=1", nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if called != 0 || res.Code != http.StatusUnauthorized {
		t.Fatalf("The continuation without a session answered %d.", res.Code)
	}
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if called != 1 || res.Code != http.StatusNoContent {
		t.Fatalf("The continuation with the plain session answered %d.", res.Code)
	}
}

func TestGitHubAppCallbackChecksThePlainNetworkHost(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	handler := api.NewHandler(api.Options{
		Sessions: fixture.sessions,
		Origins:  testOriginPolicy(t, loopbackOrigin),
		GitHubAppCallback: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if _, ok := api.SessionVerifier(req.Context()); !ok {
				t.Error("The callback did not receive a verified session.")
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	})
	token, err := fixture.sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const origin = "http://studio.example.test:8080"
	for _, tc := range []struct {
		origin string
		status int
	}{
		{origin, http.StatusNoContent},
		{"http://other.example.test:8080", http.StatusForbidden},
	} {
		request := httptest.NewRequest(http.MethodGet, origin+"/github/app/created?code=example&state=example&continue=1", nil)
		request.Header.Set("Origin", tc.origin)
		request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, request)
		if res.Code != tc.status {
			t.Errorf("The callback with origin %q answered %d, want %d.", tc.origin, res.Code, tc.status)
		}
	}
}
