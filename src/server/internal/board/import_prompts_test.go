package board

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestImportChoicesInOpeningAndReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.board
	f.write("apply import decisions", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN holds_folder boolean DEFAULT false;
ALTER TABLE projects ADD COLUMN import_deliverables text;
CREATE TABLE requests (id text, project_id text, agent_id text, kind text, open boolean, outcome smallint);
CREATE TABLE import_choices(project_id text,kind text,request_id text);
ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
UPDATE projects SET goal='The repository guide describes the interface.', import_start_commit='original',import_request_id='import',import_deliverables='["Recreate the approved page"]',import_extras_inventory='{"head":"original","components":[{"name":"web"}]}' WHERE id='p1';
DELETE FROM project_stages WHERE project_id='p1';
UPDATE agents SET role='team_lead' WHERE id='builder-1';
INSERT INTO import_discovery(project_id, part, state, single_product) VALUES('p1','products','reported',true);
INSERT INTO import_discovery(project_id, part, state, detail) VALUES('p1','interface','reported','Previews · Recreate the interface even with reusable controls');
INSERT INTO import_options(project_id,parts) VALUES('p1','interface');`)
		if err != nil {
			return err
		}
		first, err := b.EnterFirstPhase(ctx, tx, "p1")
		if err != nil {
			return err
		}
		checkPolicy := func(text string) {
			t.Helper()
			if !strings.Contains(text, "Only Configure and run requires one baseline") || strings.Contains(text, "Never run tests") || strings.Contains(text, "Tests are off.") {
				t.Fatalf("conflicting baseline policy %s", text)
			}
		}
		checkPolicy(first.Text)
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err == nil || !strings.Contains(err.Error(), "Extras") {
			t.Fatal("premature approval", err)
		}
		if _, err = tx.Exec(ctx, `UPDATE projects SET import_extras='{}' WHERE id='p1'`); err != nil {
			return err
		}
		for _, tc := range []struct{ choice, run, want string }{
			{"discover", "", "Document commands without a run"},
			{"configure", "", "Save settings without a run"},
			{"baseline", "", "Start the one outstanding baseline"},
			{"baseline", "saved-run", "Reuse baseline run saved-run"},
		} {
			if _, err = tx.Exec(ctx, "UPDATE import_options SET testing=$1,run_id=$2 WHERE project_id='p1'", tc.choice, tc.run); err != nil {
				return err
			}
			current, err := b.OpeningSteps(ctx, tx, lead)
			if err != nil {
				return err
			}
			if !strings.Contains(current.Text, "Set discovery_part to interface.") || strings.Contains(current.Text, "Set discovery_part to tests.") {
				t.Fatal("The resumed lead lost its targeted discovery instructions")
			}
			if !strings.Contains(current.Text, tc.want) || strings.Contains(current.Text, "Start the one outstanding baseline") != (tc.choice == "baseline" && tc.run == "") {
				t.Fatalf("incorrect policy for %v: %s", tc, current.Text)
			}
		}
		for _, deferred := range []bool{false, true} {
			if _, err = tx.Exec(ctx, "UPDATE import_options SET run_id='',failed_baseline_commit='original',baseline_deferred=$1 WHERE project_id='p1'", deferred); err != nil {
				return err
			}
			current, err := b.OpeningSteps(ctx, tx, lead)
			if err != nil {
				return err
			}
			if strings.Contains(current.Text, "Start the one outstanding baseline") || strings.Contains(current.Text, "The baseline was deferred") != deferred || strings.Contains(current.Text, "Baseline preparation failed") == deferred {
				t.Fatalf("incorrect preparation recovery for deferred=%t: %s", deferred, current.Text)
			}
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err == nil {
			t.Fatal("seeded requirements alone started import")
		}
		// The saved Extras approve the guide, so the confirmed draft starts the import.
		if result, err := b.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{ImportScopeReady: true, Statements: []*linkv1.StatementSpec{
			{Number: new(uint32(1)), Text: "Recreate the approved page", Scope: &linkv1.StatementScope{Guide: true}}}}); err != nil || !result.ApprovedByExtras {
			t.Fatal("the saved Extras did not start the import", result, err)
		}
		current, err := b.OpeningSteps(ctx, tx, lead)
		if err != nil {
			return err
		}
		checkPolicy(current.Text)
		if !strings.Contains(current.Text, "single product recorded, no Products question") {
			t.Fatal("the resumed lead lost the Products decision")
		}
		var sprint string
		if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
			return err
		}
		checkPreview := func(text string) {
			t.Helper()
			if !strings.Contains(text, "Recreate the interface even with reusable controls") || !strings.Contains(text, "custom recreation") || strings.Contains(text, "stand-ins for available real components") || strings.Contains(text, "reuse real product components first") {
				t.Fatal(text)
			}
		}
		team, err := TeamBrief(ctx, tx, sprint, "")
		if err != nil {
			return err
		}
		checkPreview(team)
		if !strings.Contains(team, "read_design_record kind preview with clicks") || !strings.Contains(team, "Check the commit matches") {
			t.Fatal("missing browser fallback for teams without local Chromium")
		}
		if err = b.StartTeam(ctx, tx, lead, builder1, sprint, ""); err != nil {
			return err
		}
		advanceImport(t, b, ctx, tx, sprint, "decompose", "One interactive preview with local fixtures.")
		task := build("Recreate page", []string{"page.html"})
		task.DoneWhen = "The page opens with a working button."
		added, err := b.AddTasks(ctx, tx, builder1, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{task}})
		if err != nil {
			return err
		}
		brief, err := Brief(ctx, tx, added.Tasks[0].TaskId)
		if err != nil {
			return err
		}
		checkPreview(brief)
		if _, err = tx.Exec(ctx, "UPDATE sprints SET phase_id='verify' WHERE id=$1", sprint); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id, number,phase_id,text,by_owner) VALUES ($1,2,'collect','Integrated preview', false)`, sprint); err != nil {
			return err
		}
		review, err := PrepareImportReview(ctx, tx, lead, builder1)
		if err != nil {
			return err
		}
		checkPreview(review.Brief)
		for role, text := range map[string]string{"team lead": team, "reviewer": review.Brief} {
			for _, term := range []string{"preview_id", "preview_failure", "route", "read_design_record", "style_properties", "browser.computedStyles", "Never use browser_tab"} {
				if !strings.Contains(text, term) {
					t.Errorf("%s brief lacks %q", role, term)
				}
			}
		}
		return nil
	})
}

