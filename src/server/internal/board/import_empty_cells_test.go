package board

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// beginInterfaceImport agrees one deliverable for each goal. The path web is drawn and checked.
func beginInterfaceImport(t *testing.T, ctx context.Context, tx *store.Tx, f *fixture, selection string, goals ...string) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(sql, err)
		}
	}
	deliverables, err := json.Marshal(goals)
	if err != nil {
		t.Fatal(err)
	}
	exec(`
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN worktree_path text;
 ALTER TABLE agents ADD COLUMN start_id text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN resume_mark text;
 ALTER TABLE import_discovery ADD COLUMN screen_paths text NOT NULL DEFAULT '[]';
 CREATE TABLE agent_waiting_notices(lead_id text);
 CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE work_recoveries(request_id text);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE import_github_delivery(project_id text PRIMARY KEY,verified_commit text,base_commit text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 CREATE TABLE import_local_delivery(project_id text PRIMARY KEY);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text);
 ALTER TABLE projects ADD COLUMN folder_id text DEFAULT 'original';
 CREATE TABLE repository_imports(repository_id text PRIMARY KEY,state text,folder_id text,commit_id text DEFAULT '');
 INSERT INTO repository_imports(repository_id,state,folder_id) VALUES('r1','importing','original');
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 UPDATE agents SET role='team_lead',worktree_path='/team' WHERE id='builder-1';
 UPDATE agents SET role='reviewer' WHERE id='builder-2';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE projects SET import_request_id='import',import_extras='` + selection + `' WHERE id='p1';` + progressItems)
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_deliverables=$1 WHERE id='p1'", string(deliverables)); err != nil {
		t.Fatal(err)
	}
	digest := make([]byte, 32)
	registered, err := proto.Marshal(&link.RecordDesignRequest{File: "design.fig", Commit: "commit"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',1,$1,$2,'design.fig')", registered, digest); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest,valid_digest)
 VALUES('r1','web','home','web/router.ts','design.fig','1:2','snapshot',$1,true,true,true,true,$1,$1)`, digest); err != nil {
		t.Fatal(err)
	}
	b := f.board
	b.SetImportDelivery(func(context.Context, *store.Tx, string, bool) (string, string, error) {
		return strings.Repeat("a", 40), "", nil
	}, func(context.Context, *store.Tx, string, string) error { return nil })
	if _, err := b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
		t.Fatal(err)
	}
}

// An import has a drawn cell and a cell that nothing was declared for.
func TestImportWithAnEmptyInterfaceCell(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testImportWithAnEmptyInterfaceCell(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testImportWithAnEmptyInterfaceCell(t, newFixture(t)) })
}

func testImportWithAnEmptyInterfaceCell(t *testing.T, f *fixture) {
	const selection = `{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},{"component":"lib","part":"IMPORT_PART_INTERFACE","timing":1}]}`
	extras, err := importscope.DecodeExtras(selection)
	if err != nil {
		t.Fatal(err)
	}
	const goal = "- [design-edit:design.fig] Draw the interface."
	f.write("import a cell with nothing to draw", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(sql, err)
			}
		}
		beginInterfaceImport(t, ctx, tx, f, selection, goal)
		b := f.board
		var sprint string
		if err := tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
			return err
		}
		if err := b.StartTeam(ctx, tx, lead, builder1, sprint, ""); err != nil {
			return err
		}
		phase := func() (at string) {
			t.Helper()
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", sprint).Scan(&at); err != nil {
				t.Fatal(err)
			}
			return at
		}
		review := func() {
			t.Helper()
			r, err := PrepareImportReview(ctx, tx, lead, builder1)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Bind(ctx, tx, builder2); err != nil {
				t.Fatal(err)
			}
			verdict := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Opened the drawing."}],"findings":[]}`, acceptance.Checks("sprint/"+sprint, goal, "")[0].Id)
			if handled, err := b.ApplyImportReview(ctx, tx, builder2, verdict); err != nil || !handled {
				t.Fatal(handled, err)
			}
		}
		advanceImport(t, b, ctx, tx, sprint, "decompose", "One drawing.")
		advanceImport(t, b, ctx, tx, sprint, "execute", "Solo: One existing page needs a drawing.")
		// The checkout of this test has no history to compare with the start of the import.
		submit := func() {
			t.Helper()
			exec("UPDATE projects SET import_start_commit=NULL WHERE id='p1'")
			advanceImport(t, b, ctx, tx, sprint, "collect", "Drew the page.")
			advanceImport(t, b, ctx, tx, sprint, "verify", "The drawing is committed.")
			exec("UPDATE projects SET import_start_commit='start' WHERE id='p1'")
		}
		submit()
		// The review of the last sprint that draws the interface names the cell. Without this finding the
		// review passes, the delivery refuses, and the next idle turn asks for the same review again.
		before := len(f.told)
		review()
		if at := phase(); at != "execute" && at != "collect" {
			if err := b.ContinueImport(ctx, tx, lead); err != nil {
				return err
			}
			first := phase()
			review()
			if err := b.ContinueImport(ctx, tx, lead); err != nil {
				return err
			}
			t.Fatalf("the review passed with an undeclared cell, was reopened to %q, passed again and was reopened to %q", first, phase())
		}
		if told := strings.Join(f.told[before:], "\n"); !strings.Contains(told, "The selected interface in lib has no drawing inventory.") {
			t.Fatal("the team does not learn which cell is open", told)
		}
		progress := func() *web.GetImportProgressResponse {
			t.Helper()
			out := new(web.GetImportProgressResponse)
			if err := importProgressFor(ctx, tx, "p1", extras, out, true); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if left := remainingCells(extras, progress()); len(left) != 1 || left[0].Component != "lib" {
			t.Fatal("wrong remainder without a declaration", left)
		}
		if refusal, err := DeclareEmptyCell(ctx, tx, "p1", builder1, extras, "lib", "It only exports date helpers."); err != nil || refusal != "" {
			t.Fatal(refusal, err)
		}
		if left := remainingCells(extras, progress()); len(left) != 0 {
			t.Fatal("the declared cell stays open", left)
		}
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || gap != "" {
			t.Fatal(gap, err)
		}
		submit()
		r, err := PrepareImportReview(ctx, tx, lead, builder1)
		if err != nil || !strings.Contains(r.Brief, `"lib" at commit start: "It only exports date helpers."`) {
			t.Fatal("the reviewer does not learn about the empty cell", r.Brief, err)
		}
		review()
		if at := phase(); at != "done" {
			t.Fatal("the review did not accept the empty cell", at)
		}
		if err := b.ContinueImport(ctx, tx, lead); err != nil {
			return err
		}
		stage, _, err := readStage(ctx, tx, "p1")
		if err != nil || stage.PhaseID == "import" || phase() != "done" {
			t.Fatal("the import does not reach its delivery", stage.PhaseID, phase(), err)
		}
		return nil
	})
}

