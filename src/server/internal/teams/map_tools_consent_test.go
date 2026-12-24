package teams_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	consentLead        = "0190a000-0000-7000-8000-0000000000e1"
	consentBuilder     = "0190a000-0000-7000-8000-0000000000e2"
	consentHome        = "0190a000-0000-7000-8000-0000000000e3"
	consentHomeBuilder = "0190a000-0000-7000-8000-0000000000e4"
)

// mapConsentStores runs a test on SQLite and on PostgreSQL, with the real tables of the Projects,
// Agents, Teams and Architecture parts.
func mapConsentStores(t *testing.T, run func(t *testing.T, db *store.Store)) {
	parts := func() []store.Migrations {
		return []store.Migrations{machines.Migrations(), projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), architecture.Migrations()}
	}
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "consent.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), parts()...); err != nil {
			t.Fatalf("The schema could not migrate on SQLite: %v", err)
		}
		run(t, db)
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_map_consent"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal("The fixture store could not open.")
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), parts()...); err != nil {
			t.Fatalf("The schema could not migrate on PostgreSQL: %v", err)
		}
		run(t, db)
	})
}

// TestTakingTheConsentBackRefusesTheCallsOfARunningSession checks the consent for the map tools
// through the real path of a call, on SQLite and on PostgreSQL (issue 2447). The Teams part routes
// the call, the Agents part resolves the caller's repository, and the Architecture part answers.
//
// While the consent is on, a builder of a work project is offered the tools at its start, and its
// call passes the consent: with no saved map yet, the answer says so. The owner then takes the
// consent back. Nothing restarts the running builder, so its listed tools stay, but its next call
// is refused by the check at the call, and its next start would not offer the tools. A builder of
// the repository agent's own project is never offered the tools, and its call is refused by the
// Agents part even with the consent on.
func TestTakingTheConsentBackRefusesTheCallsOfARunningSession(t *testing.T) {
	t.Parallel()
	mapConsentStores(t, func(t *testing.T, db *store.Store) {
		part := teams.New(nil)
		arch, err := architecture.New(architecture.Options{Store: db})
		if err != nil {
			t.Fatal(err)
		}
		part.SetArchitecture(arch.CallTool)
		part.SetMapLookup(arch.MapLookup)
		decision := agents.NewService(db, nil, machines.NewRegistry(), nil, nil, nil, t.Context())
		decision.SetMapConsent(arch.MapForAgents)
		f := toolsFixture{db: db, part: part}

		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Example', 'main', true);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ('work', 'repo', 'folder', '`+testMachine+`', '`+consentLead+`', 'Project', 'Goal', 'work', 'topic', 'main'),
       ('home', 'repo', 'folder', '`+testMachine+`', '`+consentHome+`', 'Repository', 'Goal', 'repository', NULL, NULL)`)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    active_turn, last_turn, last_item_number, thread_revision, state_thread_revision, role, chat_id, architecture_chat,
    started_by_agent_id, task)
VALUES ($1, 'work', $5, 'Lead', 'claude', 3, 'idle', false, 'start-1', $6, NULL, 1, 1, 1, 1, 'lead', NULL, false, NULL, NULL),
       ($2, 'work', $5, 'Builder', 'claude', 3, 'idle', false, 'start-2', $6, NULL, 1, 1, 1, 1, 'builder', NULL, false, $1, 'Build it.'),
       ($3, 'home', $5, 'Repository agent', 'claude', 3, 'idle', true, 'start-3', $6, NULL, 1, 1, 1, 1, 'lead', NULL, false, NULL, NULL),
       ($4, 'home', $5, 'Builder', 'claude', 3, 'idle', false, 'start-4', $6, NULL, 1, 1, 1, 1, 'builder', NULL, false, $3, 'Build it.')`,
				consentLead, consentBuilder, consentHome, consentHomeBuilder, testMachine, testRun)
			return err
		}); err != nil {
			t.Fatalf("The projects and agents could not be seeded: %v", err)
		}

		share := func(on bool) {
			t.Helper()
			if _, err := arch.SetArchitectureMapForAgents(t.Context(), connect.NewRequest(&webv1.SetArchitectureMapForAgentsRequest{
				RepositoryId: "repo", On: on})); err != nil {
				t.Fatalf("The consent could not be set to %t: %v", on, err)
			}
		}
		offered := func(projectID string) bool {
			t.Helper()
			var ok bool
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				var err error
				ok, err = decision.MapToolsAtStart(ctx, tx, projectID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return ok
		}
		// find sends map_find as the agent and returns the text of the answer, or the refusal.
		find := func(agentID, callID string) (string, bool) {
			t.Helper()
			reply, err := f.call(t, &linkv1.CallToolRequest{AgentId: agentID, StartId: "start", RunId: testRun, CallId: callID,
				Tool: &linkv1.CallToolRequest_Architecture{Architecture: architectureLookup("orders")}})
			if err != nil {
				t.Fatalf("The call of %s failed: %v", agentID, err)
			}
			if refusal := reply.GetRefusal(); refusal != nil {
				return refusal.GetSentence(), true
			}
			return reply.GetArchitecture().GetText(), false
		}
		const noConsent = "The owner has not shared the map of this repository with agents."
		const noMap = "The repository has no saved map yet."

		share(true)
		if !offered("work") || offered("home") {
			t.Fatalf("With the consent on, a start in the work project is offered the tools %t, and in the repository project %t.", offered("work"), offered("home"))
		}
		if text, refused := find(consentBuilder, "on"); refused || !strings.HasPrefix(text, noMap) {
			t.Fatalf("With the consent on, the builder's call answered %q (refused %t), want the answer of a missing map.", text, refused)
		}
		if text, refused := find(consentHomeBuilder, "home-on"); !refused || text != architecture.MapNotYours {
			t.Fatalf("The call of the repository agent's builder answered %q (refused %t), want the refusal of the Agents part.", text, refused)
		}

		// The owner takes the consent back while the builder runs.
		share(false)
		if offered("work") {
			t.Error("After the consent was taken back, a next start is still offered the tools.")
		}
		if text, refused := find(consentBuilder, "off"); refused || !strings.HasPrefix(text, noConsent) {
			t.Fatalf("After the consent was taken back, the running builder's call answered %q (refused %t), want the refusal of the consent.", text, refused)
		}
		if text, _ := find(consentLead, "lead-off"); !strings.HasPrefix(text, noConsent) {
			t.Fatalf("After the consent was taken back, the lead's call answered %q.", text)
		}
	})
}
