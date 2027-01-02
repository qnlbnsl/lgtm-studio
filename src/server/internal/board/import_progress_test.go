package board

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// The owner's answers leave out the unchecked products, a skipped interface and discovery-only testing,
// and they do so from the durable request records.
func TestImportLeftOutReadsAnsweredChoices(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	options := func(labels ...string) []*linkv1.QuestionOption {
		var out []*linkv1.QuestionOption
		for _, l := range labels {
			out = append(out, &linkv1.QuestionOption{Label: l})
		}
		return out
	}
	body := func(labels ...string) []byte {
		raw, err := proto.Marshal(&linkv1.QuestionAsked{Questions: []*linkv1.Question{{Options: options(labels...)}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	answer := func(picked ...uint32) []byte {
		raw, err := proto.Marshal(&webv1.RequestAnswer{Answer: &webv1.RequestAnswer_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: picked}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	f.write("tables", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 UPDATE import_options SET testing='discover' WHERE project_id='p1'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id,testing) VALUES ('p1','discover')"); err != nil {
			return err
		}
		answered := int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)
		for _, r := range []struct {
			id, kind     string
			body, answer []byte
		}{
			{"q1", "products", body("Web", "Worker", "Docs"), answer(0, 2)},
			{"q2", "coverage", body("Complete", "Essential", "Custom", "Skip UI"), answer(3)},
		} {
			if _, err := tx.Exec(ctx, "INSERT INTO requests VALUES ($1,'p1',false,$2,$3,$4)", r.id, answered, r.body, r.answer); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO import_choices VALUES ('p1',$1,$2)", r.kind, r.id); err != nil {
				return err
			}
		}
		return nil
	})
	var left []*webv1.ImportLeftOut
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
		left, err = importLeftOut(ctx, tx, "p1", nil)
		return
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range left {
		got[l.Kind+":"+l.Label] = l.Answer
	}
	want := map[string]string{"product:Worker": "", "interface:interface": "Skip UI", "tests:tests": "Discover only"}
	if len(got) != len(want) {
		t.Fatal("wrong left out", got)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Fatal("wrong left out", k, got)
		}
	}
}

func TestProgressInventoryCompletion(t *testing.T) {
	t.Parallel()
	checks := acceptance.Checks("s", "- [screens:2] Both.", "")
	for _, tc := range []struct {
		text     string
		complete bool
	}{
		{"", false}, {"Other assets", false}, {"Screens: ", false}, {"Screens: home, settings", true},
	} {
		selected, complete := screenInventory(checks, tc.text)
		if !selected || complete != tc.complete {
			t.Fatal(tc.text, selected, complete)
		}
	}
	if selected, complete := screenInventory(nil, "Screens: none"); !selected || !complete || len(inventoryScreens("Screens: none")) != 0 {
		t.Fatal("explicit zero was lost")
	}
	if selected, _ := screenInventory(nil, "Other assets"); selected {
		t.Fatal("unrelated sprint counted")
	}
}

func TestProgressCountsSuiteItemsOnAuthorizedPlatforms(t *testing.T) {
	t.Parallel()
	suite := func(key string) testdefinition.Suite {
		return testdefinition.Suite{Key: key, OS: []string{"linux", "macos"}, Index: []testdefinition.Entry{{Items: []string{"Smoke"}}}}
	}
	d := testdefinition.Definition{Suites: []testdefinition.Suite{suite("a"), suite("b")}}
	files := map[string]map[string][]string{"a": {"apps/web/test.ts": {"Smoke"}}}
	results := []importResult{
		{"a", "linux", "Smoke", 5}, {"a", "macos", "Smoke", 3}, {"a", "other", "Smoke", 1}, {"c", "linux", "Smoke", 1},
	}
	var out webv1.GetImportProgressResponse
	testMeasures(&out, d, true, files, results)
	if out.TestsRun.Count != 0 || out.TestsRun.Total != 2 || !out.TestsRun.TotalKnown || out.TestsMapped.Count != 2 || out.Parts[0].Directory != "apps/web" || out.Parts[0].SprintId != "" {
		t.Fatal(&out)
	}
	results = append(results, importResult{"b", "linux", "Smoke", 2}, importResult{"b", "macos", "Smoke", 1})
	out.Reset()
	testMeasures(&out, d, true, files, results)
	if out.TestsRun.Count != 1 || out.Parts[0].TestsRun.Count != 0 || out.Parts[1].TestsRun.Count != 1 {
		t.Fatal(&out)
	}
	out.Reset()
	testMeasures(&out, d, false, files, results)
	if out.TestsMapped.Count != 2 || out.TestsRun != nil {
		t.Fatal(&out)
	}
	d.Suites[1].Index = nil
	out.Reset()
	testMeasures(&out, d, true, files, results)
	if out.TestsRun.Count != 1 || out.TestsRun.TotalKnown || out.Parts[1].TestsRun.TotalKnown {
		t.Fatal(&out)
	}
}

