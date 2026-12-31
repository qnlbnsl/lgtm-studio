package board

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportStatus(t *testing.T) {
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) { testImportStatus(t, fixture(t)) })
	}
}
func testImportStatus(t *testing.T, f *fixture) {
	guide := f.plan(lead, "The guide")
	f.write("end and resume", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_session bytea;
 UPDATE projects SET kind = 'import';
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE agents SET start_id='start';
 ALTER TABLE agents ADD COLUMN session_id text DEFAULT 'old';
 CREATE TABLE import_local_delivery(project_id text,base_commit text,delivered_commit text);
 CREATE TABLE verified_import_results(project_id text,commit_id text);
 CREATE TABLE import_github_delivery(project_id text,base_commit text,verified_commit text,previous_basic text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 ALTER TABLE import_options ADD COLUMN previous_source text;
 ALTER TABLE import_options ADD COLUMN verified_source text;
 CREATE TABLE repository_imports(repository_id text,state text);
 INSERT INTO repository_imports VALUES ('r1','importing');
 ALTER TABLE agents ADD COLUMN run_id text DEFAULT 'run';
 ALTER TABLE import_discovery ADD COLUMN job_id text DEFAULT '';
 UPDATE agents SET state='working';
 UPDATE projects SET import_extras='{}' WHERE id='p1';
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','mapped');
 UPDATE project_stages SET phase_id='import',end_result_agreed=true WHERE project_id='p1'`); err != nil {
			return err
		}
		// Only the interruption caused by an explicit stop needs another map, unless the owner goes on without it.
		for _, tc := range []struct {
			state, detail, want, job string
			waived                   bool
		}{
			{"interrupted", "The import stopped.", "pending", "", false},
			{"interrupted", "The import stopped.", "interrupted", "job", true},
			{"interrupted", "The analysis was cancelled.", "interrupted", "job", false},
			{"working", "", "working", "job", false},
			{"mapped", "", "mapped", "job", false},
			{"reused", "", "reused", "job", false},
		} {
			if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state=$1,detail=$2,job_id='job',waived=$3 WHERE project_id='p1' AND part='architecture'", tc.state, tc.detail, tc.waived); err != nil {
				return err
			}
			if err := AcceptImportStart(ctx, tx, lead); err != nil {
				return err
			}
			var state, job, detail string
			if err := tx.QueryRow(ctx, "SELECT state,job_id,detail FROM import_discovery WHERE project_id='p1' AND part='architecture'").Scan(&state, &job, &detail); err != nil {
				return err
			}
			if state != tc.want || job != tc.job || state == "pending" && detail != "" {
				t.Errorf("Resume of %s (%s) got %s %q %q", tc.state, tc.detail, state, job, detail)
			}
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
		if _, _, err := FinishImport(ctx, tx, "m1", call); err == nil || !strings.Contains(err.Error(), "owner") {
			t.Fatal("Lead ended without owner", err)
		}
		owner := func() *web.EndImportRequest {
			t.Helper()
			req := &web.EndImportRequest{ProjectId: "p1"}
			preview, err := f.board.endImport(ctx, tx, req)
			if err != nil || preview.GetConfirmation() == "" || !preview.Delivery {
				t.Fatal("Missing preview", preview, err)
			}
			if len(f.told) == 0 && len(preview.Assignments) != 1 {
				t.Fatal("Missing guide", preview)
			}
			req.Confirmation = preview.Confirmation
			if _, err = f.board.endImport(ctx, tx, req); err != nil {
				t.Fatal(err)
			}
			return req
		}
		call.AgentId = "builder-1"
		if err := finish(0); err == nil {
			t.Fatal("worker ended the import")
		}
		call.AgentId = lead
		stale := owner()
		if _, err := f.board.endImport(ctx, tx, stale); err == nil {
			t.Fatal("Owner confirmation was reusable")
		}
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
		if err := AcceptImportStart(ctx, tx, lead); err != nil {
			return err
		}
		if _, err := f.board.endImport(ctx, tx, stale); err == nil {
			t.Fatal("Former session ended a new one")
		}
		if _, _, err := FinishImport(ctx, tx, "m1", call); err == nil {
			t.Fatal("Owner decision survived a resume")
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped' WHERE id=$1", lead); err != nil {
			return err
		}
		owner()
		if text, err := ResumeImport(ctx, tx, "p1", lead, false); err != nil || !strings.Contains(text, "delivery") {
			t.Fatal("Missing factual fallback", text, err)
		}
		if err := AcceptImportStart(ctx, tx, lead); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='working' WHERE id=$1", lead); err != nil {
			return err
		}
		owner()
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='failed' WHERE id=$1", lead); err != nil {
			return err
		}
		if err := f.board.FinishPendingImport(ctx, tx, lead); err != nil {
			return err
		}
		if text, err := ResumeImport(ctx, tx, "p1", lead, false); err != nil || !strings.Contains(text, "delivery") {
			t.Fatal("Lost decision after failure", text, err)
		}
		if err := AcceptImportStart(ctx, tx, lead); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='working' WHERE id=$1", lead); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$2 WHERE id=$1", guide.SprintId, make([]byte, 32)); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE project_stages SET phase_id='handover' WHERE project_id='p1'"); err != nil {
			return err
		}
		// Neither a deferred interface nor skipped tests require import evidence.
		if _, err = tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[
 {"component":"web","part":"IMPORT_PART_INTERFACE","timing":2},
 {"component":"web","part":"IMPORT_PART_TESTS","timing":3}]}' WHERE id='p1'`); err != nil {
			return err
		}
		report.SessionReport = "All results were verified."
		if err := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); err != nil {
			return err
		}
		reopen := func() error {
			text, err := ResumeImport(ctx, tx, "p1", lead, false)
			if err == nil && text != report.SessionReport {
				t.Fatal(text)
			}
			if err != nil {
				return err
			}
			return AcceptImportStart(ctx, tx, lead)
		}
		if err := reopen(); err != nil {
			return err
		}
		if err := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_local_delivery VALUES('p1','old','delivered');
        INSERT INTO import_options(project_id,verified_source) VALUES('p1','source');
        UPDATE project_stages SET phase_id='delivery' WHERE project_id='p1'`); err != nil {
			return err
		}
		if err := saveSession(ctx, tx, "p1", web.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH, &link.ImportSession{Archived: true, Report: report.SessionReport, Remaining: &link.ImportRemainder{Revision: "new", Architecture: true, UnaffectedUiKeys: []string{"large-private-refresh-plan"}}}); err != nil {
			return err
		}
		if err := reopen(); err != nil {
			return err
		}
		var sessionBytes []byte
		if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE id='p1'").Scan(&sessionBytes); err != nil {
			return err
		}
		current := new(link.ImportSession)
		if err := proto.Unmarshal(sessionBytes, current); err != nil || current.GetRemaining().GetRevision() != "new" || len(current.GetRemaining().GetUnaffectedUiKeys()) != 0 {
			t.Fatal("the accepted start must consume the saved plan before reporting the scope", current, err)
		}
		var base, delivered, source, phase string
		if err := tx.QueryRow(ctx, `SELECT base_commit,delivered_commit,previous_source,phase_id FROM import_local_delivery JOIN import_options USING(project_id) JOIN project_stages USING(project_id)`).Scan(&base, &delivered, &source, &phase); err != nil {
			return err
		}
		if base != "new" || delivered != "" || source != "source" || phase != "import" {
			t.Fatal(base, delivered, source, phase)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='mapped'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='delivery'"); err != nil {
			return err
		}
		owner()
		if err := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); err != nil {
			return err
		}
		if err := reopen(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_local_delivery SET delivered_commit='current'"); err != nil {
			return err
		}
		if err := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); err != nil {
			return err
		}
		if err := reopen(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM import_local_delivery;
        INSERT INTO import_github_delivery VALUES('p1','new','current','');
        INSERT INTO project_merges(project_id,published_head,state,github_merge_commit) VALUES('p1','old','merged','prior')`); err != nil {
			return err
		}
		owner()
		if err := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); err != nil {
			return err
		}
		if err := reopen(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE project_merges SET published_head='current',github_merge_commit='merged'"); err != nil {
			return err
		}
		if end, err := inspectImportEnd(ctx, tx, "p1"); err != nil || end.status != web.ImportStatus_IMPORT_STATUS_COMPLETE {
			t.Fatal(end, err)
		}
		// A failed pull request leaves the accepted result on its verified branch.
		if _, err := tx.Exec(ctx, `UPDATE project_merges SET state='failed',github_merge_commit='';
        UPDATE project_stages SET phase_id='delivery';
        UPDATE import_options SET refresh_base='';
        INSERT INTO verified_import_results VALUES('p1','current')`); err != nil {
			return err
		}
		if _, _, err := FinishImport(ctx, tx, "m1", call); err == nil || !strings.Contains(err.Error(), "owner") {
			t.Fatal("the lead ended the import without delivery", err)
		}
		owner()
		if err := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); err != nil {
			return err
		}
		saved, err := archivedImport(ctx, tx, lead)
		if err != nil || saved == nil || saved.status != web.ImportStatus_IMPORT_STATUS_PARTIAL || !saved.session.GetRemaining().GetDelivery() {
			t.Fatal("delivery was not left open", saved, err)
		}
		if err := reopen(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project_outputs(project_id,number,phase_id,text,by_owner) VALUES('p1',1,'import','Verified setup commit current',false)`); err != nil {
			return err
		}
		published := false
		f.board.SetImportDelivery(func(context.Context, *store.Tx, string, bool) (string, string, error) { return "current", "", nil }, func(context.Context, *store.Tx, string, string) error { published = true; return nil })
		stage, found, err := readStage(ctx, tx, "p1")
		if err != nil || !found || stage.PhaseID != "delivery" {
			t.Fatal("lost the delivery stage", err)
		}
		if err := f.board.checkDelivery(ctx, tx, project{ID: "p1", RepositoryID: "r1"}, stage, "publishing", &output{byOwner: true}); err != nil || !published {
			t.Fatal("cannot retry publication", err)
		}
		return nil
	})
}

func TestImportRemainingCells(t *testing.T) {
	const ui = web.ImportPart_IMPORT_PART_INTERFACE
	const tests = web.ImportPart_IMPORT_PART_TESTS
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{
		{Component: "web", Part: ui, Timing: web.ImportExtraChoice_TIMING_NOW},
		{Component: "web", Part: tests, Timing: web.ImportExtraChoice_TIMING_NOW},
		{Component: "other", Part: ui, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
		{Component: "other", Part: tests, Timing: web.ImportExtraChoice_TIMING_SKIP},
	}}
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

func TestRefreshSharedSuiteSQLite(t *testing.T) {
	f := personalWorkflow(t)
	guide := f.plan(lead, "Guide")
	suite := f.plan(lead, "Record the suite")
	f.write("refresh one component of a shared suite", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 ALTER TABLE import_options ADD COLUMN verified_source text;
 ALTER TABLE import_options ADD COLUMN previous_source text;
 ALTER TABLE import_options ADD COLUMN promoted boolean DEFAULT true;
 CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body blob,answer blob);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE test_runs(id text,project_id text,repository_id text,definition text,"commit" text,with_changes boolean,scope integer,class text,selection_error text,test_files text,state text,finished_at text);
 CREATE TABLE import_local_delivery(project_id text,base_commit text,delivered_commit text);
 CREATE TABLE import_github_delivery(project_id text,base_commit text,verified_commit text,previous_basic text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 INSERT INTO import_github_delivery VALUES('p1','first','verified','');
 INSERT INTO import_options(project_id,testing,run_id,test_definition) VALUES('p1','baseline','old','{"suites":[{"key":"shared","kind":"go","go":{"packages":["./api/...","./web/..."]}}]}');
 UPDATE projects SET import_request_id='req',import_start_commit='first' WHERE id='p1';
 UPDATE project_stages SET phase_id='handover',end_result_agreed=true WHERE project_id='p1';
 UPDATE sprints SET phase_id='done',accepted_sha256=$1 WHERE project_id='p1'`, make([]byte, 32)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='[suite:shared] Record the suite' WHERE id=$1", suite.SprintId); err != nil {
			return err
		}
		const tests = web.ImportPart_IMPORT_PART_TESTS
		extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "api", Part: tests, Timing: web.ImportExtraChoice_TIMING_NOW}, {Component: "web", Part: tests, Timing: web.ImportExtraChoice_TIMING_NOW}}, Suites: []string{"shared"}}
		left := &link.ImportRemainder{Revision: "new", Cells: extras.Cells[1:]}
		if err := resumeRemaining(ctx, tx, "p1", left, extras); err != nil {
			return err
		}
		var base, verified, prior, run, baseline string
		if err := tx.QueryRow(ctx, "SELECT base_commit,verified_commit,previous_basic,run_id,baseline_commit FROM import_github_delivery JOIN import_options USING(project_id)").Scan(&base, &verified, &prior, &run, &baseline); err != nil {
			return err
		}
		if !left.Delivery || base != "new" || verified != "" || prior != "verified" || run != "" || baseline != "new" {
			t.Fatal(left, base, verified, prior, run, baseline)
		}
		for id, want := range map[string]string{guide.SprintId: "done", suite.SprintId: "collect"} {
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil {
				return err
			}
			if phase != want {
				t.Fatal(id, phase, want)
			}
		}
		return nil
	})
}

