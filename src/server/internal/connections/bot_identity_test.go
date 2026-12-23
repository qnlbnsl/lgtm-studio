package connections_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestGitHubAppManifestTargetsTheChosenOrganization(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "github_app_manifest", connections.Migrations(), settings.Migrations())
	service, err := connections.NewService(db, &memorySecrets{values: make(map[string][]byte)}, connections.Options{
		PublicAddress: "https://studio.example.com",
		WebBase:       "http://127.0.0.1:9999",
	})
	if err != nil {
		t.Fatal(err)
	}
	organization := strings.Repeat("a", 39)
	reply, err := service.StartGitHubApp(t.Context(), connect.NewRequest(&webv1.StartGitHubAppRequest{Organization: &organization}))
	if err != nil {
		t.Fatal(err)
	}
	post, err := url.Parse(reply.Msg.GetPostAddress())
	if err != nil || post.Path != "/organizations/"+organization+"/settings/apps/new" || len(post.Query().Get("state")) != 43 {
		t.Fatalf("The manifest post address was %q.", reply.Msg.GetPostAddress())
	}
	var manifest struct {
		Name          string            `json:"name"`
		Public        bool              `json:"public"`
		Redirect      string            `json:"redirect_url"`
		Setup         string            `json:"setup_url"`
		Callbacks     []string          `json:"callback_urls"`
		Permissions   map[string]string `json:"default_permissions"`
		OAuth         bool              `json:"request_oauth_on_install"`
		SetupOnUpdate bool              `json:"setup_on_update"`
	}
	if err := json.Unmarshal([]byte(reply.Msg.GetManifest()), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Name) != 34 || manifest.Public || !manifest.OAuth || !manifest.SetupOnUpdate ||
		manifest.Redirect != "https://studio.example.com/github/app/created" || manifest.Setup != "https://studio.example.com/github/app/installed" ||
		len(manifest.Callbacks) != 1 || manifest.Callbacks[0] != "https://studio.example.com/github/app/authorized" ||
		manifest.Permissions["contents"] != "write" || manifest.Permissions["pull_requests"] != "write" ||
		manifest.Permissions["workflows"] != "write" || manifest.Permissions["metadata"] != "read" ||
		manifest.Permissions["emails"] != "read" || manifest.Permissions["git_signing_ssh_public_keys"] != "write" ||
		manifest.Permissions["checks"] != "read" || manifest.Permissions["statuses"] != "read" ||
		manifest.Permissions["actions"] != "write" || manifest.Permissions["issues"] != "write" ||
		manifest.Permissions["secrets"] != "write" || manifest.Permissions["actions_variables"] != "write" ||
		manifest.Permissions["environments"] != "write" || manifest.Permissions["repository_creation"] != "write" ||
		manifest.Permissions["administration"] != "read" || manifest.Permissions["deployments"] != "read" ||
		manifest.Permissions["vulnerability_alerts"] != "read" || manifest.Permissions["security_events"] != "read" ||
		manifest.Permissions["secret_scanning_alerts"] != "read" ||
		len(manifest.Permissions) != 19 {
		t.Fatalf("The manifest was %s.", reply.Msg.GetManifest())
	}
}

