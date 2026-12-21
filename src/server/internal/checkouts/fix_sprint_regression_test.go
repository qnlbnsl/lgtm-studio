package checkouts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestFixSprintMergesOnlyItsPassingHead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`
DROP TABLE tasks, teams;
ALTER TABLE projects ADD COLUMN auto_merge_fix boolean NOT NULL DEFAULT true,
    ADD COLUMN full_run_action text, ADD COLUMN import_request_id text;
ALTER TABLE agents ADD COLUMN harness text NOT NULL DEFAULT 'claude',
    ADD COLUMN model_id text, ADD COLUMN effort_id text;
UPDATE projects SET full_run_action = '.github/workflows/full.yml';
UPDATE agents SET state = 'working' WHERE role = 'lead'`)
	if err := f.db.Migrate(t.Context(), actions.Migrations(), board.Migrations(), workflow.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		sum, err := workflow.Keep(ctx, tx, workflow.Shipped())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank,
    depends_on, plan, workflow_sha256, fix, fix_reason)
VALUES ('s1', 'p1', 'r1', 1, 'Fix', 'Fix the index.', 2, 'handover', 3, 1, '{}', '', $1, true, 'The index is stale.')`, sum); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO teams (id, project_id, number, name, sprint_ids)
VALUES ($1, 'p1', 1, 'Index', ARRAY['s1'])`, teamLead)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	b := board.New(f.db, nil, nil)
	b.SetFixSprintMerge(f.git.Service.MergeFixSprint)
	head, oldHead := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const leadPath, teamPath = "/work/trees/lead", "/work/trees/team-1"
	const projectBranch, fixBranch = "lgtm/checkout-flow", "lgtm/checkout-flow-team-1"
	merges := 0
	f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
		msg := call.req.Call
		if msg.GetGitStatus() != nil {
			path := msg.GetCheckoutPath()
			switch path {
			case leadPath:
				return reply(&linkv1.CallReply{Result: &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{
					Branch: proto.String(projectBranch), Head: oldHead,
				}}})(call)
			case teamPath:
				return reply(&linkv1.CallReply{Result: &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{
					Branch: proto.String(fixBranch), Head: head,
				}}})(call)
			}
		}
		merge := msg.GetGitMergeRef()
		if merge == nil || merge.GetRef() != head || msg.GetCheckoutPath() != leadPath || call.machineID != machine {
			t.Fatalf("The machine received an unexpected call: %v.", msg)
		}
		merges++
		return reply(&linkv1.CallReply{Result: &linkv1.CallReply_GitMergeRef{GitMergeRef: &linkv1.GitMergeReply{
			Outcome: linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED,
		}}})(call)
	}
	move := func() (phase string, moveErr error) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			result, err := b.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: "s1", ToPhaseId: "done", UsersCannotSee: true})
			phase, moveErr = result.GetPhaseId(), err
			var rejected *board.Refusal
			if errors.As(err, &rejected) {
				return nil
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return phase, moveErr
	}
	f.exec(`INSERT INTO action_runs
    (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role, starter, state, ended_at)
VALUES ('0190a000-0000-7000-8000-0000000000bb', 'p1', 'r1', '.github/workflows/full.yml',
    'Full tests', $1, $2, $3, $4, 2, 'owner', 3, clock_timestamp())`, oldHead, fixBranch, machine, teamPath)
	phase, err := move()
	var rejected *board.Refusal
	if !errors.As(err, &rejected) || rejected.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || merges != 0 {
		t.Fatalf("The stale passing run let the move answer %q, %v and request %d merges.", phase, err, merges)
	}
	f.exec("UPDATE action_runs SET commit = $1", head)
	f.exec("UPDATE repositories SET main_branch = $1 WHERE id = 'r1'", projectBranch)
	phase, err = move()
	if !errors.As(err, &rejected) || rejected.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || merges != 0 {
		t.Fatalf("The repository's base branch let the move answer %q, %v and request %d merges.", phase, err, merges)
	}
	f.exec("UPDATE repositories SET main_branch = 'main' WHERE id = 'r1'")
	if phase, err := move(); err != nil || phase != "done" || merges != 1 {
		t.Errorf("The passing head let the move answer %q, %v and request %d merges.", phase, err, merges)
	}
}