// The owner goes on without the map of one revision. A resume that repeats the map for that revision keeps
// the decision, and a map of another revision needs a new one.
func TestAWaivedMapBelongsToItsRevision(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := fixture(t)
			f.write("resume", func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `ALTER TABLE import_discovery ADD COLUMN job_id text DEFAULT '';
 UPDATE projects SET import_start_commit='start' WHERE id='p1';
 INSERT INTO import_discovery(project_id,part) VALUES('p1','architecture')`); err != nil {
					return err
				}
				for _, tc := range []struct {
					checked, waived string
					kept            bool
				}{{"", "start", true}, {"next", "start", false}, {"next", "next", true}} {
					if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit=$1 WHERE id='p1'", tc.checked); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='failed',waived=true,waived_commit=$1", tc.waived); err != nil {
						return err
					}
					if err := resumeRemaining(ctx, tx, "p1", &link.ImportRemainder{Architecture: true}, &web.ImportExtras{}); err != nil {
						return err
					}
					var state string
					var waived bool
					if err := tx.QueryRow(ctx, "SELECT state,waived FROM import_discovery").Scan(&state, &waived); err != nil || state != "pending" || waived != tc.kept {
						t.Errorf("At %q the decision about %q is kept: %t, and the map is %s (%v).", tc.checked, tc.waived, waived, state, err)
					}
				}
				return nil
			})
		})
	}
}