func TestProgressOnlyReadsSelectedBaseline(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("check authorized import results", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 UPDATE projects SET import_start_commit='start' WHERE id='p1';
 INSERT INTO import_options(project_id,testing,run_id,test_definition)
 VALUES ('p1','discover','selected','{"suites":[{"key":"unit","kind":"command","command":{"list":"echo list","run":"run {item}"}}]}');
 CREATE TABLE test_runs(id text,project_id text,repository_id text,definition text,commit text,with_changes boolean,scope integer,class text,selection_error text,test_files jsonb,state text DEFAULT 'running');
 INSERT INTO test_runs SELECT id,'p1','r1',test_definition,'start',false,2,'check','','{}' FROM import_options CROSS JOIN (VALUES ('selected'),('other')) AS runs(id);
 CREATE TABLE test_legs(run_id text,suite_key text,os text);
 INSERT INTO test_legs VALUES ('selected','unit','linux'),('other','unit','linux');
 CREATE TABLE test_results(run_id text,suite_key text,os text,item text,outcome integer);
 INSERT INTO test_results VALUES ('selected','unit','linux','Smoke',1),('other','unit','linux','Outside',1)`); err != nil {
			return err
		}
		for _, tc := range []struct {
			sql  string
			want uint32
		}{
			{"", 0}, {"UPDATE import_options SET testing='baseline'", 1},
			{"UPDATE test_runs SET commit='elsewhere'", 0},
			{"UPDATE test_runs SET commit='start',definition='other'", 0},
			{"UPDATE test_runs SET definition=(SELECT test_definition FROM import_options); UPDATE import_options SET baseline_deferred=true", 0},
		} {
			if tc.sql != "" {
				if _, err := tx.Exec(ctx, tc.sql); err != nil {
					return err
				}
			}
			var out webv1.GetImportProgressResponse
			if err := importTests(ctx, tx, "p1", nil, &out); err != nil {
				return err
			}
			if tc.want > 0 && (out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_BASELINE || out.Parts[0].RunState != webv1.TestRunState_TEST_RUN_STATE_RUNNING) {
				t.Fatal("lost baseline status", &out)
			}
			if out.TestsRun.GetCount() != tc.want || out.TestsRun.GetTotalKnown() || (tc.sql == "" && len(out.Parts) != 0) {
				t.Fatal(tc.sql, &out)
			}
		}
		return nil
	})
}

// The full definition and its resolved map can contain more suites than
// Finish authorized. Neither a shared path nor an unindexed peer expands it.
func TestProgressSavedSuiteScope(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("read authorized suites", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 UPDATE projects SET import_start_commit='start' WHERE id='p1';
 INSERT INTO import_options(project_id,testing,run_id,test_definition)
 VALUES ('p1','baseline','run','{"suites":[
 {"key":"unit","kind":"command","command":{"list":"echo list","run":"run {item}"},"index":[{"paths":["web/a"],"items":["Smoke"],"tests":["web/check"]}]},
 {"key":"excluded","kind":"command","command":{"list":"echo list","run":"run {item}"},"index":[{"paths":["web/b"],"items":["Other"],"tests":["web/check"]}]},
 {"key":"unindexed","kind":"command","command":{"list":"echo list","run":"run {item}"}}]}');
 CREATE TABLE test_runs(id text,project_id text,repository_id text,definition text,commit text,with_changes boolean,scope integer,class text,selection_error text,test_files jsonb,state text);
 INSERT INTO test_runs SELECT 'run','p1','r1',test_definition,'start',false,2,'check','','{"excluded":{"web/check":["Other"]}}','passed' FROM import_options;
 CREATE TABLE test_legs(run_id text,suite_key text,os text);
 INSERT INTO test_legs VALUES ('run','unit','linux');
 CREATE TABLE test_results(run_id text,suite_key text,os text,item text,outcome integer);
 INSERT INTO test_results VALUES ('run','unit','linux','Smoke',1),('run','excluded','linux','Other',1)`); err != nil {
			return err
		}
		extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_TESTS, Timing: webv1.ImportExtraChoice_TIMING_NOW}}, Suites: []string{"unit"}}
		read := func() *webv1.GetImportProgressResponse {
			out := &webv1.GetImportProgressResponse{}
			if err := importTests(ctx, tx, "p1", extras, out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		out := read()
		if len(out.Parts) != 1 || out.Parts[0].Component != "web" || out.Parts[0].RunState != webv1.TestRunState_TEST_RUN_STATE_PASSED || out.TestsMapped.Count != 1 || out.TestsRun.Count != 1 || out.TestsRun.Total != 1 || !out.TestsRun.TotalKnown {
			t.Fatal(out)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM test_legs"); err != nil {
			return err
		}
		if out = read(); out.TestsRun.Count != 0 {
			t.Fatal("result without leg", out)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='configure'"); err != nil {
			return err
		}
		if out = read(); out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_CONFIGURE || out.TestsRun != nil {
			t.Fatal(out)
		}
		extras.Suites = nil
		if out = read(); len(out.Parts) != 1 || out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTATION || out.TestsMapped != nil {
			t.Fatal("confirmed empty authorization", out)
		}
		return nil
	})
}

