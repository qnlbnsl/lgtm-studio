package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestImportWorkersAndCompleteness(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"missing", "preview-failed", "library", "shared", "automatic"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			testImportInventory(t, newFixture(t), scenario)
		})
	}
}

func TestSQLiteImportTasksFeedOneCandidate(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "automatic")
}

func TestSQLiteSharedScreenProgress(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "shared")
}

func testImportInventory(t *testing.T, f *fixture, scenario string) {
	b := f.board
	goal, inventory := "- [screens:2] Save both pages.", "Screens: home, settings"
	if scenario == "library" {
		goal, inventory = libraryGoal, "Screens: none\nComponents: home, settings"
	}
	if scenario == "shared" {
		goal = "Import apps/web and packages/buttons.\n- [screen:home] Home opens.\n- [components:linked] The controls work.\n" + libraryGoal
		inventory = "Screens: home\nScreen path: home = apps/web\nScreen path: home = packages/buttons\nComponents: button"
	}
	var id string
	var tasks []string
	f.write("split the import", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
 CREATE TABLE agent_waiting_notices(lead_id text);
 CREATE TABLE requests(id text,project_id text,open boolean);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Record workspace pages"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1';
 UPDATE agents SET started_by_agent_id='builder-1' WHERE id='builder-2';
 INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
 ('builder-3','p1','m1','Third builder','builder','builder-1','claude-code','sonnet','medium','idle'),
 ('reviewer-1','p1','m1','Task reviewer','reviewer','builder-1','codex','gpt','high','idle'),
 ('reviewer-2','p1','m1','Import reviewer','reviewer','lead-1','codex','gpt','high','idle');
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);`)
		if err != nil {
			return err
		}
		if scenario == "library" {
			if _, err := tx.Exec(ctx, `UPDATE projects SET import_deliverables='["Record sample-data mockups"]' WHERE id='p1'`); err != nil {
				return err
			}
		}
		if scenario == "shared" {
			if _, err := tx.Exec(ctx, `
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 UPDATE projects SET import_extras='{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"packages/buttons","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}' WHERE id='p1'`); err != nil {
				return err
			}
		}
		if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		draft, err := b.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{
			Statements: []*linkv1.StatementSpec{{Number: proto.Uint32(1), Text: goal}},
		})
		if err != nil {
			return err
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", draft.Revision); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1' AND goal=$1", goal).Scan(&id); err != nil {
			return err
		}
		if err = b.StartTeam(ctx, tx, lead, builder1, id, ""); err != nil {
			return err
		}
		move := func(to, text string) error {
			_, e := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: to, Output: text})
			return e
		}
		if err = move("decompose", "Screens: home, home"); err == nil {
			t.Fatal("duplicate inventory accepted")
		}
		if scenario == "shared" {
			brief, err := TeamBrief(ctx, tx, id, "")
			if err != nil || !strings.Contains(brief, "Screen path: home, settings = apps/web") {
				t.Fatal("missing selected path instructions", err)
			}
			if move("decompose", "Screens: home\nComponents: button") == nil {
				t.Fatal("accepted a screen without any selected path")
			}
		}
		advanceImport(t, b, ctx, tx, id, "decompose", inventory)
		if scenario == "shared" {
			checkSharedProgress(t, ctx, tx, id, 0, 0, false)
		}
		if err = move("verify", "Already done."); err == nil {
			t.Fatal("skipped task split")
		}
		names := []string{"home", "settings"}
		if scenario == "shared" {
			names[1] = "button"
		}
		for _, name := range names {
			spec := build(name, []string{name + ".html"})
			spec.DoneWhen = "The " + name + " page responds."
			result, err := b.AddTasks(ctx, tx, builder1, &linkv1.AddTasksRequest{SprintId: id, Tasks: []*linkv1.TaskSpec{spec}})
			if err != nil {
				return err
			}
			tasks = append(tasks, result.Tasks[0].TaskId)

		}
		advanceImport(t, b, ctx, tx, id, "execute", "Two workers, one per page.")
		return nil
	})
	for i, worker := range []string{"builder-2", "builder-3"} {
		if _, err := f.claim(worker, &tasks[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i, worker := range []string{"builder-2", "builder-3"} {
		f.finish(worker, &linkv1.FinishTaskRequest{TaskId: tasks[i], Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Opened the page and clicked its control."})
		if got := f.task(tasks[i]).GetReviewTaskIds(); len(got) != 0 {
			t.Fatal("created task reviews before the candidate was frozen", got)
		}
	}
	f.write("check the integrated inventory", func(ctx context.Context, tx *store.Tx) error {
		advanceImport(t, b, ctx, tx, id, "collect", "Integrated both pages.")
		if scenario == "preview-failed" {
			if err := failImportPreview(ctx, tx, id); err != nil {
				return err
			}
			_, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: "done", Output: "Ready"})
			if err == nil || !strings.Contains(err.Error(), "preview command ended") {
				t.Fatal("submitted with a failed preview", err)
			}
			return nil
		}
		advanceImport(t, b, ctx, tx, id, "done", "Checked both states.")
		second := "other"
		if scenario != "missing" {
			second = "settings"
		}
		record := &linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}, {Id: second, Path: "other.html"}}}
		if scenario == "library" {
			record.Screens = nil
			for _, key := range []string{"home", "settings"} {
				record.Components = append(record.Components, &linkv1.MockComponentRecord{Id: key, Name: key, SourcePath: "kit/src/" + key + ".tsx", DemoPath: "samples/" + key + ".html"})
			}
		} else if scenario == "shared" {
			record.Screens = []*linkv1.MockScreenRecord{{Id: "home", Path: "design/mockups/home.html"}}
			record.Components = []*linkv1.MockComponentRecord{
				{Id: "header", SourcePath: "apps/web/header/view.ts", DemoPath: "samples/header.html", ScreenIds: []string{"home"}},
				{Id: "button", SourcePath: "packages/buttons/src/button.ts", DemoPath: "samples/button.html", ScreenIds: []string{"home"}},
			}
		} else if scenario == "automatic" || scenario == "progress" {
			record.Screens[0].Path = "design/mockups/home.html"
			record.Components = []*linkv1.MockComponentRecord{
				{Id: "header", SourcePath: "apps/web/header/view.ts", ScreenIds: []string{"home"}},
				{Id: "buttons", SourcePath: "apps/web/buttons/view.ts", ScreenIds: []string{"home", "settings"}},
			}
		}
		pages, err := proto.Marshal(record)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES ('project:p1',1,$1)", pages); err != nil {
			return err
		}
		checks := acceptance.Checks("sprint/"+id, goal, "")
		gap, err := inventoryGap(ctx, tx, "p1", id, checks)
		if err != nil || (gap != "") != (scenario == "missing") {
			t.Fatal("inventory did not match the submitted states", gap, err)
		}
		if scenario == "shared" {
			checkSharedProgress(t, ctx, tx, id, 1, 0, true)
		}
		var approved bool
		var completed int
		if err := tx.QueryRow(ctx, `SELECT accepted_sha256 IS NOT NULL,(SELECT count(*) FROM tasks WHERE sprint_id=$1 AND state='done' AND completed_by_agent_id IS NOT NULL AND summary<>'') FROM sprints WHERE id=$1 AND phase_id='done'`, id).Scan(&approved, &completed); err != nil || approved || completed != 2 {
			t.Fatal("team submission must keep both tasks and wait for the candidate verdict", err, approved, completed)
		}
		if got, err := importStageOutput(ctx, tx, id, "collect"); err != nil || got != "Checked both states." {
			t.Fatal("missing submission", got, err)
		}
		return nil
	})
}

func TestImportCapacityBeforeApproval(t *testing.T) {
	t.Parallel()
	items := map[int]statementRow{}
	for i := range importlimits.Screens + 1 {
		items[i] = statementRow{Text: fmt.Sprintf("- [screen:screen%d] Verify.", i)}
	}
	if checkImportCapacity(items, inventoryBudget{}) == nil {
		t.Fatal("accepted more distinct screens than a record holds")
	}
	items[importlimits.Screens] = items[0]
	if err := checkImportCapacity(items, inventoryBudget{}); err != nil {
		t.Fatal("counted shared screen twice", err)
	}
	items[0] = statementRow{Text: fmt.Sprintf("- [screens:%d] Combined.", importlimits.Screens+1)}
	if checkImportCapacity(items, inventoryBudget{}) == nil {
		t.Fatal("accepted impossible combined count")
	}
}

func TestInventoryWithoutScreens(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"Screens: none", "Screens: None.", "Screens: none (this assignment records no screens)."} {
		text := "Document the repository.\n" + line
		if got := inventoryScreens(text); len(got) != 0 {
			t.Fatalf("parsed %q as required identifiers %v", line, got)
		}
		if err := checkInventory("Write the repository guide.", text); err != nil {
			t.Fatal(err)
		}
		if checkInventory("- [screens:1] Save a page.", text) == nil {
			t.Fatal("an empty inventory satisfied an agreed screen count")
		}
	}
	for _, text := range []string{"Screens: none\nScreens: home, settings", "Screens: none, settings", "Screens: nonetheless, settings"} {
		ids := inventoryScreens(text)
		if len(ids) != 2 || ids[1] != "settings" {
			t.Fatalf("lost an identifier in %q: %v", text, ids)
		}
	}
}

const libraryGoal = "- [components:standalone] Each control has a source and a working demo."

func TestStandaloneComponentInventory(t *testing.T) {
	t.Parallel()
	if got := preserveRegistration(importStatement(importscope.Screens), libraryGoal); got != libraryGoal {
		t.Fatal("the default page minimum survived a library-only selection", got)
	}
	if got := preserveRegistration(libraryGoal, "The library is recorded."); !strings.Contains(got, "[components:standalone]") {
		t.Fatal("the component requirement disappeared", got)
	}
	for _, inventory := range []string{"Screens: none", "Components: none", "Components: button, button"} {
		if checkInventory(libraryGoal, inventory) == nil {
			t.Fatal("accepted incomplete inventory", inventory)
		}
	}
	const inventory = "Screens: none\nComponents: button, field"
	if err := checkInventory(libraryGoal, inventory); err != nil {
		t.Fatal(err)
	}
	if checkInventory(libraryGoal+"\n- [components:linked] Pages.", inventory) == nil {
		t.Fatal("standalone controls waived the linked page check")
	}
}

func TestSQLiteImportStandaloneComponents(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "library")
}

func checkSharedProgress(t *testing.T, ctx context.Context, tx *store.Tx, id string, recorded, verified uint32, stale bool) {
	t.Helper()
	var raw string
	if err := tx.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id='p1'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out webv1.GetImportProgressResponse
	if err := screenMeasures(ctx, tx, "p1", extras, &out); err != nil {
		t.Fatal(err)
	}
	// The inventory maps Home to both cells immediately. The demo has no
	// owner until the record supplies the component's source path.
	if len(out.Parts) != 2+int(recorded) || out.ScreensRecorded.GetCount() != recorded || out.ScreensVerified.GetTotal() != 1 ||
		!out.ScreensVerified.GetTotalKnown() || out.ScreensVerified.Count != verified || out.ComponentsVerified.GetTotal() != recorded || out.ComponentsVerified.Count != verified {
		t.Fatal("expected one shared screen and only mapped demos", &out)
	}
	owners := map[string]bool{}
	for _, part := range out.Parts {
		if part.SprintId != id || part.AcceptanceStale != stale {
			t.Fatal("wrong assignment or review", part)
		}
		if part.ComponentId == "button" && recorded == 1 && part.Component == "packages/buttons" {
			continue
		}
		if part.ScreenId != "home" || part.ScreensVerified.GetCount() != verified || part.ScreensRecorded.GetCount() != recorded {
			t.Fatal("wrong shared measure", part)
		}
		owners[part.Component] = true
	}
	if len(owners) != 2 || !owners["apps/web"] || !owners["packages/buttons"] {
		t.Fatal("missing Home owner", owners)
	}
}

func TestReviewSkipsTheRecordsOfOtherTeams(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testReviewSkipsTheRecordsOfOtherTeams(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testReviewSkipsTheRecordsOfOtherTeams(t, newFixture(t)) })
}

// Two teams share one mockup record. The team of settings has not finished its part yet, which is no
// finding against the team of home. Its own review still names the same gap.
func testReviewSkipsTheRecordsOfOtherTeams(t *testing.T, f *fixture) {
	const goal = "- [screens:1] The pages open.\n- [components:linked] The controls work."
	home, settings := f.plan(lead, "Home"), f.plan(lead, "Settings")
	f.write("review each part", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)"); err != nil {
			return err
		}
		for id, screen := range map[string]string{home.SprintId: "home", settings.SprintId: "settings"} {
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", id, goal); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", id, "Screens: "+screen); err != nil {
				return err
			}
		}
		record := &linkv1.RecordMocksRequest{
			Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}, {Id: "settings", Path: "settings.html"}},
			Components: []*linkv1.MockComponentRecord{{Id: "header", SourcePath: "header.ts", DemoPath: "header.html", ScreenIds: []string{"home"}},
				{Id: "form", SourcePath: "form.ts", DemoPath: "form.html", ScreenIds: []string{"settings"}}},
			Fields: []*linkv1.MockFieldRecord{{Entity: "User", Name: "email", Match: linkv1.FieldMatch_FIELD_MATCH_UNCHECKED, ScreenIds: []string{"settings"}}},
		}
		checks := acceptance.Checks("s", goal, "")
		save := func() {
			t.Helper()
			raw, err := proto.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "DELETE FROM mockup_revisions"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", raw); err != nil {
				t.Fatal(err)
			}
		}
		records := func(sprint, want string) {
			t.Helper()
			problem, err := validateImportRecords(ctx, tx, "p1", sprint, checks)
			if err != nil || (problem == "") != (want == "") || !strings.Contains(problem, want) {
				t.Fatalf("The records say %q, want %q: %v", problem, want, err)
			}
		}
		save()
		records(home.SprintId, "")
		records(settings.SprintId, "Check every recorded mockup field")
		record.Fields, record.Components = nil, record.Components[:1]
		save()
		records(home.SprintId, "")
		records(settings.SprintId, "Include the approved components")
		record.Components = append(record.Components, &linkv1.MockComponentRecord{Id: "form", SourcePath: "form.ts", DemoPath: "form.html", ScreenIds: []string{"settings"}})
		save()
		gap, repair, err := browserGap(ctx, tx, "p1", home.SprintId, 1, []byte("scope"), checks)
		if err != nil || repair || !strings.Contains(gap, "demo:header") || strings.Contains(gap, "demo:form") || strings.Contains(gap, "screen:settings") {
			t.Fatalf("The review of home needs %q: %v", gap, err)
		}

		// A third team has the components that both screens share, and the screens belong to the other two.
		shared, err := f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Shared", Goal: "- [components:linked] The controls work."})
		if err != nil {
			return err
		}
		for id, screen := range map[string]string{home.SprintId: "home", settings.SprintId: "settings"} {
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", id, "- [screen:"+screen+"] The page opens.\n- [components:linked] The controls work."); err != nil {
				return err
			}
		}
		checks = acceptance.Checks("s", "- [components:linked] The controls work.", "")
		inventory := func(text string) {
			t.Helper()
			if _, err := tx.Exec(ctx, "DELETE FROM sprint_outputs WHERE sprint_id=$1", shared.SprintId); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", shared.SprintId, text); err != nil {
				t.Fatal(err)
			}
		}
		demos := func(want bool) {
			t.Helper()
			gap, repair, err := browserGap(ctx, tx, "p1", shared.SprintId, 1, []byte("scope"), checks)
			if err != nil || repair || strings.Contains(gap, "demo:header") != want || !want && gap != "" || strings.Contains(gap, "demo:form") || strings.Contains(gap, "screen:") {
				t.Fatalf("The review of the shared components needs %q: %v", gap, err)
			}
		}
		inventory("Screens: home, settings")
		records(shared.SprintId, "")
		demos(false)
		inventory("Screens: home, settings\nComponents: header")
		records(shared.SprintId, "")
		demos(true)
		record.Components[0].DemoPath = ""
		save()
		records(shared.SprintId, "separate interactive demo")
		record.Components[0].DemoPath = "header.html"
		// The components come first. Their screens and links follow with the other teams.
		screens, links := record.Screens, record.Components[0].ScreenIds
		record.Screens, record.Components[0].ScreenIds, record.Components[1].ScreenIds = nil, nil, nil
		save()
		records(shared.SprintId, "")
		demos(true)
		if gap, err := inventoryGap(ctx, tx, "p1", shared.SprintId, checks); err != nil || gap != "" {
			t.Fatalf("The team of the components misses %q: %v", gap, err)
		}
		// With all screens recorded, a component without a link is a finding.
		record.Screens = screens
		save()
		records(shared.SprintId, "unlinked components")
		record.Components[0].ScreenIds = links
		record.Components[1].ScreenIds = []string{"settings"}
		save()
		records(shared.SprintId, "")
		record.Components = nil
		save()
		records(shared.SprintId, "Include the approved components")
		return nil
	})
}