func TestGitHubAppCredentialsFollowTheInstallationAndServerMode(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "github_app_credentials", projects.Migrations(), agents.Migrations(), settings.Migrations(), connections.Migrations())
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	start := time.Now().Truncate(time.Second)
	var elapsed atomic.Int64
	now := func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	var scopedCalls, refreshes, notices atomic.Int32
	var appDenied, refreshDenied, rateLimited atomic.Bool
	var repositorySelection atomic.Value
	repositorySelection.Store("selected")
	personal := strings.Repeat("a", 8192)
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := map[string]any{"login": "Octo", "id": 101, "type": "User"}
		installation := map[string]any{
			"id": 9, "app_id": 8, "account": account, "repository_selection": repositorySelection.Load(),
		}
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		var reply any
		switch r.URL.Path {
		case "/app-manifests/expired/conversions":
			w.WriteHeader(http.StatusNotFound)
			return
		case "/app-manifests/create/conversions":
			reply = map[string]any{"id": 8, "slug": "lgtm-octo", "client_id": "client-8", "client_secret": "secret-8", "pem": string(privateKey), "owner": account}
		case "/users/lgtm-octo[bot]":
			reply = map[string]any{"id": 202}
		case "/app/installations/9/access_tokens":
			var request struct {
				Repositories []string          `json:"repositories"`
				Permissions  map[string]string `json:"permissions"`
			}
			if r.Method != http.MethodPost || strings.Count(token, ".") != 2 || json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Error("The server did not ask as the App.")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			parts := strings.Split(token, ".")
			claims, err := base64.RawURLEncoding.DecodeString(parts[1])
			var jwt struct {
				Issuer    string `json:"iss"`
				IssuedAt  int64  `json:"iat"`
				ExpiresAt int64  `json:"exp"`
			}
			signature, signatureErr := base64.RawURLEncoding.DecodeString(parts[2])
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if err != nil || signatureErr != nil || json.Unmarshal(claims, &jwt) != nil ||
				jwt.Issuer != "client-8" || jwt.IssuedAt != now().Add(-time.Minute).Unix() ||
				jwt.ExpiresAt != now().Add(9*time.Minute).Unix() ||
				rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], signature) != nil {
				t.Error("The App request did not carry the expected signed JWT.")
			}
			scope := "metadata"
			if len(request.Repositories) != 0 {
				scopedCalls.Add(1)
				switch {
				case appDenied.Load():
					w.WriteHeader(http.StatusUnauthorized)
					return
				case rateLimited.Load():
					w.Header().Set("Retry-After", "100000")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				case len(request.Repositories) != 1 || request.Repositories[0] != "demo":
					w.WriteHeader(http.StatusUnprocessableEntity)
					return
				}
				if request.Permissions["contents"] != "write" || request.Permissions["pull_requests"] != "write" || request.Permissions["workflows"] != "write" {
					t.Error("The repository-scoped token did not request the approved permissions.")
				}
				scope = "installation"
			}
			reply = map[string]any{"token": scope + "-credential", "expires_at": now().Add(time.Hour)}
		case "/installation/repositories", "/user/installations/9/repositories":
			reply = map[string]any{"total_count": 1, "repositories": []any{map[string]any{"full_name": "Octo/demo"}}}
		case "/app/installations/9":
			if strings.Count(token, ".") != 2 {
				t.Error("The setup route did not verify the installation as the App.")
			}
			reply = installation
		case "/login/oauth/access_token":
			if r.ParseForm() != nil || r.Form.Get("client_id") != "client-8" || r.Form.Get("client_secret") != "secret-8" {
				t.Error("The server sent the wrong App credentials.")
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				if r.Form.Get("refresh_token") != "refresh-first" && !refreshDenied.Load() {
					t.Error("The server renewed the wrong token.")
				}
				refreshes.Add(1)
				if refreshDenied.Load() {
					reply = map[string]any{"error": "bad_refresh_token"}
				} else {
					reply = ownerTokenReply("second")
				}
			} else {
				reply = ownerTokenReply("first")
			}
		case "/user":
			if token != personal && token != "owner-first" {
				t.Error("The server looked up the wrong owner credential.")
			}
			reply = account
		case "/user/installations":
			reply = map[string]any{"installations": []any{installation}}
		case "/repos/Octo/demo/pulls":
			if r.Method != http.MethodPost || token != "installation-credential" {
				t.Error("The server did not open the pull request as the installation.")
			}
			reply = map[string]any{"html_url": "https://github.com/Octo/demo/pull/1"}
		default:
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(reply); err != nil {
			t.Error(err)
		}
	}))
	defer standIn.Close()
	secrets := &memorySecrets{values: make(map[string][]byte)}
	service, err := connections.NewService(db, secrets, connections.Options{
		PublicAddress: "https://studio.example.com", WebBase: standIn.URL, APIBase: standIn.URL, Now: now,
		NotifyPushFailure: func(context.Context, *store.Tx, string) error { notices.Add(1); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	state := func() string {
		t.Helper()
		res, err := service.StartGitHubApp(ctx, connect.NewRequest(&webv1.StartGitHubAppRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(res.Msg.GetPostAddress())
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("state")
	}
	callback := func(path string, params url.Values) *url.URL {
		t.Helper()
		w := httptest.NewRecorder()
		service.AppCallback(w, httptest.NewRequest(http.MethodGet, path+"?"+params.Encode(), nil).WithContext(ctx))
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther {
			t.Fatalf("The callback returned %d and %v.", w.Code, err)
		}
		return location
	}
	create := func(state, code string) *url.URL {
		return callback("/github/app/created", url.Values{"state": {state}, "code": {code}})
	}
	if got := appError(t, create(strings.Repeat("x", 43), "create")); got != "GitHub's answer did not match this server." {
		t.Fatal(got)
	}
	oldState := state()
	elapsed.Store(int64(time.Hour))
	if got := appError(t, create(oldState, "create")); got != "GitHub's answer expired." {
		t.Fatal(got)
	}
	if got := appError(t, create(state(), "expired")); got != "GitHub's answer expired." {
		t.Fatal(got)
	}
	createdState := state()
	install := create(createdState, "create")
	if install.Path != "/apps/lgtm-octo/installations/new" {
		t.Fatal(install)
	}
	pending, err := service.ListGitHubAccounts(ctx, connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil || len(pending.Msg.GetAccounts()) != 0 {
		t.Fatal("A registration without an installation appeared as a connected account.")
	}
	if got := appError(t, create(createdState, "create")); got != "GitHub's answer did not match this server." {
		t.Fatal(got)
	}
	result := callback("/github/app/installed", url.Values{
		"setup_action": {"install"}, "installation_id": {"9"}, "state": {install.Query().Get("state")},
	})
	if appError(t, result) != "" {
		t.Fatal(result)
	}
	list := func() *webv1.ListGitHubAccountsResponse {
		t.Helper()
		response, err := service.ListGitHubAccounts(ctx, connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return response.Msg
	}
	accounts := list()
	app := accounts.Accounts[0]
	if app.GetOwnerAuthorized() || app.GetRepositoryCount() != 1 || app.GetBotName() != "lgtm-octo[bot]" ||
		app.GetInstallationLink() == "" || accounts.GetModeInUse() != webv1.GithubMode_GITHUB_MODE_APP {
		t.Fatal("Installation without the owner's authorization did not connect the App.")
	}
	authorize, err := service.AuthorizeGitHubApp(ctx, connect.NewRequest(&webv1.AuthorizeGitHubAppRequest{Login: "Octo"}))
	if err != nil {
		t.Fatal(err)
	}
	authAddress, err := url.Parse(authorize.Msg.GetAddress())
	if err != nil {
		t.Fatal(err)
	}
	result = callback("/github/app/authorized", url.Values{"state": {authAddress.Query().Get("state")}, "code": {"authorize"}})
	if appError(t, result) != "" || !list().Accounts[0].GetOwnerAuthorized() {
		t.Fatal("The signed-in installation owner was not authorized.")
	}
	if _, err := service.ConnectGitHub(ctx, keyed(&webv1.ConnectGitHubRequest{Token: personal + "a"}, "oversize")); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("A token longer than 8,192 bytes was accepted.")
	}
	if _, err := service.ConnectGitHub(ctx, keyed(&webv1.ConnectGitHubRequest{Token: personal}, "connect-personal")); err != nil {
		t.Fatal(err)
	}
	if got := list(); got.GetModeInUse() != webv1.GithubMode_GITHUB_MODE_APP || len(got.Accounts) != 2 {
		t.Fatal("Connecting the same account by token changed the active App mode.")
	}

	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted, remote) VALUES
    ('demo', 'demo', 'main', false, 'git@github.com:Octo/demo.git'),
    ('outside', 'outside', 'main', false, 'https://github.com/Octo/outside'),
    ('local', 'local', 'main', false, '/tmp/example.git');
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES
    ('folder', 'demo', 'machine', '/work/demo'), ('outside', 'outside', 'machine', '/work/outside'),
    ('local', 'local', 'machine', '/work/local');
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, github_as) VALUES
    ('work', 'demo', 'folder', 'machine', 'lead', 'Work', 'Build', 'feature', 2);`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	get := func(folder string) (*linkv1.GetPushTokenResponse, error) {
		t.Helper()
		var reply *linkv1.GetPushTokenResponse
		var answer error
		err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			reply, answer = service.HandOutPushToken(ctx, tx, "machine", &linkv1.GetPushTokenRequest{FolderId: folder})
			var commit interface{ CommitRefusal() *connect.Error }
			if errors.As(answer, &commit) {
				answer = commit.CommitRefusal()
				return nil
			}
			return answer
		})
		if answer != nil {
			return nil, answer
		}
		return reply, err
	}
	bot, err := get("folder")
	if err != nil || bot.GetPushPath() != linkv1.PushPath_PUSH_PATH_GITHUB_API || bot.GetToken() != "installation-credential" ||
		bot.GetIdentity().GetEmail() != "202+lgtm-octo[bot]@users.noreply.github.com" || !bot.GetExpiresAt().AsTime().Equal(now().Add(time.Hour)) {
		t.Fatalf("The bot did not receive an installation credential and identity: %v.", err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		reply, err := service.HandOutPushTokenForBranch(ctx, tx, "machine", &linkv1.GetPushTokenRequest{FolderId: "folder"}, "", "feature")
		if err != nil {
			return err
		}
		if reply.GetToken() != "owner-first" || reply.GetIdentity().GetName() != "Octo" {
			return errors.New("The work project's identity override did not apply to its branch.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := get("folder"); err != nil || scopedCalls.Load() != 1 {
		t.Fatal("The bot's credential was fetched again while cacheable.")
	}
	if _, err := get("outside"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("The App handed out a push credential outside its selection.")
	}
	if local, err := get("local"); err != nil || !local.GetMachineCredentials() || local.GetToken() != "" || local.GetIdentity() != nil {
		t.Fatal("A local remote did not use machine credentials.")
	}
	pull, err := service.OpenPullRequest(ctx, "", "git@github.com:Octo/demo.git", connections.PullRequest{Title: "Demo", Head: "demo", Base: "main"})
	if err != nil || pull != "https://github.com/Octo/demo/pull/1" {
		t.Fatalf("Opening the pull request returned %q and %v.", pull, err)
	}

	settingsService := settings.NewService(db, nil, nil, ctx, settings.Options{})
	pick := func(key string, mode webv1.GithubMode, as webv1.GithubAs) error {
		t.Helper()
		var base *webv1.ServiceSettings
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			base, err = settings.Read(ctx, tx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		base.GithubMode, base.GithubAs = mode, as
		_, err := settingsService.SetServiceSettings(ctx, keyed(&webv1.SetServiceSettingsRequest{BaseRevision: base.Revision, Settings: base}, key))
		return err
	}
	const (
		appMode   = webv1.GithubMode_GITHUB_MODE_APP
		tokenMode = webv1.GithubMode_GITHUB_MODE_TOKEN
		owner     = webv1.GithubAs_GITHUB_AS_OWNER
		botAs     = webv1.GithubAs_GITHUB_AS_BOT
	)
	if err := pick("token-mode", tokenMode, botAs); err != nil {
		t.Fatal(err)
	}
	if me, err := get("folder"); err != nil || me.GetToken() != personal ||
		me.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT || me.GetIdentity().GetEmail() != "101+Octo@users.noreply.github.com" {
		t.Fatalf("Token mode did not override the saved bot choice: %v.", err)
	}
	if err := pick("app-mode", appMode, owner); err != nil {
		t.Fatal(err)
	}
	elapsed.Store(int64(3*time.Hour - 5*time.Minute))
	if me, err := get("folder"); err != nil || me.GetToken() != "owner-second" ||
		me.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT || refreshes.Load() != 1 {
		t.Fatalf("The owner token was not renewed: %v.", err)
	}
	raw, _, err := secrets.ReadSecret(ctx, "github/apps/8/owner")
	if err != nil || !strings.Contains(string(raw), "refresh-second") || strings.Contains(string(raw), "refresh-first") {
		t.Fatal("The renewed pair did not replace the original refresh token.")
	}
	elapsed.Store(int64(5*time.Hour - 10*time.Minute))
	refreshDenied.Store(true)
	if _, err := get("folder"); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		list().Accounts[0].GetOwnerAuthorized() || notices.Load() != 1 {
		t.Fatal("An ended authorization was not persisted or announced.")
	}
	if err := pick("app-bot", appMode, botAs); err != nil {
		t.Fatal(err)
	}
	repositorySelection.Store("all")
	result = callback("/github/app/installed", url.Values{"setup_action": {"update"}, "installation_id": {"9"}})
	if appError(t, result) != "" || !list().Accounts[0].GetAllRepositories() {
		t.Fatal("An installation update did not reread its selection.")
	}
	rateLimited.Store(true)
	_, err = get("folder")
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != connect.CodeResourceExhausted || refusal.Meta().Get("Retry-After") != "900" {
		t.Fatal("The rate-limit response did not carry a bounded wait.")
	}
	rateLimited.Store(false)
	appDenied.Store(true)
	if _, err := get("folder"); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		!list().Accounts[0].GetRefused() || notices.Load() != 2 {
		t.Fatal("An App that GitHub refused was not marked or announced.")
	}

	if _, err := service.DisconnectGitHub(ctx, keyed(&webv1.DisconnectGitHubRequest{Login: "Octo", ConnectedBy: appMode}, "remove-app")); err != nil {
		t.Fatal(err)
	}
	if got := list(); got.GetModeInUse() != tokenMode || len(got.Accounts) != 1 ||
		got.Accounts[0].GetConnectedBy() != tokenMode {
		t.Fatal("Removing the last App did not switch to Token mode.")
	}
	if _, found, err := secrets.ReadSecret(ctx, "github/apps/8"); err != nil || found {
		t.Fatal("The removed App's credentials remained.")
	}
	if err := pick("unsupported-mode", appMode, botAs); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("Saving App mode without an installation was accepted.")
	}
}

func ownerTokenReply(suffix string) map[string]any {
	return map[string]any{
		"access_token": "owner-" + suffix, "refresh_token": "refresh-" + suffix,
		"expires_in": 7200, "refresh_token_expires_in": 28800,
	}
}

func TestRefusedPushInstallationMarksOnlyTheIssuedApp(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "github_push_refusal", connections.Migrations(), notify.Migrations())
	service, err := connections.NewService(db, &memorySecrets{}, connections.Options{
		NotifyPushFailure: notify.RecordGitHubPushFailure,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, via, connected_at) VALUES
    ('octo', 'Octo', 'app', now()), ('octo', 'Octo', 'token', now()), ('another', 'Another', 'app', now());
INSERT INTO github_apps (app_id, login_key, slug, client_id, bot_user_id, installation_id, created_at) VALUES
    (8, 'octo', 'octo-bot', 'client-8', 80, 9, now()), (10, 'another', 'another-bot', 'client-10', 100, 11, now());`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{19, 9, 9} {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return service.RefusePushInstallation(ctx, tx, id)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var refused []string
		if err := tx.QueryRow(ctx, `SELECT array_agg(login_key || '/' || via)
FROM github_accounts WHERE refused`).Scan(&refused); err != nil {
			return err
		}
		var notices []string
		if err := tx.QueryRow(ctx, "SELECT array_agg(title) FROM notifications").Scan(&notices); err != nil {
			return err
		}
		if len(refused) != 1 || refused[0] != "octo/app" ||
			len(notices) != 1 || notices[0] != "GitHub refused the App of Octo." {
			t.Fatalf("The refused installation produced %v and bell entries %v.", refused, notices)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// appError returns the error that a callback leaves in the route of the interface, which is the
// fragment of the address.
func appError(t *testing.T, location *url.URL) string {
	t.Helper()
	path, query, _ := strings.Cut(location.Fragment, "?")
	values, err := url.ParseQuery(query)
	if err != nil || location.Path != "/" || path != "/settings" || values.Get("section") != "connections" {
		t.Fatalf("The callback went to %s, want the connections of the settings.", location)
	}
	return values.Get("github_app_error")
}