func TestProgressFiltersTheDefinitionBeforeCounting(t *testing.T) {
	t.Parallel()
	d, err := testdefinition.Parse(`{"suites":[
 {"key":"unit","kind":"command","command":{"list":"echo list","run":"run {item}"},"index":[{"paths":["web/a"],"items":["Smoke"],"tests":["web/check"]}]},
 {"key":"excluded","kind":"command","command":{"list":"echo list","run":"run {item}"},"index":[{"paths":["web/b"],"items":["Other"],"tests":["web/check"]}]},
 {"key":"unindexed","kind":"command","command":{"list":"echo list","run":"run {item}"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	extras := &webv1.ImportExtras{Suites: []string{"unit"}}
	d.Suites = authorizedSuites(d.Suites, extras)
	var out webv1.GetImportProgressResponse
	testMeasures(&out, d, true, nil, []importResult{{"unit", "linux", "Smoke", 1}, {"excluded", "linux", "Other", 1}})
	if len(out.Parts) != 1 || out.TestsRun.Count != 1 || out.TestsRun.Total != 1 || !out.TestsRun.TotalKnown {
		t.Fatal(&out)
	}
	extras.Suites = nil
	if len(authorizedSuites(d.Suites, extras)) != 0 {
		t.Fatal("empty decision authorized a suite")
	}
}

func TestProgressDocumentsUnrunnableCells(t *testing.T) {
	t.Parallel()
	f := personalWorkflow(t)
	f.plan(lead, "Repository guide")
	f.write("read documentation and baseline together", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 INSERT INTO import_options(project_id,testing,test_definition)
 VALUES ('p1','discover','{"suites":[
 {"key":"whole","kind":"command","paths":["web/**"],"command":{"whole":"make test"}},
 {"key":"global","kind":"go","go":{"packages":["./..."]}},
 {"key":"shared","kind":"go","go":{"packages":["./api/...","./web/..."]}},
 {"key":"api","kind":"go","paths":["web/**"],"go":{"packages":["./api/..."]}}]}');
 CREATE TABLE test_runs(id text,project_id text,repository_id text,definition text,"commit" text,with_changes boolean,scope integer,class text,selection_error text,test_files text,state text);`); err != nil {
			return err
		}
		const tests = webv1.ImportPart_IMPORT_PART_TESTS
		extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{
			{Component: "web", Part: tests, Timing: webv1.ImportExtraChoice_TIMING_NOW}, {Component: "api", Part: tests, Timing: webv1.ImportExtraChoice_TIMING_AS_YOU_GO},
		}}
		read := func() *webv1.GetImportProgressResponse {
			out := &webv1.GetImportProgressResponse{}
			if err := importTests(ctx, tx, "p1", extras, out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if out := read(); len(out.Parts) != 1 || out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTATION || out.TestsRun != nil || out.TestsMapped != nil {
			t.Fatal("the guide has not been verified yet", out)
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$1", make([]byte, 32)); err != nil {
			return err
		}
		if out := read(); len(out.Parts) != 1 || out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTED || out.Parts[0].Component != "web" || out.Parts[0].TestsRun != nil {
			t.Fatal("expected documentation only", out)
		}
		extras.Cells[1].Timing = webv1.ImportExtraChoice_TIMING_NOW
		extras.Suites = []string{"api"}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline'"); err != nil {
			return err
		}
		out := read()
		if len(out.Parts) != 2 || out.Parts[0].Component != "api" || out.Parts[0].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_BASELINE ||
			out.Parts[1].Component != "web" || out.Parts[1].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTED || out.Parts[1].TestsMapped != nil {
			t.Fatal("a change trigger must not claim the command-only cell", out)
		}
		extras.Suites = []string{"shared"}
		out = read()
		if len(out.Parts) != 1 || len(remainingCells(extras, out)) != 2 {
			t.Fatal(out)
		}
		out.Parts[0].TestsRun = measure(1, 1, true)
		out.Parts[0].RunState = webv1.TestRunState_TEST_RUN_STATE_PASSED
		if left := remainingCells(extras, out); len(left) != 0 {
			t.Fatal(left, out)
		}
		return nil
	})
}

const progressItems = `CREATE TABLE ui_items(repository_id text,cell text,capture_script bytea,item_key text DEFAULT '',source_path text,design_path text DEFAULT '',node_id text DEFAULT '',snapshot text DEFAULT '',capture bytea,checked boolean DEFAULT false,placement_ok boolean DEFAULT false,interaction_ok boolean DEFAULT false,visual_ok boolean DEFAULT false,inventory_project text DEFAULT 'p1',checked_digest bytea,route text DEFAULT '/',screen_ids text DEFAULT '',state text DEFAULT 'Ready',agreed_states text DEFAULT '',component_name text DEFAULT '',inventory_team text DEFAULT '',source_commit text DEFAULT 'start',valid_digest bytea,placement_problem text DEFAULT '',blocked_frames text DEFAULT '',link_checks bytea,prior_capture bytea,prior_checked boolean DEFAULT false,prior_source_commit text DEFAULT '',prior_digest bytea,verified_through text DEFAULT '');
 CREATE VIEW ui_item_proofs AS SELECT i.*,i.valid_digest AS current_digest,i.prior_digest AS baseline_digest FROM ui_items i;
 CREATE TABLE ui_evidence(repository_id text,evidence_hash text,verdict text,reason text DEFAULT '');
 CREATE TABLE ui_regions(repository_id text,item_key text,evidence_hash text);`

func TestProgressSkipPreviews(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testProgressSkipPreviews(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testProgressSkipPreviews(t, newFixture(t)) })
}

