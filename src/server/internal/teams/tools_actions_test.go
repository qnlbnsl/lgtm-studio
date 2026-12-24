package teams_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

func TestRunActionQueuesOnceInTheCallingAgentsWorktree(t *testing.T) {
	t.Parallel()
	const path = ".github/workflows/check.yml"
	const commit = "1234567890abcdef1234567890abcdef12345678"
	db := migrated.NewStore(t, "teams_run_action", teams.Migrations(), workflow.Migrations(), actions.Migrations())
	workflowtest.RoleTexts(t, db)
	f := toolsFixture{db: db, part: teams.NewWithWorkers(&fakeWorkers{})}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, deleted boolean NOT NULL DEFAULT false,
    check_action text, full_run_action text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL,
    worktree_path text, branch text, role text NOT NULL, state text NOT NULL);
INSERT INTO projects (id, repository_id) VALUES ('p1', 'r1');
INSERT INTO action_approvals VALUES ('r1', '.github/workflows/check.yml', repeat('a', 64));
INSERT INTO action_files (scope, path, name, trigger_lines, workflow_options)
VALUES ('project:p1', '.github/workflows/check.yml', 'Check', '{}', convert_to(json_build_object('WorkflowSHA256', repeat('a', 64))::text, 'UTF8'));`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO agents VALUES ($1, 'p1', $2, '/work/worker', 'work-branch', 'builder', 'working')`, testWorker, testMachine)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.part.SetActions(actions.New(actions.Options{Store: f.db}))
	call := &linkv1.CallToolRequest{
		AgentId: testWorker, StartId: testStart, RunId: testRun, CallId: "a-run-action",
		Tool: &linkv1.CallToolRequest_RunAction{RunAction: &linkv1.RunActionRequest{Path: path, Commit: commit}},
	}
	reply, err := f.call(t, call)
	runID := reply.GetRunAction().GetRunId()
	if err != nil || runID == "" {
		t.Fatalf("The run_action call returned %v, %v, want a run identifier.", reply, err)
	}
	if repeat, err := f.call(t, call); err != nil || repeat.GetRunAction().GetRunId() != runID {
		t.Fatalf("The repeated call returned %v, %v, want run %s.", repeat, err, runID)
	}
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM action_runs").Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			t.Errorf("The calls queued %d runs, want one.", count)
		}
		var savedPath, savedCommit, worktree, starter string
		if err := tx.QueryRow(ctx, `SELECT path, commit, checkout_path, starter_agent_id FROM action_runs WHERE id = $1`, runID).
			Scan(&savedPath, &savedCommit, &worktree, &starter); err != nil {
			return err
		}
		if savedPath != path || savedCommit != commit || worktree != "/work/worker" || starter != testWorker {
			t.Errorf("The run has path %q, commit %q, worktree %q and starter %q.", savedPath, savedCommit, worktree, starter)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	call.CallId = "bad-action-path"
	call.GetRunAction().Path = "outside.yml"
	if refused, err := f.call(t, call); err != nil || refused.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
		t.Fatalf("The invalid action path returned %v, %v, want a typed refusal.", refused, err)
	}
}