func TestDirectImportScopeGate(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "scope.db"))
	if err != nil {
		t.Fatal(err)
	}
	f := fixtureOn(t, db, workflow.Migrations(), roles.Migrations(), Migrations())
	f.write("check direct import approvals", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_deliverables text;
 CREATE TABLE requests(id text, project_id text, open boolean, outcome smallint, agent_id text, kind text);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 UPDATE projects SET import_start_commit='original',import_request_id='import',import_deliverables='["The guide describes the repository"]',import_extras_inventory='{"head":"original","components":[{"name":"web"},{"name":"tool"}]}' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 INSERT INTO import_discovery(project_id,part) VALUES('p1','products');`); err != nil {
			return err
		}
		if _, err := f.board.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		// Extras do not hold these tests, so each confirmed draft of this test waits for the owner.
		if _, err := f.board.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
			{Number: new(uint32(1)), Text: "The guide describes the repository.", Scope: &linkv1.StatementScope{Guide: true}},
			{Text: "The tests of the tool are matched to suites. The interface of web is in OpenPencil.", Scope: &linkv1.StatementScope{Cells: []*linkv1.StatementCell{
				{Component: "tool", Part: web.ImportPart_IMPORT_PART_TESTS}, {Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE}}}}}}); err != nil {
			return err
		}
		confirm := func() (*linkv1.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{ImportScopeReady: true})
		}
		blocked := func(rev uint32) {
			t.Helper()
			if err := f.board.AgreeEndResult(ctx, tx, "p1", rev); err == nil || !strings.Contains(err.Error(), "pending") {
				t.Fatalf("scope gate: %v", err)
			}
		}
		if _, err := confirm(); err == nil || !strings.Contains(err.Error(), "Extras") {
			t.Fatalf("confirmed before Finish in Extras: %v", err)
		}
		if err := f.board.AgreeEndResult(ctx, tx, "p1", 1); err == nil || !strings.Contains(err.Error(), "Extras") {
			t.Fatalf("approved before Finish in Extras: %v", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{}' WHERE id='p1'`); err != nil {
			return err
		}
		blocked(1)
		if _, err := confirm(); err == nil {
			t.Fatal("confirmed while a scout was pending")
		}
		if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='reported'"); err != nil {
			return err
		}
		blocked(1)
		result, err := confirm()
		if err != nil {
			return err
		}
		if len(result.OwnerDecides) != 2 || result.OwnerDecides[0] != "Statement 2 includes the tests of tool, which Extras do not hold." {
			t.Fatalf("the owner decides about %v", result.OwnerDecides)
		}
		next := "Review the repository guide."
		edited, err := f.board.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{NextSteps: &next})
		if err != nil {
			return err
		}
		blocked(edited.Revision)
		result, err = confirm()
		if err != nil {
			return err
		}
		// Finishing Extras can select a preview before any environment question.
		if _, err = tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}' WHERE id='p1';
        INSERT INTO import_options(project_id) VALUES('p1')`); err != nil {
			return err
		}
		if _, err = confirm(); err == nil || !strings.Contains(err.Error(), "environment") {
			t.Fatalf("confirmed without runtime decision: %v", err)
		}
		blocked(result.Revision)
		if _, err = tx.Exec(ctx, `INSERT INTO import_choices VALUES('p1','environment','first');
 INSERT INTO requests(id,project_id,open,outcome) VALUES('first','p1',true,0)`); err != nil {
			return err
		}
		blocked(result.Revision)
		if _, err = tx.Exec(ctx, `UPDATE requests SET open=false,outcome=$1`, int16(web.RequestOutcome_REQUEST_OUTCOME_TURN_ENDED)); err != nil {
			return err
		}
		blocked(result.Revision)
		if _, err = confirm(); err == nil {
			t.Fatal("confirmed after cancellation")
		}
		if _, err = tx.Exec(ctx, `UPDATE import_choices SET request_id='second'; UPDATE projects SET import_scope_ready=false`); err != nil {
			return err
		}
		if _, err = confirm(); err == nil {
			t.Fatal("confirmed with a missing replacement")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO requests(id,project_id,open,outcome) VALUES('second','p1',false,$1)`, int16(web.RequestOutcome_REQUEST_OUTCOME_ANSWERED)); err != nil {
			return err
		}
		blocked(result.Revision)
		if _, err = confirm(); err == nil {
			t.Fatal("an answer without a saved runtime policy authorized previews")
		}
		if _, err = tx.Exec(ctx, "UPDATE import_options SET setup_policy='manual'"); err != nil {
			return err
		}
		result, err = confirm()
		if err != nil {
			return err
		}
		preview, err := importPreviewInstructions(ctx, tx, "p1")
		if err != nil || !strings.Contains(preview, "Run with existing packages") {
			t.Fatal("team did not receive manual preparation policy", preview, err)
		}
		return f.board.AgreeEndResult(ctx, tx, "p1", result.Revision)
	})
}