func testProgressSkipPreviews(t *testing.T, f *fixture) {
	guide := f.plan(lead, "Repository guide")
	f.write("read the agreed scope after guide completion", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 UPDATE projects SET import_extras='{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"apps/admin","part":"IMPORT_PART_INTERFACE","timing":"TIMING_SKIP"}]}' WHERE id='p1';
 INSERT INTO import_options(project_id,setup_policy) VALUES ('p1','skip')`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$2 WHERE id=$1", guide.SprintId, make([]byte, 32)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ($1,1,'inventory','Screens: none',false)", guide.SprintId); err != nil {
			return err
		}
		var out webv1.GetImportProgressResponse
		if err := importProgress(ctx, tx, "p1", &out); err != nil {
			return err
		}
		if len(out.LeftOut) != 1 || out.LeftOut[0].Kind != "interface" || out.LeftOut[0].Label != "apps/web" || out.LeftOut[0].Answer != "Skip previews" || len(out.Parts) != 0 || out.ScreensRecorded != nil {
			t.Fatal("lost deferred preview", &out)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='manual'; CREATE TABLE design_file_revisions(repository_id text, revision integer, record bytea, content_digest bytea,design_path text);"+progressItems); err != nil {
			return err
		}
		out.Reset()
		if err := importProgress(ctx, tx, "p1", &out); err != nil {
			return err
		}
		if len(out.LeftOut) != 0 || out.ScreensRecorded == nil {
			t.Fatal("manual preparation deferred a selected preview", &out)
		}
		if len(out.Parts) != 0 || !slices.Equal(out.EmptyScreenSprintIds, []string{guide.SprintId}) ||
			!out.ScreensVerified.GetTotalKnown() || out.ScreensVerified.Total != 0 {
			t.Fatal("the finished guide should keep its own board status", &out)
		}
		return nil
	})
}

func TestProgressRetainedScreens(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testProgressRetainedScreens(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testProgressRetainedScreens(t, newFixture(t)) })
}

func testProgressRetainedScreens(t *testing.T, f *fixture) {
	review := f.plan(lead, "Register retained screens").SprintId
	peer := f.plan(lead, "Web").SprintId
	f.write("read the combined inventory", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [screens:1] Register the page.' WHERE id=$1", review); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [screen:home] Verify Home.' WHERE id=$1", peer); err != nil {
			return err
		}
		const inventory = "Screens: home\nScreen path: home = apps/web"
		save := func(id string) {
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ($1,1,'inventory',$2,false)", id, inventory); err != nil {
				t.Fatal(err)
			}
		}
		read := func() ([]assignedInterface, *webv1.GetImportProgressResponse) {
			out := &webv1.GetImportProgressResponse{ScreensVerified: measure(1, 1, true), ScreensRecorded: measure(1, 1, true)}
			parts, err := drawingAssignments(ctx, tx, "p1", out)
			if err != nil {
				t.Fatal(err)
			}
			return parts, out
		}
		save(peer)
		if parts, out := read(); len(out.Parts) != 1 || !out.Parts[0].InventoryPending || out.ScreensVerified.TotalKnown || len(parts) != 1 {
			t.Fatal("the pending inventory needs its placeholder", out)
		}
		save(review)
		if parts, out := read(); !slices.Equal(out.EmptyScreenSprintIds, []string{review}) || len(parts) != 1 || parts[0].sprint != peer || !parts[0].screens["home"] || out.ScreensVerified.Total != 1 {
			t.Fatal("only the peer owns Home", out)
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [screens:1] Click through the page.' WHERE id=$1", review); err != nil {
			return err
		}
		if parts, out := read(); len(parts) != 2 || !parts[0].screens["home"] || out.ScreensVerified.Total != 1 {
			t.Fatal("shared assignments double-counted Home", out)
		}
		return nil
	})
}

func TestProgressPendingDrawingAssignments(t *testing.T) {
	t.Parallel()
	f := personalWorkflow(t)
	screen := f.plan(lead, "Sign-in").SprintId
	demo := f.plan(lead, "Button").SprintId
	f.write("read assignments alongside a verified drawing", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [screens:1] Verify sign-in.' WHERE id=$1", screen); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [components:standalone] Verify button.' WHERE id=$1", demo); err != nil {
			return err
		}
		out := &webv1.GetImportProgressResponse{
			ScreensRecorded: measure(1, 1, true), ScreensVerified: measure(1, 1, true),
			ComponentsRecorded: measure(1, 1, true), ComponentsVerified: measure(1, 1, true),
		}
		if _, err := drawingAssignments(ctx, tx, "p1", out); err != nil {
			return err
		}
		if len(out.Parts) != 2 || !out.Parts[0].InventoryPending || out.Parts[0].SprintId != screen ||
			!out.Parts[1].InventoryPending || out.Parts[1].SprintId != demo {
			t.Fatal("missing assignment placeholders", out)
		}
		for _, m := range []*webv1.ImportMeasure{out.ScreensRecorded, out.ScreensVerified, out.ComponentsRecorded, out.ComponentsVerified} {
			if m.TotalKnown || m.Total != 0 || m.Count != 1 {
				t.Fatal("pending inventory should preserve only the count", m)
			}
		}
		return nil
	})
}

func TestScreenPathInventory(t *testing.T) {
	t.Parallel()
	f := personalWorkflow(t)
	f.write("check selected screen paths", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"apps/web/private","part":"IMPORT_PART_INTERFACE","timing":"TIMING_SKIP"},
 {"component":"apps/deferred","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"},
 {"component":"packages/button kit","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"tests","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"}]}' WHERE id='p1'`); err != nil {
			return err
		}
		const one = "Screens: home\nScreen path: home = apps/web"
		for _, text := range []string{"Screens: none", one, one + "\nScreen path: home = packages/button kit"} {
			if err := checkScreenPaths(ctx, tx, "p1", text); err != nil {
				t.Fatal(text, err)
			}
		}
		if err := checkScreenPaths(ctx, tx, "p1", "Screens: home"); err == nil || !strings.Contains(err.Error(), "home is unmapped") {
			t.Fatal("missing screen mapping diagnostic", err)
		}
		for _, text := range []string{
			one + "\nScreens: settings", one + "\nScreen path: home = apps/web",
			one + "\nScreen path: other = apps/web", one + "\nScreen path: home = apps/web/private",
			one + "\nScreen path: home = apps/deferred", one + "\nScreen path: home = tests", one + "\nScreen path: home = web", one + "\nScreen path: home",
		} {
			if checkScreenPaths(ctx, tx, "p1", text) == nil {
				t.Errorf("accepted invalid screen paths %q", text)
			}
		}
		return nil
	})
}

