package settings_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// setRequest returns a keyed request to replace the settings from a base revision.
func setRequest(key string, base uint64, s *lgtmv1.ServiceSettings) *connect.Request[lgtmv1.SetServiceSettingsRequest] {
	req := connect.NewRequest(&lgtmv1.SetServiceSettingsRequest{BaseRevision: base, Settings: s})
	if key != "" {
		req.Header().Set(store.RequestKeyHeader, key)
	}
	return req
}

// The record starts with the defaults, takes the owner's public address as an origin, refuses a
// change from an older revision, and refuses an address that is not http or https.
func TestServiceSettingsRecord(t *testing.T) {
	db := migrated.NewStore(t, "settings_record", settings.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{FallbackAddress: "http://127.0.0.1:9000"})
	ctx := t.Context()

	var first *lgtmv1.ServiceSettings
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		first, err = settings.Read(ctx, tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if first.GetRevision() != 1 || first.GetGithubAs() != lgtmv1.GithubAs_GITHUB_AS_BOT || !first.GetStall().GetOn() ||
		first.GetStall().GetWorkerMinutes() != 10 || first.GetPublicAddress() != "" {
		t.Fatalf("The settings of a new server are %v.", first)
	}

	next := &lgtmv1.ServiceSettings{PublicAddress: "HTTPS://Studio.Example.COM/", RemoveAgentCredits: true}
	saved, err := service.SetServiceSettings(ctx, setRequest("key-1", 1, next))
	if err != nil {
		t.Fatalf("Saving the settings failed: %v", err)
	}
	if got := saved.Msg.GetSettings(); got.GetRevision() != 2 || got.GetPublicAddress() != "https://studio.example.com" ||
		!got.GetRemoveAgentCredits() || got.GetGithubAs() != lgtmv1.GithubAs_GITHUB_AS_BOT {
		t.Fatalf("The saved settings are %v.", got)
	}
	// The same key answers the same record without a second write.
	again, err := service.SetServiceSettings(ctx, setRequest("key-1", 1, next))
	if err != nil || again.Msg.GetSettings().GetRevision() != 2 {
		t.Fatalf("A repeated request answered %v, %v.", again, err)
	}

	_, err = service.SetServiceSettings(ctx, setRequest("key-2", 1, &lgtmv1.ServiceSettings{}))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A change from an older revision answered %v.", err)
	}
	for _, address := range []string{"ftp://studio.example.com", "https://studio.example.com/a/../b", "https://user@studio.example.com"} {
		_, err = service.SetServiceSettings(ctx, setRequest("key-"+address, 2, &lgtmv1.ServiceSettings{PublicAddress: address}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("The address %s answered %v.", address, err)
		}
	}
	if _, err = service.SetServiceSettings(ctx, setRequest("", 2, &lgtmv1.ServiceSettings{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A change without a request key answered %v.", err)
	}

	var address string
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		address, err = settings.PublicAddress(ctx, tx, "http://127.0.0.1:9000")
		return err
	}); err != nil || address != "https://studio.example.com" {
		t.Fatalf("The public address is %q, %v.", address, err)
	}
}

// App mode uses the repository's bot or authorized owner. Token mode uses the first usable
// personal connection. The project can override credit removal in either mode.
func TestGitChoice(t *testing.T) {
	db := migrated.NewStore(t, "settings_git", settings.Migrations(), projects.Migrations(), connections.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id, via) VALUES
    ('early', 'Early', now() - interval '2 hours', true, 1, 'token'),
    ('maya-okafor', 'Maya-Okafor', now() - interval '1 hour', false, 2, 'token'),
    ('later', 'Later', now(), false, 3, 'token'),
    ('studio-team', 'Studio-Team', now(), false, 4, 'app');
INSERT INTO github_apps (app_id, login_key, slug, client_id, bot_user_id, installation_id,
    owner_authorized, owner_login, owner_user_id, created_at)
    VALUES (10, 'studio-team', 'lgtm-studio-team', 'client-id', 20, 30, true, 'Studio-Owner', 40, now());
INSERT INTO repositories (id, name, main_branch, remote, remote_omitted) VALUES
    ('repository', 'repo', 'main', 'https://github.com/Studio-Team/repo.git', false),
    ('other-forge', 'other', 'main', 'https://gitlab.example.invalid/Studio-Team/other.git', false);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES
    ('own', 'repository', 'folder', 'machine', 'lead-1', 'Own', 'goal'),
    ('plain', 'repository', 'folder', 'machine', 'lead-2', 'Plain', 'goal'),
    ('other', 'other-forge', 'other-folder', 'machine', 'lead-3', 'Other', 'goal');
UPDATE projects SET github_as = 1, remove_credits = false WHERE id = 'own';`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	app, err := service.SetServiceSettings(ctx, setRequest("key-me", 1, &lgtmv1.ServiceSettings{
		GithubMode: lgtmv1.GithubMode_GITHUB_MODE_APP, GithubAs: lgtmv1.GithubAs_GITHUB_AS_OWNER, RemoveAgentCredits: true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	choice := func(projectID string) settings.GitChoice {
		t.Helper()
		var got settings.GitChoice
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			got, err = settings.Git(ctx, tx, projectID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	plain := choice("plain")
	if plain.Mode != lgtmv1.GithubMode_GITHUB_MODE_APP || plain.As != lgtmv1.GithubAs_GITHUB_AS_OWNER ||
		plain.Identity.GetName() != "Studio-Owner" || plain.Identity.GetEmail() != "40+Studio-Owner@users.noreply.github.com" ||
		plain.Repository != "Studio-Team/repo" || !plain.RemoveCredits {
		t.Fatalf("A project that inherits Me in App mode has %v.", plain)
	}
	own := choice("own")
	if own.Mode != lgtmv1.GithubMode_GITHUB_MODE_APP || own.As != lgtmv1.GithubAs_GITHUB_AS_BOT ||
		own.Identity.GetName() != "lgtm-studio-team[bot]" || own.Identity.GetEmail() != "20+lgtm-studio-team[bot]@users.noreply.github.com" ||
		own.RemoveCredits {
		t.Fatalf("A project that chooses the App bot and keeps credits has %v.", own)
	}
	other := choice("other")
	if other.Identity != nil || other.Repository != "" || !other.RemoveCredits {
		t.Fatalf("A project on another forge should keep its checkout identity and service credit setting, got %v.", other)
	}
	if _, err := service.SetServiceSettings(ctx, setRequest("key-token", app.Msg.GetSettings().GetRevision(), &lgtmv1.ServiceSettings{
		GithubMode: lgtmv1.GithubMode_GITHUB_MODE_TOKEN, GithubAs: lgtmv1.GithubAs_GITHUB_AS_OWNER, RemoveAgentCredits: true,
	})); err != nil {
		t.Fatal(err)
	}
	own = choice("own")
	if own.Mode != lgtmv1.GithubMode_GITHUB_MODE_TOKEN || own.As != lgtmv1.GithubAs_GITHUB_AS_OWNER ||
		own.Identity.GetName() != "Maya-Okafor" || own.Identity.GetEmail() != "2+Maya-Okafor@users.noreply.github.com" ||
		own.RemoveCredits {
		t.Fatalf("A project with a saved bot choice should use the first usable personal token identity in Token mode, got %v.", own)
	}
}

// The update check answers no source without LGTM_RELEASE_URL, newer for a newer release, and
// unreadable for an answer that is not a release.
func TestCheckForUpdate(t *testing.T) {
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/newer":
			_, _ = w.Write([]byte(`{"version":"v999.0.0"}`))
		case "/older":
			_, _ = w.Write([]byte(`{"version":"0.0.1"}`))
		default:
			http.Error(w, "none", http.StatusNotFound)
		}
	}))
	t.Cleanup(release.Close)
	check := func(address string) *lgtmv1.CheckForUpdateResponse {
		t.Helper()
		service := settings.NewService(nil, nil, nil, t.Context(), settings.Options{ReleaseURL: address, HTTP: &http.Client{Timeout: 5 * time.Second}})
		response, err := service.CheckForUpdate(t.Context(), connect.NewRequest(&lgtmv1.CheckForUpdateRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return response.Msg
	}
	if got := check(""); got.GetResult() != lgtmv1.UpdateCheck_UPDATE_CHECK_NO_SOURCE {
		t.Fatalf("Without a source the check answered %v.", got)
	}
	if got := check(release.URL + "/newer"); got.GetResult() != lgtmv1.UpdateCheck_UPDATE_CHECK_NEWER || got.GetNewestVersion() != "v999.0.0" {
		t.Fatalf("A newer release answered %v.", got)
	}
	if got := check(release.URL + "/older"); got.GetResult() != lgtmv1.UpdateCheck_UPDATE_CHECK_UP_TO_DATE {
		t.Fatalf("An older release answered %v.", got)
	}
	if got := check(release.URL + "/missing"); got.GetResult() != lgtmv1.UpdateCheck_UPDATE_CHECK_UNREADABLE {
		t.Fatalf("A missing release answered %v.", got)
	}
}

// A restart needs a request key, and a repeated key does not restart again.
func TestRestartServerOnce(t *testing.T) {
	db := migrated.NewStore(t, "settings_restart", settings.Migrations())
	restarts := 0
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{Restart: func() { restarts++ }})
	request := func(key string) error {
		req := connect.NewRequest(&lgtmv1.RestartServerRequest{})
		if key != "" {
			req.Header().Set(store.RequestKeyHeader, key)
		}
		_, err := service.RestartServer(t.Context(), req)
		return err
	}
	if err := request(""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A restart without a key answered %v.", err)
	}
	if err := errors.Join(request("restart-1"), request("restart-1")); err != nil || restarts != 1 {
		t.Fatalf("Two requests with one key restarted %d times, %v.", restarts, err)
	}
	unset := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
	if _, err := unset.RestartServer(t.Context(), connect.NewRequest(&lgtmv1.RestartServerRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("A server without a restart answered %v.", err)
	}
}
