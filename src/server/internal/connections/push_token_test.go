package connections_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestPushTokenIsForTheConnectedAccountAndMachineFolder(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "push_token", projects.Migrations(), settings.Migrations(), connections.Migrations())
	secrets := &memorySecrets{values: make(map[string][]byte)}
	github := httptest.NewServer(new(gitHub))
	t.Cleanup(github.Close)
	service, err := connections.NewService(db, secrets, connections.Options{APIBase: github.URL})
	if err != nil {
		t.Fatal(err)
	}
	issuer, ok := any(service).(interface {
		HandOutPushToken(context.Context, *store.Tx, string, *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error)
	})
	if !ok {
		t.Fatal("Connections cannot hand out push credentials for a folder.")
	}

	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id) VALUES
    ('refused', 'Refused', now() - interval '2 hours', true, 1),
    ('octo', 'Octo', now() - interval '1 hour', false, 2),
    ('later', 'Later', now(), false, 3);
INSERT INTO repositories (id, name, main_branch, remote, remote_omitted) VALUES
    ('repo', 'repo', 'main', 'https://github.com/Octo/repo.git', false),
    ('local', 'local', 'main', NULL, true);
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES
    ('folder', 'repo', 'machine', '/work/repo'),
    ('local-folder', 'local', 'machine', '/work/local');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := secrets.WriteSecret(ctx, "github/octo", []byte(octoToken)); err != nil {
		t.Fatal(err)
	}

	set := func(revision uint64, as webv1.GithubAs) {
		t.Helper()
		s := settings.NewService(db, nil, nil, ctx, settings.Options{})
		_, err := s.SetServiceSettings(ctx, keyed(&webv1.SetServiceSettingsRequest{
			BaseRevision: revision, Settings: &webv1.ServiceSettings{GithubAs: as},
		}, "set-push-account-"+as.String()))
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func(machineID, folderID string) (*linkv1.GetPushTokenResponse, error) {
		t.Helper()
		var reply *linkv1.GetPushTokenResponse
		var refusal error
		err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			reply, refusal = issuer.HandOutPushToken(ctx, tx, machineID, &linkv1.GetPushTokenRequest{FolderId: folderID})
			return refusal
		})
		if refusal != nil {
			return reply, refusal
		}
		return reply, err
	}

	set(1, webv1.GithubAs_GITHUB_AS_OWNER)
	started := time.Now()
	reply, err := get("machine", "folder")
	if err != nil || reply.GetToken() != octoToken || reply.GetMachineCredentials() || reply.GetRepository() != "Octo/repo" ||
		reply.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT ||
		reply.GetIdentity().GetName() != "Octo" || reply.GetIdentity().GetEmail() != "2+Octo@users.noreply.github.com" {
		t.Fatal("The machine did not receive the first available connected account's credentials.")
	}
	if expiry := reply.GetExpiresAt().AsTime(); !expiry.After(started) || expiry.After(time.Now().Add(time.Hour)) {
		t.Error("The push credentials expire outside the next hour.")
	}
	if reply, err := get("other", "folder"); reply != nil || connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Error("The machine could request credentials for a folder on another machine.")
	}
	set(2, webv1.GithubAs_GITHUB_AS_BOT)
	if reply, err := get("machine", "folder"); err != nil || reply.GetToken() != octoToken || reply.GetIdentity().GetName() != "Octo" {
		t.Error("Token mode should keep the owner's credential and identity when the saved App preference is the bot.")
	}
	if reply, err := get("machine", "local-folder"); err != nil || !reply.GetMachineCredentials() ||
		reply.GetToken() != "" || reply.GetIdentity() != nil || reply.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT {
		t.Error("The folder without a GitHub remote should use the machine's Git credentials and identity.")
	}
}
