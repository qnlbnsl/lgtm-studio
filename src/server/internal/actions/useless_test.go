package actions

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// An agent asked for an action, and no machine has it yet. It is cancelled with the reason when the agent's
// step was refused or its run was stopped. An action of an accepted step still runs.
func TestQueuedActionOfARefusedStep(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ change, reason string }{
		"refused":  {"UPDATE workflow_run_steps SET state = 'failed'", "was refused or began again"},
		"stopped":  {"UPDATE workflow_runs SET state = 'stopped'", "was stopped"},
		"accepted": {"UPDATE workflow_run_steps SET state = 'done'", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			for _, statement := range []string{
				"ALTER TABLE agents ADD COLUMN holds_folder boolean NOT NULL DEFAULT true", "ALTER TABLE agents ADD COLUMN state text NOT NULL DEFAULT 'working'",
				"ALTER TABLE agents ADD COLUMN started_by_agent_id text", "ALTER TABLE projects ADD COLUMN import_request_id text",
				"ALTER TABLE projects ADD COLUMN goal text", "ALTER TABLE projects ADD COLUMN name text",
				"ALTER TABLE repositories ADD COLUMN scratch boolean NOT NULL DEFAULT false",
				"CREATE TABLE test_definitions (repository_id text NOT NULL, definition text)", "CREATE TABLE test_repository_presets (repository_id text NOT NULL, definition text)",
				"CREATE TABLE test_runs (id text PRIMARY KEY, finished_at timestamptz)", "CREATE TABLE test_jobs (id text PRIMARY KEY, state text, stop_requested boolean, stop_sent boolean)",
			} {
				workflowtest.Exec(t, f.db, statement)
			}
			if err := f.db.Migrate(t.Context(), Migrations(), workflow.Migrations()); err != nil {
				t.Fatal(err)
			}
			workflowtest.RoleTexts(t, f.db)
			flows := workflow.NewService(f.db)
			f.part.workflows = flows
			profile := []byte(`{"id":"writer","name":"Writer","purpose":"Writes","label":"Builder","prompt":"Write.","tools":["return_result","run_action"],"permissions":["repository.read","repository.write","result.return","actions.run"]}`)
			sum := sha256.Sum256(profile)
			workflowtest.Exec(t, f.db, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'writer', 1, 'Writer', $1, $2, 'approved', now())`, profile, sum[:])
			workflowtest.Save(t, f.db, &lgtmv1.Workflow{Version: 1, Id: "one", Name: "One", Steps: []*lgtmv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do it."}},
				Agents: []*lgtmv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: lgtmv1.AgentFolder_AGENT_FOLDER_OWN, Work: lgtmv1.AgentWork_AGENT_WORK_BUILD, WorkArea: lgtmv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}}})
			f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if err := flows.OpenRun(ctx, tx, "p1", "one"); err != nil {
					return err
				}
				_, _, err := flows.AssignFirst(ctx, tx, "p1", worker)
				if err != nil {
					t.Errorf("The agent has no place: %v", err)
				}
				return err
			}))
			f.link.files = []*linkv1.ActionFile{dispatchFile()}
			req := &linkv1.RunActionRequest{Path: buildYml, Commit: headTwo}
			_, _ = f.startAgentRun(req)
			f.step(f.part.listAsked(t.Context()))
			reply, err := f.startAgentRun(req)
			f.step(err)
			workflowtest.Exec(t, f.db, c.change)
			f.step(f.part.dispatch(t.Context()))
			run := f.one(reply.GetRunAction().GetRunId())
			if cancelled := run.GetState() == lgtmv1.RunState_RUN_STATE_CANCELLED; cancelled != (c.reason != "") || !strings.Contains(run.GetReason(), c.reason) {
				t.Errorf("The action run is %v and says %q.", run.GetState(), run.GetReason())
			}
			var sent bool
			f.step(f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, "SELECT sent FROM action_runs WHERE id = $1", run.GetId()).Scan(&sent)
			}))
			if sent != (c.reason == "") {
				t.Errorf("The action was sent: %t.", sent)
			}
		})
	}
}
