package board

import (
	"context"
	"errors"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportStatusSQLite(t *testing.T) {
	f := personalWorkflow(t)
	guide := f.plan(lead, "The guide")
	f.write("end and resume", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_session blob;
 ALTER TABLE projects ADD COLUMN kind text DEFAULT 'import';
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN start_id text DEFAULT 'start';
 ALTER TABLE agents ADD COLUMN session_id text DEFAULT 'old';
 CREATE TABLE repository_imports(repository_id text,state text);
 INSERT INTO repository_imports VALUES ('r1','importing');
 ALTER TABLE agents ADD COLUMN run_id text DEFAULT 'run';
 ALTER TABLE import_discovery ADD COLUMN job_id text DEFAULT '';
 UPDATE agents SET state='working';
 UPDATE projects SET import_extras='{"path":"PATH_SKIP"}' WHERE id='p1';
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','mapped');
 UPDATE project_stages SET phase_id='import',end_result_agreed=true WHERE project_id='p1'`); err != nil {
			return err
		}
		report := &link.FinishImportRequest{}
		call := &link.CallToolRequest{AgentId: lead, StartId: "start", RunId: "run", Tool: &link.CallToolRequest_FinishImport{FinishImport: report}}
		finish := func(want web.ImportStatus) error {
			id, status, err := FinishImport(ctx, tx, "m1", call)
			if err == nil && (status != want || id != "p1") {
				t.Fatalf("got %s for %s, want %s", status, id, want)
			}
			return err
		}
		if err := finish(0); err == nil {
			t.Fatal("empty report accepted")
		}
		report.SessionReport = "The guide needs review."
		call.AgentId = "builder-1"
		if err := finish(0); err == nil {
			t.Fatal("worker ended the import")
		}
		call.AgentId = lead
		if err := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); err != nil {
			return err
		}
		if err := finish(0); err == nil {
			t.Fatal("the lead finished twice")
		}
		if _, err := ResumeImport(ctx, tx, "p1", lead, true); !errors.Is(err, ErrImportArchived) {
			t.Fatal(err)
		}
		text, err := ResumeImport(ctx, tx, "p1", lead, false)
		if err != nil {
			return err
		}
		if text != report.SessionReport {
			t.Fatal(text)
		}
		if _, err = tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$2 WHERE id=$1", guide.SprintId, make([]byte, 32)); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE project_stages SET phase_id='handover' WHERE project_id='p1'"); err != nil {
			return err
		}
		report.SessionReport = "All results were verified."
		return finish(web.ImportStatus_IMPORT_STATUS_COMPLETE)
	})
}

func TestImportRemainingCells(t *testing.T) {
	const ui = web.ImportPart_IMPORT_PART_INTERFACE
	const tests = web.ImportPart_IMPORT_PART_TESTS
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Part: ui, Selected: true}, {Component: "web", Part: tests, Selected: true}, {Component: "other", Part: ui}}}
	screen := &web.ImportProgressPart{Component: "web", Capability: ui, ScreensVerified: measure(1, 1, true)}
	suite := &web.ImportProgressPart{Component: "web", Capability: tests, TestingStage: web.ImportProgressPart_TESTING_STAGE_BASELINE, RunState: web.TestRunState_TEST_RUN_STATE_FAILED, TestsRun: measure(2, 2, true)}
	progress := &web.GetImportProgressResponse{Parts: []*web.ImportProgressPart{screen, suite}}
	if left := remainingCells(extras, progress); len(left) != 0 {
		t.Fatal(left)
	}
	screen.AcceptanceStale = true
	if left := remainingCells(extras, progress); len(left) != 1 || left[0].Part != ui {
		t.Fatal(left)
	}
	screen.AcceptanceStale = false
	suite.TestsRun.TotalKnown = false
	if left := remainingCells(extras, progress); len(left) != 1 || left[0].Part != tests {
		t.Fatal(left)
	}
	progress.Parts = nil
	if len(remainingCells(extras, progress)) != 2 {
		t.Fatal("unrecorded choices counted")
	}
}
