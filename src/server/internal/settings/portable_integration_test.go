package settings_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func portableServer(t *testing.T) (*servertest.Server, lgtmv1connect.SettingsServiceClient, *pgx.Conn) {
	t.Helper()
	var cfg *pgx.ConnConfig
	server := servertest.Start(t, servertest.Options{
		Password:          "portable setup fixture",
		ConfigurePostgres: func(pool *pgxpool.Config) { cfg = pool.ConnConfig.Copy() },
	})
	db, err := pgx.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	return server, lgtmv1connect.NewSettingsServiceClient(server.HTTPClient, server.URL), db
}

func TestPortableSetupBetweenServers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	source, export, origin := portableServer(t)
	source.Clients(t)
	storetest.Exec(t, origin, `
INSERT INTO repositories (id, name, main_branch, remote_omitted, tracked, clone_link, removed) VALUES
    ('tracked', 'Lake secret', 'private-branch', true, true, 'https://example.invalid/private.git', false),
    ('local', 'App private', 'main', true, false, NULL, false),
    ('removed', 'Old repository', 'main', true, false, NULL, true);
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
    VALUES ('folder', 'local', 'machine', '/private/checkout');
INSERT INTO harness_choices (id, machine_id, harness, present) VALUES
    ('installed', 'machine', 'codex', true), ('duplicate', 'other', 'codex', true),
    ('absent', 'machine', 'cursor', false), ('custom', 'machine', 'private-adapter', true);
INSERT INTO sign_ins (id, harness, name, position, has_token, added_at, secret_changed_at)
    VALUES ('00000000-0000-4000-8000-000000000001', 'claude', 'private account', 0, true, now(), now());`)
	if _, err := export.SetServiceSettings(ctx, setRequest("source", 1, &lgtmv1.ServiceSettings{
		SiteCheckIntervalSeconds: proto.Uint32(20), WorkspaceFolder: "/private/workspace",
		PublicAddress: "https://private.example.invalid", RemoveAgentCredits: true,
	})); err != nil {
		t.Fatal(err)
	}
	file, err := export.GetPortableSetup(ctx, connect.NewRequest(&lgtmv1.GetPortableSetupRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	want := &lgtmv1.PortableSetup{Version: 1, SiteCheckIntervalSeconds: 20, Checklist: &lgtmv1.SetupChecklist{
		Harnesses:    []string{"claude", "codex"},
		Repositories: []*lgtmv1.PortableRepository{{Letters: "AP"}, {Letters: "LS", Tracked: true}},
	}}
	if !proto.Equal(file.Msg, &lgtmv1.GetPortableSetupResponse{Setup: want}) {
		t.Fatalf("The export differs from the allowlist: %v", file.Msg)
	}

	target, client, db := portableServer(t)
	restore := func(key string, change *lgtmv1.RestorePortableSetupRequest) (*lgtmv1.RestorePortableSetupResponse, error) {
		req := connect.NewRequest(change)
		req.Header().Set(store.RequestKeyHeader, key)
		response, err := client.RestorePortableSetup(ctx, req)
		if err != nil {
			return nil, err
		}
		return response.Msg, nil
	}
	change := &lgtmv1.RestorePortableSetupRequest{BaseRevision: 1, Setup: file.Msg.Setup}
	if _, err := client.GetPortableSetup(ctx, connect.NewRequest(&lgtmv1.GetPortableSetupRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("Anonymous export returned %v.", err)
	}
	if _, err := restore("anonymous", change); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("Anonymous restore returned %v.", err)
	}
	target.Clients(t)
	saved, err := client.SetServiceSettings(ctx, setRequest("target", 1, &lgtmv1.ServiceSettings{
		WorkspaceFolder: "/destination", SiteCheckIntervalSeconds: proto.Uint32(45), SitePort: proto.Uint32(17777),
	}))
	if err != nil {
		t.Fatal(err)
	}
	// A failed website change must not become a pending change through restore.
	storetest.Exec(t, db, "INSERT INTO website_access (id, enabled, port, failed_revision) VALUES (1, true, 18888, 2)")
	if _, err := restore("stale", change); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("Restore after a concurrent edit returned %v.", err)
	}
	change.BaseRevision = 2
	if _, err := client.RestorePortableSetup(ctx, connect.NewRequest(change)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("Restore without a request key returned %v.", err)
	}
	invalid := proto.CloneOf(change)
	invalid.Setup.Checklist.Repositories[0].Letters = "../private"
	if _, err := restore("invalid", invalid); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A path in a repository code returned %v.", err)
	}
	for range 2 {
		if result, err := restore("import", change); err != nil || result.GetRevision() != 3 {
			t.Fatalf("Restore and replay must return revision 3, got %v, %v.", result, err)
		}
	}
	conflict := proto.CloneOf(change)
	conflict.Setup.SiteCheckIntervalSeconds++
	if _, err := restore("import", conflict); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("Reusing the same key for a different file returned %v.", err)
	}
	if !storetest.Scalar[bool](t, db, "SELECT enabled AND port = 18888 AND failed_revision = 3 FROM website_access WHERE id = 1") {
		t.Fatal("Restore changed the effective website or revived a failed listener change.")
	}
	expect := saved.Msg.Settings
	expect.Revision, expect.SiteCheckIntervalSeconds, expect.SetupChecklist = 3, proto.Uint32(20), want.Checklist
	if got, err := settings.Read(ctx, db); err != nil || !proto.Equal(got, expect) {
		t.Fatalf("Restored settings are %v, want %v, error %v.", got, expect, err)
	}
	if got, err := client.GetPortableSetup(ctx, connect.NewRequest(&lgtmv1.GetPortableSetupRequest{})); err != nil ||
		!proto.Equal(got.Msg.GetSetup().GetChecklist(), &lgtmv1.SetupChecklist{}) {
		t.Fatalf("The next export included imported hints: %v, %v.", got, err)
	}
	for _, table := range []string{"sign_ins", "sign_in_machines", "github_accounts", "machines", "client_join_tokens", "harness_choices",
		"repositories", "repository_folders", "repository_setups", "link_commands", "agents"} {
		if storetest.Scalar[bool](t, db, "SELECT EXISTS (SELECT FROM "+table+")") {
			t.Errorf("Restoring a checklist populated %s.", table)
		}
	}

	other := &lgtmv1.SetupChecklist{Harnesses: []string{"cursor"}}
	if _, err := client.SetServiceSettings(ctx, setRequest("bypass", 3, &lgtmv1.ServiceSettings{SetupChecklist: other})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A direct checklist edit returned %v.", err)
	}
	edit, err := client.SetServiceSettings(ctx, setRequest("ordinary", 3, &lgtmv1.ServiceSettings{RemoveAgentCredits: true}))
	if err != nil || !proto.Equal(edit.Msg.Settings.SetupChecklist, want.Checklist) {
		t.Fatalf("An unrelated edit lost the checklist: %v, %v.", edit, err)
	}
	change.BaseRevision, change.Setup.Checklist = 4, other
	if _, err := restore("overwrite", change); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("An unconfirmed replacement returned %v.", err)
	}
	change.ReplaceChecklist = true
	if _, err := restore("replace", change); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.Read(ctx, db); err != nil || !proto.Equal(got.SetupChecklist, other) {
		t.Fatalf("The confirmed replacement was not saved: %v, %v.", got, err)
	}
	if _, err := restore("clear", &lgtmv1.RestorePortableSetupRequest{BaseRevision: 5, ClearChecklist: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.Read(ctx, db); err != nil || got.SetupChecklist != nil || got.GetSiteCheckIntervalSeconds() != 20 || !got.RemoveAgentCredits {
		t.Fatalf("Clearing should remove only the checklist: %v, %v.", got, err)
	}
}