// Two teams draw one path each, and the second passes before the Import lead registered the drawing.
func TestTeamsFinishBeforeTheDrawingIsRegistered(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testTeamsFinishBeforeTheDrawingIsRegistered(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testTeamsFinishBeforeTheDrawingIsRegistered(t, newFixture(t)) })
}

func testTeamsFinishBeforeTheDrawingIsRegistered(t *testing.T, f *fixture) {
	const selection = `{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},{"component":"lib","part":"IMPORT_PART_INTERFACE","timing":1}]}`
	// Each team also has a design file of its own, which is registered. The shared drawing is not.
	goals := []string{"- [design-edit:web.fig] Draw the interface in web.", "- [design-edit:lib.fig] Draw the interface in lib."}
	f.write("finish both teams before the registration", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(sql, err)
			}
		}
		beginInterfaceImport(t, ctx, tx, f, selection, goals...)
		b := f.board
		revision := 0
		register := func(file string, digest []byte) {
			t.Helper()
			record, err := proto.Marshal(&link.RecordDesignRequest{File: file, Commit: "commit"})
			if err != nil {
				t.Fatal(err)
			}
			revision++
			exec("INSERT INTO design_file_revisions VALUES('r1',$1,$2,$3,$4)", revision, record, digest, file)
		}
		digest := make([]byte, 32)
		exec("DELETE FROM design_file_revisions")
		register("web.fig", digest)
		register("lib.fig", digest)
		exec("UPDATE ui_items SET route='',component_name='Home',checked=false,checked_digest=NULL,valid_digest=NULL,inventory_team='builder-1'")
		for i, cell := range []string{"web", "lib"} {
			scope, err := importscope.EncodeScope(&link.StatementScope{Cells: []*link.StatementCell{{Component: cell, Part: web.ImportPart_IMPORT_PART_INTERFACE}}})
			if err != nil {
				return err
			}
			exec("UPDATE end_result_statements SET scope=$1 WHERE project_id='p1' AND number=$2", scope, i+1)
		}
		sprints := map[int]string{}
		phases := func() string {
			t.Helper()
			var both []string
			for n := 1; n <= 2; n++ {
				var id, at string
				if err := tx.QueryRow(ctx, "SELECT id,phase_id FROM sprints WHERE project_id='p1' AND number=$1", n).Scan(&id, &at); err != nil {
					t.Fatal(err)
				}
				sprints[n], both = id, append(both, at)
			}
			return strings.Join(both, " ")
		}
		phases()
		submit := func(sprint string) {
			t.Helper()
			exec("UPDATE projects SET import_start_commit=NULL WHERE id='p1'")
			advanceImport(t, b, ctx, tx, sprint, "collect", "Drew the page.")
			advanceImport(t, b, ctx, tx, sprint, "verify", "The drawing is committed.")
			exec("UPDATE projects SET import_start_commit='start' WHERE id='p1'")
		}
		review := func(n int, team, reviewer string) {
			t.Helper()
			r, err := PrepareImportReview(ctx, tx, lead, team)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Bind(ctx, tx, reviewer); err != nil {
				t.Fatal(err)
			}
			verdict := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Opened the drawing."}],"findings":[]}`, acceptance.Checks("sprint/"+sprints[n], goals[n-1], "")[0].Id)
			if handled, err := b.ApplyImportReview(ctx, tx, reviewer, verdict); err != nil || !handled {
				t.Fatal(handled, err)
			}
		}
		if err := b.StartTeam(ctx, tx, lead, builder1, sprints[1], ""); err != nil {
			return err
		}
		for _, second := range []string{"builder-1 second-team team_lead", "builder-2 second-reviewer reviewer"} {
			who := strings.Fields(second)
			exec(`INSERT INTO agents(id,project_id,name,role,state,machine_id,harness,started_by_agent_id,worktree_path)
 SELECT $2,project_id,$2,$3,state,machine_id,harness,started_by_agent_id,'/second' FROM agents WHERE id=$1`, who[0], who[1], who[2])
		}
		if err := b.StartTeam(ctx, tx, lead, "second-team", sprints[2], ""); err != nil {
			return err
		}
		for n := 1; n <= 2; n++ {
			advanceImport(t, b, ctx, tx, sprints[n], "decompose", "One drawing.")
			advanceImport(t, b, ctx, tx, sprints[n], "execute", "Solo: One existing page needs a drawing.")
			submit(sprints[n])
		}
		review(1, builder1, builder2)
		if at := phases(); at != "done verify" {
			t.Fatal("wrong start", at, f.told)
		}
		// The second team declared nothing. The finding belongs to it, although both sprints draw.
		review(2, "second-team", "second-reviewer")
		if at := phases(); !strings.HasPrefix(at, "done ") || at == "done done" {
			t.Fatal("the second team passed with an undeclared path", at)
		}
		exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,inventory_team,design_path,node_id,snapshot,checked,placement_ok,interaction_ok,visual_ok)
 VALUES('r1','lib','badge','lib/badge.ts','second-team','','','',false,false,false,false)`)
		submit(sprints[2])
		review(2, "second-team", "second-reviewer")
		if at := phases(); at == "done done" {
			t.Fatal("the second team passed without a drawing of its own component", at)
		}
		// The component of another team lost its check, and only the Import lead can restore that.
		captured := func(master string) string {
			t.Helper()
			exec(`UPDATE ui_items SET design_path='design.fig',node_id='1:3',snapshot='snapshot',capture=$1 WHERE item_key='badge'`, []byte(`{"script":{"instances":[`+master+`]}}`))
			gap, err := lastInterfaceGap(ctx, tx, "p1", sprints[2], acceptance.Checks("sprint/"+sprints[2], goals[1], ""))
			if err != nil {
				t.Fatal(err)
			}
			return gap
		}
		if gap := captured(`{"key":"home"}`); gap != "" {
			t.Fatal("the second team cannot check the component of the first team", gap)
		}
		if gap := captured(""); !strings.Contains(gap, "until each of these captured states passes: ") || !strings.Contains(gap, "(lib)") {
			t.Fatal("the review misses a state that its team never checked", gap)
		}
		// A later edit of the shared drawing can take the check back. The team has passed it once.
		exec(`UPDATE ui_items SET design_path='design.fig',node_id='1:3',snapshot='snapshot',capture=$1,placement_ok=true,interaction_ok=true,visual_ok=true WHERE item_key='badge'`, digest)
		submit(sprints[2])
		before := len(f.told)
		review(2, "second-team", "second-reviewer")
		if at := phases(); at != "done done" {
			t.Fatal("the missing registration is a finding against a team", at, f.told[before:])
		}
		// Each idle turn of the Import lead checks the delivery. The lead learns about the gap once.
		before = len(f.told)
		tellsLead := func(want string) {
			t.Helper()
			for range 3 {
				if err := b.ContinueImport(ctx, tx, lead); err != nil {
					t.Fatal(err)
				}
				if at := phases(); at != "done done" {
					t.Fatal("work of the Import lead reopened a team", at, f.told[before:])
				}
				for _, text := range f.told[before:] {
					exec("INSERT INTO thread_items(agent_id,text) VALUES($1,$2)", lead, strings.TrimPrefix(text, lead+": "))
				}
				if told := f.told[before:]; len(told) != 1 || !strings.Contains(told[0], want) {
					t.Fatalf("the Import lead heard %q, want %q once", told, want)
				}
			}
			before = len(f.told)
		}
		b.UIListPending = func(context.Context, *store.Tx, []string) (bool, error) { return true, nil }
		if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before {
			t.Fatal("lead prompted while its drawing list was running", err)
		}
		b.UIListPending = nil
		tellsLead("needs a registered drawing")
		if strings.Contains(f.told[before-1], "check_ui_item") {
			t.Fatal("asked for checks before registration")
		}
		register("design.fig", digest)
		tellsLead("states without a valid passing check")
		exec(`UPDATE ui_items SET design_path='design.fig',node_id='1:2',snapshot='snapshot',capture=$1,checked=true,placement_ok=true,interaction_ok=true,visual_ok=true,checked_digest=$1,valid_digest=$1`, digest)
		// A failed master blocks delivery by itself. The page still has its pass.
		exec("UPDATE ui_items SET visual_ok=false WHERE item_key='home'")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "home ") || strings.Contains(gap, "badge ") {
			t.Fatal("the lead should check only the failed master", gap, err)
		}
		exec("UPDATE ui_items SET visual_ok=true WHERE item_key='home'")
		if err := b.ContinueImport(ctx, tx, lead); err != nil {
			return err
		}
		stage, _, err := readStage(ctx, tx, "p1")
		if err != nil || stage.PhaseID == "import" || phases() != "done done" {
			t.Fatal("the import does not reach its delivery", stage.PhaseID, phases(), err)
		}
		return nil
	})
}

func TestEmptyCellContradictsTheRecords(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testEmptyCellContradictsTheRecords(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testEmptyCellContradictsTheRecords(t, newFixture(t)) })
}

// Studio refuses a declaration for a path of which it knows a screen or a component, and names it.
func testEmptyCellContradictsTheRecords(t *testing.T, f *fixture) {
	guide, sprint := f.plan(lead, "Guide"), f.plan(lead, "Interface")
	const kind = web.ImportPart_IMPORT_PART_INTERFACE
	now := web.ImportExtraChoice_TIMING_NOW
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{
		{Component: "app", Part: kind, Timing: now}, {Component: "app/admin", Part: kind, Timing: now},
		{Component: "lib", Part: kind, Timing: now}, {Component: "later", Part: kind, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
	}}
	f.write("compare each declaration with the records", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(sql, err)
			}
		}
		scan := func(app string) string {
			return `{"head":"start","components":[` + app + `,{"name":"lib","screensPartial":true}]}`
		}
		const nested = `{"name":"app","screens":3,"hasInterfaceComponents":true,"subpaths":[{"name":"app/admin","screens":3,"hasInterfaceComponents":true}]}`
		exec(`ALTER TABLE import_discovery ADD COLUMN screen_paths text NOT NULL DEFAULT '[]';
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text);
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','pending');` + progressItems)
		exec("UPDATE projects SET import_start_commit='start',import_extras_inventory=$1 WHERE id='p1'", scan(nested))
		exec("INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES('team','p1',9,'Interface',$1)", []string{sprint.SprintId})
		declare := func(team, cell, want string) {
			t.Helper()
			refusal, err := DeclareEmptyCell(ctx, tx, "p1", team, extras, cell, "It holds helpers only.")
			if err != nil || want == "" && refusal != "" || !strings.Contains(refusal, want) {
				t.Fatalf("%s: %q, want %q: %v", cell, refusal, want, err)
			}
			var rows int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_empty_cells WHERE cell=$1", cell).Scan(&rows); err != nil || (rows == 1) != (want == "") {
				t.Fatal("wrong saved declaration", cell, rows, err)
			}
		}
		declare("team", "later", "marked Now")
		declare("team", "app/admin", "3 screens in the scan at the start of the import, interface components in the scan")
		// All of the counted screens belong to the nested path, which has a choice of its own.
		declare("team", "app", "")
		exec("DELETE FROM import_empty_cells")
		exec("UPDATE projects SET import_extras_inventory=$1 WHERE id='p1'", scan(strings.Replace(nested, `"screens":3`, `"screens":5`, 1)))
		declare("team", "app", "2 screens")

		// The scan did not read every file of this path, so the other records decide.
		exec(`UPDATE import_discovery SET state='mapped',screen_paths='["lib/view/Page.ts","app/Page.ts"]'`)
		declare("team", "lib", "the screen in lib/view/Page.ts")
		exec("UPDATE import_discovery SET screen_paths='[]'")
		record, err := proto.Marshal(&link.RecordMocksRequest{Components: []*link.MockComponentRecord{{Id: "badge", SourcePath: "lib/badge.ts"}}})
		if err != nil {
			return err
		}
		exec("INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", record)
		declare("team", "lib", "the recorded component badge")
		exec("DELETE FROM mockup_revisions")
		exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", sprint.SprintId, "Screens: login\nScreen path: login = lib")
		declare("team", "lib", "the agreed screen login")
		exec("DELETE FROM sprint_outputs")
		exec("INSERT INTO ui_items(repository_id,cell,item_key,source_path,route) VALUES('r1','lib','k','lib/router.ts','/login')")
		declare("team", "lib", "the declared route /login")
		exec("DELETE FROM ui_items")
		declare("other", "lib", "No assignment")

		// The review of the declaring sprint covers what no scan could decide.
		scope := func(id string) [32]byte {
			t.Helper()
			sum, err := importSnapshot(ctx, tx, "p1", id, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			return sum
		}
		before, other := scope(sprint.SprintId), scope(guide.SprintId)
		declare("team", "lib", "")
		if scope(sprint.SprintId) == before || scope(guide.SprintId) != other {
			t.Fatal("the declaration is not bound to the review of its sprint alone")
		}

		// A refresh reopens the sprint of a changed path, because the change can bring a first screen.
		exec("UPDATE sprints SET phase_id='done' WHERE project_id='p1'")
		changed := []*web.ImportExtraChoice{{Component: "lib", Part: kind, Timing: now}}
		reopened, err := releaseInterface(ctx, tx, "p1", changed)
		if err != nil || !slices.Equal(reopened, []string{sprint.SprintId}) {
			t.Fatal("the refresh kept the declaration", reopened, err)
		}
		if left, err := emptyCells(ctx, tx, "p1", ""); err != nil || len(left) != 0 {
			t.Fatal(left, err)
		}
		// The first scan says nothing about a later commit. The lead's declaration goes to one sprint.
		exec("UPDATE projects SET import_checked_commit='later' WHERE id='p1'")
		exec("UPDATE sprints SET phase_id='execute' WHERE id=$1", sprint.SprintId)
		declare("", "app/admin", "")
		if cells, err := emptyCells(ctx, tx, "p1", sprint.SprintId); err != nil || len(cells) != 1 || cells[0].Commit != "later" {
			t.Fatal("the unfinished sprint does not hold the declaration", cells, err)
		}
		// An import without any interface to draw needs no drawing.
		exec(`UPDATE projects SET import_extras='{"cells":[{"component":"app","part":"IMPORT_PART_INTERFACE","timing":1},{"component":"app/admin","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='p1'`)
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "drawing") {
			t.Fatal("the undeclared path is finished", gap, err)
		}
		declare("", "app", "")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || gap != "" {
			t.Fatal(gap, err)
		}
		// The new Architecture map finishes after the declaration and finds the first screen.
		selected := &web.ImportExtras{Cells: extras.Cells[:2]}
		remaining := func() []*web.ImportExtraChoice {
			t.Helper()
			var out web.GetImportProgressResponse
			if err := uiMeasures(ctx, tx, "p1", selected, &out, "", nil, true); err != nil {
				t.Fatal(err)
			}
			return remainingCells(selected, &out)
		}
		exec(`UPDATE import_discovery SET state='pending',screen_paths='["app/admin/First.ts"]'`)
		if left := remaining(); len(left) != 0 {
			t.Fatal("an unfinished map contradicts the declaration", left)
		}
		exec("UPDATE import_discovery SET state='mapped'")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "The interface in app/admin is declared with nothing to draw, but Studio knows the screen in app/admin/First.ts.") {
			t.Fatal("the delivery trusts an old declaration", gap, err)
		}
		if left := remaining(); len(left) != 1 || left[0].Component != "app/admin" {
			t.Fatal("the contradicted path counts as finished", left)
		}
		return nil
	})
}