func TestSQLiteSelectedUIProgress(t *testing.T) {
	f := personalWorkflow(t)
	f.write("selected interface counts", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, progressItems+`
 INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok) VALUES
 ('r1','','unmapped-screen','unknown/page.ts','design.fig','1:7','f','data',1,1,1,1),
 ('r1','','unmapped-component','unknown/part.ts','design.fig','1:8','g','data',1,1,1,1),
 ('r1','web','save','web/button.ts','design.fig','1:2','a','data',1,1,1,1),
 ('r1','web','home','','design.fig','1:3','b','data',1,1,0,1),
 ('r1','web','other','','','','',NULL,0,0,0,0),
 ('r1','web','nested','web/skip/item.ts','design.fig','1:5','d','data',1,1,1,1),
 ('r1','web/later','deferred','','design.fig','1:6','e','data',1,1,1,1),
 ('r1','web/skip','skipped','','design.fig','1:4','c','data',1,1,1,1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET route='' WHERE item_key IN ('save','unmapped-component')"); err != nil {
			return err
		}
		const kind = webv1.ImportPart_IMPORT_PART_INTERFACE
		extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{
			{Component: "web", Part: kind, Timing: webv1.ImportExtraChoice_TIMING_NOW},
			{Component: "web/skip", Part: kind, Timing: webv1.ImportExtraChoice_TIMING_SKIP},
			{Component: "web/later", Part: kind, Timing: webv1.ImportExtraChoice_TIMING_AS_YOU_GO},
		}}
		var out webv1.GetImportProgressResponse
		if err := uiMeasures(ctx, tx, "p1", extras, &out, "", nil, false); err != nil {
			t.Fatal(err)
		}
		if out.ScreensVerified.Count != 0 || out.ComponentsVerified.Count != 1 {
			t.Fatal("a valid check waits for the registered drawing", &out)
		}
		out.Reset()
		if err := uiMeasures(ctx, tx, "p1", extras, &out, "", nil, true); err != nil {
			t.Fatal(err)
		}
		if len(out.Parts) != 3 || out.ScreensRecorded.Total != 2 || out.ScreensRecorded.Count != 1 || out.ScreensVerified.Count != 0 || out.ComponentsVerified.Total != 1 || out.ComponentsVerified.Count != 0 {
			t.Fatal(&out)
		}
		return nil
	})
}

func TestSQLiteUICommittedDelivery(t *testing.T) {
	f := personalWorkflow(t)
	f.write("verify the exact committed drawing", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, progressItems+`
 CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text);
 UPDATE projects SET import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},{"component":"lib","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"later","part":"IMPORT_PART_INTERFACE","timing":2},{"component":"skip","part":"IMPORT_PART_INTERFACE","timing":3}]}' WHERE id='p1';`); err != nil {
			return err
		}
		digest := make([]byte, 32)
		registered, _ := proto.Marshal(&linkv1.RecordDesignRequest{File: "design.fig", Commit: "commit"})
		if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',1,$1,$2,'design.fig')", registered, digest); err != nil {
			return err
		}
		gap := func(label string, want bool) {
			t.Helper()
			reason, err := uiDeliveryGap(ctx, tx, "p1")
			if err != nil || (reason != "") != want {
				t.Fatalf("%s: %q %v", label, reason, err)
			}
		}
		gap("empty", true)
		for i, cell := range []string{"web", "lib"} {
			if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest,valid_digest,source_commit) VALUES('r1',$1,$1,'','design.fig',$1,'snap','bytes',1,1,1,1,$2,$2,'')`, cell, digest); err != nil {
				return err
			}
			gap("selected coverage", i == 0)
		}
		for _, change := range []string{"UPDATE ui_items SET design_path='other.fig'", "UPDATE ui_items SET design_path='design.fig',inventory_project='prior'", "UPDATE ui_items SET inventory_project='p1',valid_digest=NULL"} {
			if _, err := tx.Exec(ctx, change); err != nil {
				return err
			}
			gap(change, true)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET valid_digest=$1", digest); err != nil {
			return err
		}
		gap("verified", false)
		original, _ := proto.Marshal(&linkv1.RecordDesignRequest{File: "original.pen", Commit: "source"})
		if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',2,$1,NULL,'original.pen')", original); err != nil {
			return err
		}
		gap("the original was registered after the combined drawing", false)
		both := acceptance.Checks("s", "- [design-edit:design.fig] Check the drawing\n- [design:original.pen] Check the original", "")
		if problem, err := validateImportRecords(ctx, tx, "p1", "", both); err != nil || problem != "" || len(both) != 2 {
			t.Fatal(problem, err)
		}
		digest[0] = 1
		if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',3,$1,$2,'design.fig')", registered, digest); err != nil {
			return err
		}
		gap("same path replaced", true)
		file, _, latest, err := registeredUIDrawing(ctx, tx, "p1")
		if err != nil {
			return err
		}
		var out webv1.GetImportProgressResponse
		extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}}}
		if err := uiMeasures(ctx, tx, "p1", extras, &out, file, latest, true); err != nil {
			return err
		}
		if out.ScreensRecorded.Count != 1 || out.ScreensVerified.Count != 0 {
			t.Fatal("replacement kept progress credit", &out)
		}
		// The shown count follows the checks that are valid now, in the drawing as it is.
		for _, valid := range []uint32{0, 1} {
			if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=$1", valid); err != nil {
				return err
			}
			for _, final := range []bool{false, true} {
				out.Reset()
				if err := uiMeasures(ctx, tx, "p1", extras, &out, file, latest, final); err != nil {
					return err
				}
				if done := valid == 1 && !final; (out.ScreensVerified.Count == 1) != done || (len(remainingCells(extras, &out)) == 0) != done {
					t.Fatal("the shown count and the final count", valid, final, &out)
				}
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET valid_digest=$1", latest); err != nil {
			return err
		}
		out.Reset()
		if err := uiMeasures(ctx, tx, "p1", extras, &out, file, latest, true); err != nil {
			return err
		}
		if out.ScreensVerified.Count != 1 {
			t.Fatal("carried check missing", &out)
		}
		gap("carried to the registered drawing", false)
		return nil
	})
}

func TestSQLiteUIReviewInventory(t *testing.T) {
	f := personalWorkflow(t)
	f.write("independent interface inventory", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, progressItems+`
 UPDATE projects SET import_start_commit='start',import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"later","part":"IMPORT_PART_INTERFACE","timing":2},
 {"component":"skip","part":"IMPORT_PART_INTERFACE","timing":3}]}' WHERE id='p1';
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 INSERT INTO ui_items(repository_id,inventory_project,inventory_team,cell,source_path,component_name,route,state) VALUES('r1','p1','','web','web/router.ts','','/home','Ready'),('r1','p1','','web','web/Button.ts','Button','','Active'),('r1','p1','','later','later/page.ts','','/later','Deferred'),('r1','p1','','skip','skip/page.ts','','/skip','Skipped'),('r1','p1','','','other/unknown.ts','Unlinked','','Ready'),('r1','previous','','web','web/old.ts','Old','','Past')`); err != nil {
			return err
		}
		states, err := interfaceStates(ctx, tx, "p1")
		got := interfaceText(states)
		if err != nil || !strings.Contains(got, "Unmapped") || !strings.Contains(got, "Unlinked") || !strings.Contains(got, "Button") || !strings.Contains(got, "/home") || !strings.Contains(got, "Ready") || strings.Contains(got, "Past") || strings.Contains(got, "Deferred") || strings.Contains(got, "Skipped") {
			t.Fatal(got, err)
		}
		if strings.Contains(got, "no evidence") {
			t.Fatal("an import without a refresh changed its accepted scope", got)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET source_commit=CASE WHEN route='/home' THEN '' ELSE 'later' END"); err != nil {
			return err
		}
		states, err = interfaceStates(ctx, tx, "p1")
		moved := interfaceText(states)
		if err != nil || !strings.Contains(moved, `at commit later`) || !strings.Contains(moved, `no evidence`) {
			t.Fatal("the review is not bound to the source commit", moved, err)
		}
		return nil
	})
}

func TestProgressSharedGoSuite(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testProgressSharedGoSuite(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testProgressSharedGoSuite(t, newFixture(t)) })
}

func testProgressSharedGoSuite(t *testing.T, f *fixture) {
	f.write("read the two-package baseline", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 UPDATE projects SET import_start_commit='start' WHERE id='p1';
 INSERT INTO import_options(project_id,testing,run_id,test_definition)
 VALUES ('p1','baseline','run','{"suites":[{"key":"unit","kind":"go","paths":["docs/**"],"go":{"packages":["./apps/web","./apps/server","./apps/web/cmd"]}}]}');
 CREATE TABLE test_runs(id text,project_id text,repository_id text,definition text,"commit" text,with_changes boolean,scope integer,class text,selection_error text,test_files jsonb,state text);
 INSERT INTO test_runs SELECT 'run','p1','r1',test_definition,'start',false,2,'check','','{}','passed' FROM import_options;
 CREATE TABLE test_legs(run_id text,suite_key text,os text);
 INSERT INTO test_legs VALUES ('run','unit','linux');
 CREATE TABLE test_results(run_id text,suite_key text,os text,item text,outcome integer);
 INSERT INTO test_results VALUES ('run','unit','linux','TestWeb',1),('run','unit','linux','TestServer',1)`); err != nil {
			return err
		}
		const tests = webv1.ImportPart_IMPORT_PART_TESTS
		extras := &webv1.ImportExtras{Suites: []string{"unit"}, Cells: []*webv1.ImportExtraChoice{
			{Component: "apps/web", Part: tests, Timing: webv1.ImportExtraChoice_TIMING_NOW}, {Component: "apps/server", Part: tests, Timing: webv1.ImportExtraChoice_TIMING_NOW},
			{Component: "docs", Part: tests, Timing: webv1.ImportExtraChoice_TIMING_NOW},
		}}
		read := func() *webv1.GetImportProgressResponse {
			out := &webv1.GetImportProgressResponse{}
			if err := importTests(ctx, tx, "p1", extras, out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		paths := []string{"apps/web", "apps/server"}
		out := read()
		if len(out.Parts) != 2 || out.Parts[1].Component != "docs" || out.Parts[1].TestingStage != webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTATION ||
			out.TestsRun.GetCount() != 2 || out.TestsRun.TotalKnown || !slices.Equal(out.Parts[0].SharedComponents, paths) ||
			out.Parts[0].TestsRun.GetCount() != 2 || out.Parts[0].TestsRun.TotalKnown || out.Parts[0].RunState != webv1.TestRunState_TEST_RUN_STATE_PASSED {
			t.Fatal("the suite shares one count across both selected packages", out)
		}
		if _, err := tx.Exec(ctx, `UPDATE test_runs SET test_files='{"unit":{"apps/web/test.go":["TestWeb"]}}'`); err != nil {
			return err
		}
		out = read()
		if len(out.Parts) != 3 || out.TestsRun.Count != 2 || out.TestsRun.TotalKnown || !slices.Equal(out.Parts[0].SharedComponents, paths) ||
			out.Parts[0].TestsRun.Count != 1 || out.Parts[1].Component != "apps/web" || out.Parts[1].TestsRun.Count != 1 {
			t.Fatal("only unmapped executions belong to the shared count", out)
		}
		if _, err := tx.Exec(ctx, `UPDATE test_runs SET test_files='{"unit":{"apps/web/test.go":["TestWeb"],"apps/server/test.go":["TestServer"]}}'`); err != nil {
			return err
		}
		out = read()
		if len(out.Parts) != 3 || !out.TestsRun.TotalKnown || out.TestsRun.Total != 2 || out.Parts[0].Component != "apps/server" ||
			out.Parts[1].Component != "apps/web" || len(out.Parts[0].SharedComponents)+len(out.Parts[1].SharedComponents) != 0 {
			t.Fatal("mapped executions keep their individual directories", out)
		}
		return nil
	})
}

