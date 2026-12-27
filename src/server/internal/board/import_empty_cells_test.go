package board

import (
	"context"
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
 UPDATE projects SET import_request_id='import',import_extras='` + selection + `' WHERE id='p1';` + progressItems + `
 ALTER TABLE ui_items ADD COLUMN inventory_team text DEFAULT '';
 ALTER TABLE ui_items ADD COLUMN source_commit text DEFAULT 'start'`)
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_deliverables=$1 WHERE id='p1'", fmt.Sprintf("[%q]", goal)); err != nil {
			return err
		}
		digest := make([]byte, 32)
		registered, err := proto.Marshal(&link.RecordDesignRequest{File: "design.fig", Commit: "commit"})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',1,$1,$2,'design.fig')", registered, digest); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest)
 VALUES('r1','web','home','web/router.ts','design.fig','1:2','snapshot',$1,true,true,true,true,$1)`, digest); err != nil {
			return err
		}
		b := f.board
		b.SetImportDelivery(func(context.Context, *store.Tx, string, bool) (string, string, error) {
			return strings.Repeat("a", 40), "", nil
		}, func(context.Context, *store.Tx, string, string) error { return nil })
		if _, err := b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err := b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
			return err
		}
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
			if err := importProgressFor(ctx, tx, "p1", extras, out); err != nil {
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
		exec("ALTER TABLE ui_items ADD COLUMN inventory_team text DEFAULT ''; ALTER TABLE ui_items ADD COLUMN source_commit text DEFAULT ''")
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
		return nil
	})
}