func TestImportPhaseInputs(t *testing.T) {
	t.Parallel()
	w, ok := workflow.ShippedWorkflow(workflow.RepositoryImport)
	if !ok {
		t.Fatal("missing import workflow")
	}
	for phase, rules := range map[string][]string{
		"import":    {"shared example", "update_sprint", "depends_on", "queued", "one writer"},
		"decompose": {"inputs for writing", "running", "review", "distinct files", "from the submitted commit", "integration checks", "before Verify"},
		"execute":   {"reserve review capacity", "private preview", "team preview_id", "second page is visible", "each generated review task", "exact submitted commit", "shared reference", "approved base"},
	} {
		steps := workflow.Phase(w.Workflow, phase).GetSteps()
		for _, rule := range rules {
			if !strings.Contains(steps, rule) {
				t.Errorf("The %s instructions lack %q.", phase, rule)
			}
		}
	}
}

// A resumed lead can follow the brief to release a queued team as soon as its
// example is available, even while the earlier deliverable remains unfinished.
func TestImportOpeningReleasesWritingDependency(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.exec("ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false")
		f.confirmScope(&linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{guide("Document sample data and registration."), site(siteStatement)}})
		f.write("release the writing dependency", func(ctx context.Context, tx *store.Tx) error {
			var first, second string
			if err := tx.QueryRow(ctx, "SELECT a.id,b.id FROM sprints a JOIN sprints b ON a.project_id=b.project_id WHERE a.project_id='p1' AND a.number=1 AND b.number=2").Scan(&first, &second); err != nil {
				return err
			}
			setDependencies := func(ids ...string) error {
				_, err := f.board.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: second, DependsOn: &linkv1.SprintIds{Ids: ids}})
				return err
			}
			if err := setDependencies(first); err != nil {
				return err
			}
			if err := f.board.CheckTeamStart(ctx, tx, lead, second); err == nil {
				t.Fatal("team started with an unmet dependency")
			}
			opening, err := importOpening(ctx, tx, stageRow{ProjectID: "p1", PhaseID: "import"}, "")
			if err != nil {
				return err
			}
			for _, rule := range []string{"sprint_id=" + second + ") Waiting for dependencies.", "shared example", "update_sprint", "depends_on"} {
				if !strings.Contains(opening, rule) {
					t.Errorf("lead lost %q on resume", rule)
				}
			}
			if err := setDependencies(); err != nil {
				return err
			}
			return f.board.CheckTeamStart(ctx, tx, lead, second)
		})
	})
}