func TestImportReviewProgress(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		f.plan(lead, "Guide")
		f.write("track an independent review through delivery", func(ctx context.Context, tx *store.Tx) error {
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := tx.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			read := func(state, delivery, reviewer string) *webv1.GetImportProgressResponse {
				t.Helper()
				out := new(webv1.GetImportProgressResponse)
				if err := importReviewProgress(ctx, tx, "p1", out); err != nil {
					t.Fatal(err)
				}
				if len(out.Reviews) != 1 || out.Reviews[0].AssignmentId != "a" || out.Reviews[0].Number != 1 || out.Reviews[0].Title != "Guide" || out.Reviews[0].State != state || out.Reviews[0].ReviewerId != reviewer || out.Delivery != delivery {
					t.Fatal(out)
				}
				return out
			}
			exec("UPDATE project_stages SET delivery_problem='Retry delivery.'")
			before := new(webv1.GetImportProgressResponse)
			if err := importReviewProgress(ctx, tx, "p1", before); err != nil {
				return err
			}
			if before.ReviewBlocked || before.Delivery != "blocked" || before.ReviewProblem != "Retry delivery." || len(before.Reviews) != 0 {
				t.Fatal("a delivery failure before any assignment must not be attributed to review", before)
			}
			exec("UPDATE project_stages SET delivery_problem=''")
			exec(`INSERT INTO import_candidate_reviews(project_id,manifest) VALUES('p1','current');
			INSERT INTO import_review_workers(project_id,manifest,assignment_id,area,worker_id) VALUES('p1','old','expired','Wrong','builder-1'),('p1','current','a','Guide','builder-2')`)
			read("running", "queued", builder2)
			exec("UPDATE agents SET start_id='attempt',owner_stopped_start='attempt' WHERE id='builder-2'")
			if got := read("blocked", "blocked", builder2); !got.ReviewRetryable || got.ReviewProblem != ImportReviewStoppedWait {
				t.Fatal("missing owner retry", got)
			}
			exec("UPDATE agents SET owner_stopped_start=NULL,cancel_requested_turn=1,last_turn=1 WHERE id='builder-2'")
			if got := read("blocked", "blocked", builder2); !got.ReviewRetryable {
				t.Fatal(got)
			}
			exec("UPDATE agents SET cancel_requested_turn=NULL WHERE id='builder-2'")
			exec("UPDATE import_review_workers SET stopped=true")
			if got := read("blocked", "blocked", builder2); !got.ReviewRetryable {
				t.Fatal(got)
			}
			exec("UPDATE import_review_workers SET retry_requested=true")
			if got := read("queued", "queued", builder2); got.ReviewRetryable {
				t.Fatal(got)
			}
			exec("UPDATE import_review_workers SET stopped=false,retry_requested=false")
			exec("UPDATE import_review_workers SET answer='Observed'")
			read("answered", "queued", builder2)
			exec("UPDATE import_candidate_reviews SET last_wait='No reviewer slot.'")
			if got := read("answered", "queued", builder2); got.ReviewBlocked || got.ReviewProblem != "No reviewer slot." {
				t.Fatal("lost the scheduling wait", got)
			}
			// An exhausted retry leaves the original assignments and the malformed
			// answer in place. The runner identifies the unanswered assignment.
			pending, err := proto.Marshal(&linkv1.ImportReviewProgress{Manifest: "current", Assignments: []*linkv1.ImportReviewAssignment{{Id: "a"}}, Summaries: []*linkv1.ImportReviewSummary{{AssignmentId: "a"}}})
			if err != nil {
				return err
			}
			exec("UPDATE import_candidate_reviews SET problem='Automatic retry exhausted.',pending=$1", pending)
			if got := read("blocked", "blocked", builder2); !got.ReviewRetryable || !got.ReviewBlocked || got.ReviewProblem != "Automatic retry exhausted." {
				t.Fatal("candidate hold did not replace the scheduling wait", got)
			}
			exec(`INSERT INTO import_finding_overrides(project_id,manifest,assignment_id,finding_id,finding,reason,recorded_at,applied)
 VALUES('p1','current','earlier','finding','A gap.','Accepted.',now(),true)`)
			exec("UPDATE import_candidate_reviews SET problem='',last_wait=''")
			exec("UPDATE import_review_workers SET answer=NULL")
			read("running", "queued", builder2)
			exec("UPDATE import_candidate_reviews SET problem='Automatic retry exhausted.'")
			exec("UPDATE import_review_workers SET answer='Observed'")
			exec("UPDATE project_stages SET delivery_problem='Retry delivery.'")
			if got := read("blocked", "blocked", builder2); !got.ReviewRetryable || !got.ReviewBlocked || got.ReviewProblem != "Automatic retry exhausted." {
				t.Fatal("a concurrent delivery failure hid the review hold", got)
			}
			exec("UPDATE import_candidate_reviews SET verdict='approved',pending=NULL")
			if got := read("done", "blocked", builder2); got.ReviewBlocked || got.ReviewProblem != "Retry delivery." {
				t.Fatal("a verdict clears only the review hold", got)
			}
			exec("UPDATE project_stages SET delivery_problem=''")
			exec("UPDATE sprints SET phase_id='done',accepted_sha256=$1", make([]byte, 32))
			exec("UPDATE project_stages SET phase_id='delivery'")
			read("done", "queued", builder2)
			exec("UPDATE project_stages SET delivery_problem='The base changed.'")
			read("done", "blocked", builder2)
			exec("UPDATE project_stages SET phase_id='publishing',delivery_problem=''")
			read("done", "running", builder2)
			exec("UPDATE project_stages SET phase_id='handover'")
			read("done", "running", builder2)
			exec("UPDATE projects SET import_status=$1", int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL))
			read("done", "blocked", builder2)
			exec("UPDATE projects SET import_status=$1", int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE))
			read("done", "done", builder2)
			return nil
		})
	})
}

