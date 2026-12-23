package settings_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestWebsiteAccessAppliesOnlyTheCurrentRequest(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "website_access", settings.Migrations(), auth.Migrations())
	password, err := auth.NewPassword("test website password")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(db, password)
	service := settings.NewService(db, sessions, nil, t.Context(), settings.Options{
		FallbackAddress: "http://127.0.0.1:8787", WebsiteHTTPSPort: 8788, DisplayPorts: []int{8790},
	})
	if err := service.LoadWebsiteAccess(t.Context()); err != nil {
		t.Fatal(err)
	}
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	verifier, ok := auth.TokenVerifier(token)
	if !ok {
		t.Fatal("The issued browser session has no verifier.")
	}
	ctx := t.Context()
	read := func() settings.WebsiteAccess {
		t.Helper()
		got, err := service.ReadWebsiteAccess(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	gateway := service.WebsiteGateway(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	checkGateway := func(path string, port int, want int) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("X-Forwarded-Proto", "http")
		request.Header.Set("X-Forwarded-Host", "127.0.0.1:"+strconv.Itoa(port))
		response := httptest.NewRecorder()
		gateway.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("Gateway request %s on port %d returned %d, want %d.", path, port, response.Code, want)
		}
	}
	if got := read(); !got.Enabled || !got.EffectiveEnabled || got.Port != 8787 || got.EffectivePort != 8787 {
		t.Fatalf("The defaults must follow the deployment, got %+v.", got)
	}
	for i, invalid := range []*lgtmv1.ServiceSettings{
		{SitePort: proto.Uint32(1023)}, {SitePort: proto.Uint32(65536)}, {SitePort: proto.Uint32(8788)},
		{SitePort: proto.Uint32(8790)}, {SiteCheckIntervalSeconds: proto.Uint32(4)}, {SiteCheckIntervalSeconds: proto.Uint32(121)},
	} {
		if _, err := service.SetServiceSettings(ctx, setRequest(string(rune('a'+i)), 1, invalid)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("Invalid settings %v returned %v.", invalid, err)
		}
	}
	save := func(base uint64, key string, next *lgtmv1.ServiceSettings) {
		t.Helper()
		if _, err := service.SetServiceSettings(ctx, setRequest(key, base, next)); err != nil {
			t.Fatal(err)
		}
	}
	save(1, "remote", &lgtmv1.ServiceSettings{SitePort: proto.Uint32(18887), SiteCheckIntervalSeconds: proto.Uint32(5)})
	pending := read()
	if pending.State != lgtmv1.SiteApplyState_SITE_APPLY_STATE_PENDING || pending.EffectivePort != 8787 {
		t.Fatalf("Saving changed the effective state before apply, got %+v.", pending)
	}
	if err := service.ApplyWebsiteAccess(ctx, settings.WebsiteReceipt{Revision: pending.Revision, Action: "failed", Port: 18887}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.State != lgtmv1.SiteApplyState_SITE_APPLY_STATE_FAILED || got.EffectivePort != 8787 {
		t.Fatalf("A failed apply did not preserve the working port, got %+v.", got)
	}
	checkGateway("/internal/website-access", 8787, http.StatusNoContent)
	checkGateway("/internal/website-access", 18887, http.StatusServiceUnavailable)
	save(pending.Revision, "off", &lgtmv1.ServiceSettings{SiteEnabled: proto.Bool(false)})
	off := read()
	if off.Port != 18887 {
		t.Fatalf("An older runner erased the saved port, got %+v.", off)
	}
	if err := service.ApplyWebsiteAccess(ctx, settings.WebsiteReceipt{Revision: pending.Revision, Action: "apply", Port: 18887}); err == nil {
		t.Fatal("A stale receipt applied a newer request.")
	}
	if err := sessions.Check(ctx, verifier); err != nil {
		t.Fatal("Saving the off request revoked a browser session before the host applied it.", err)
	}
	if err := service.ApplyWebsiteAccess(ctx, settings.WebsiteReceipt{Revision: off.Revision, Action: "apply", Port: off.Port}); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Check(ctx, verifier); err != auth.ErrNoSession {
		t.Fatalf("A browser session survived disabling the website, got %v.", err)
	}
	if _, err := sessions.Issue(ctx); err != auth.ErrNoSession {
		t.Fatalf("A browser could sign in while the website was off, got %v.", err)
	}
	checkGateway("/lgtm.v1.SessionService/SignIn", 18887, http.StatusServiceUnavailable)
	checkGateway("/lgtm.link.v1.LinkService/Open", 8787, http.StatusTeapot)
	disabled := read()
	if err := service.ApplyWebsiteAccess(ctx, settings.WebsiteReceipt{Revision: disabled.Revision, Action: "recover", Port: disabled.EffectivePort}); err != nil {
		t.Fatal(err)
	}
	if got := read(); !got.Enabled || !got.EffectiveEnabled || got.State != lgtmv1.SiteApplyState_SITE_APPLY_STATE_APPLIED {
		t.Fatalf("Recovery did not restore the website, got %+v.", got)
	}
	checkGateway("/internal/website-access", 18887, http.StatusNoContent)
	checkGateway("/internal/website-access", 8787, http.StatusServiceUnavailable)
	origins, err := auth.NewOriginPolicy("http://127.0.0.1:8787", nil)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/lgtm.v1.SessionService/GetServer", nil)
	request.Header.Set("Origin", "http://127.0.0.1:18887")
	if mode, err := service.CheckWebsiteOrigin(origins, request); err != nil || mode.Name != auth.CookieName {
		t.Fatalf("The moved website origin does not keep its browser cookie, got %+v, %v.", mode, err)
	}
}

func TestWebsiteAdminChecksTheDeploymentCredential(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "website_credential", settings.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{FallbackAddress: "http://127.0.0.1:8787"})
	handler, err := service.WebsiteAdminHandler(settings.WebsiteAdminDigest("fixture-only key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		key    string
		status int
	}{{"wrong key", http.StatusUnauthorized}, {"fixture-only key", http.StatusOK}} {
		body, err := json.Marshal(settings.WebsiteAdminRequest{Credential: check.key})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/website-access", bytes.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != check.status {
			t.Fatalf("The local read returned %d, want %d.", response.Code, check.status)
		}
	}
}