func TestReviewProblemBelongsToItsAssignment(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		f.plan(lead, "Guide")
		f.write("show each assignment's outcome", func(ctx context.Context, tx *store.Tx) error {
			finding := "The back button is hidden."
			fix := "Show the back button."
			progress := &linkv1.ImportReviewProgress{Manifest: "current", Summaries: []*linkv1.ImportReviewSummary{
				{AssignmentId: "guide", Approved: true, Notes: []string{"baseline"}},
				{AssignmentId: "ui", Findings: []string{finding}, Fixes: []string{fix}},
				{AssignmentId: "another", Findings: []string{"Different assignment."}},
			}}
			data, err := proto.Marshal(progress)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO import_candidate_reviews(project_id,manifest,problem,pending) VALUES('p1','current','A gap.',$1)", data); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO import_review_workers(project_id,manifest,assignment_id,area,worker_id,answer)
 VALUES('p1','current','guide','Guide','builder-1','obs'),('p1','current','ui','Interface','builder-2','obs')`); err != nil {
				return err
			}
			out := new(webv1.GetImportProgressResponse)
			if err := importReviewProgress(ctx, tx, "p1", out); err != nil {
				return err
			}
			if len(out.Reviews) != 2 || out.ReviewProblem != "A gap." || !out.ReviewBlocked || out.Delivery != "blocked" {
				t.Fatal(out)
			}
			guide, ui := out.Reviews[0], out.Reviews[1]
			if out.ReviewRetryable || !slices.Equal(guide.Notes, []string{"baseline"}) || guide.State != "done" || len(guide.Findings)+len(guide.Fixes) != 0 || ui.State != "blocked" || !slices.Equal(ui.Findings, []string{finding}) || !slices.Equal(ui.Fixes, []string{fix}) {
				t.Fatal(out)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET last_wait='Recheck the affected output.'"); err != nil {
				return err
			}
			fresh := new(webv1.GetImportProgressResponse)
			if err := importReviewProgress(ctx, tx, "p1", fresh); err != nil {
				return err
			}
			if !strings.HasPrefix(fresh.ReviewProblem, "Recheck") || !strings.Contains(fresh.ReviewProblem, "A gap.") || fresh.ReviewRetryable {
				t.Fatal(fresh)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET manifest='next'; UPDATE import_review_workers SET manifest='next'"); err != nil {
				return err
			}
			out = new(webv1.GetImportProgressResponse)
			if err := importReviewProgress(ctx, tx, "p1", out); err != nil {
				return err
			}
			for _, row := range out.Reviews {
				if row.State != "answered" || len(row.Findings)+len(row.Fixes) != 0 {
					t.Fatal("stale assignment outcome", row)
				}
			}
			return nil
		})
	})
}

func TestImportRepairProgress(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		f.plan(lead, "Guide")
		f.write("show only the held candidate's repair assignments", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO import_candidate_reviews(project_id,manifest,problem) VALUES('p1','current','Resolve the finding.');
INSERT INTO import_review_workers(project_id,manifest,assignment_id,area,worker_id,answer) VALUES('p1','current','a','sources','reviewer','Findings');
INSERT INTO import_repair_workers(project_id,manifest,assignment_id,area,worker_id,branch,answer,problem) VALUES
 ('p1','current','d','tests','','',NULL,''),
 ('p1','current','c','sources','builder-2','fix/guide','Updated the guide.',''),
 ('p1','current','b','interface','builder-1','fix/buttons',NULL,''),
 ('p1','current','a','interface','','','','Launch failed.'),
 ('p1','old','e','integration','old','','Old report.',''),
 ('p2','current','f','integration','other','','Other report.','')`); err != nil {
				return err
			}
			read := func() *webv1.GetImportProgressResponse {
				t.Helper()
				got := new(webv1.GetImportProgressResponse)
				if err := importReviewProgress(ctx, tx, "p1", got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			got := read()
			want := []*webv1.ImportRepairProgress{
				{AssignmentId: "a", Area: "interface", State: "blocked", Summary: "Launch failed."},
				{AssignmentId: "b", Area: "interface", State: "running", WorkerId: "builder-1", Branch: "fix/buttons"},
				{AssignmentId: "c", Area: "sources", State: "reported", WorkerId: "builder-2", Branch: "fix/guide", Summary: "Updated the guide."},
				{AssignmentId: "d", Area: "tests", State: "queued"},
			}
			if !slices.EqualFunc(got.Repairs, want, func(a, b *webv1.ImportRepairProgress) bool { return proto.Equal(a, b) }) ||
				!got.ReviewBlocked || got.Delivery != "blocked" || len(got.Reviews) != 1 || got.Reviews[0].State != "answered" {
				t.Fatal(got)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_repair_workers SET stopped=true,answer='' WHERE worker_id='builder-1'"); err != nil {
				return err
			}
			if got := read(); !got.ReviewRetryable || got.Repairs[1].State != "blocked" || !strings.Contains(got.Repairs[1].Summary, "owner stopped") {
				t.Fatal(got)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET verdict='accepted'"); err != nil {
				return err
			}
			if got := read(); len(got.Repairs) != 0 {
				t.Fatal("repair rows outlived the hold", got)
			}
			return nil
		})
	})
}
