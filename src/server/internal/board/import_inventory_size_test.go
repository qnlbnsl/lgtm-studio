package board

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestSQLiteFullImportInventory(t *testing.T) {
	t.Parallel()
	for _, width := range []int{32, 64} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			t.Parallel()
			testFullImportInventory(t, personalWorkflow(t), width)
		})
	}
}

func TestFullImportInventory(t *testing.T) {
	t.Parallel()
	testFullImportInventory(t, newFixture(t), 64)
}

func testFullImportInventory(t *testing.T, f *fixture, width int) {
	const goal = "- [screens:66] Retain the complete screen inventory."
	const extras = `{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"packages/button kit","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}`
	var ids []string
	var record linkv1.RecordMocksRequest
	for i := range 66 {
		id := fmt.Sprintf("page-%0*d", width-5, i)
		ids = append(ids, id)
		record.Screens = append(record.Screens, &linkv1.MockScreenRecord{Id: id, Path: id + ".html"})
	}
	raw, err := proto.Marshal(&record)
	if err != nil {
		t.Fatal(err)
	}
	list := strings.Join(ids, ",")
	inventory := "Screens: " + list + "\nScreen path: * = apps/web\nScreen path: #1,#66 = packages/button kit\nRetain loaded and empty states from apps/web. Exclude test fixtures."
	if width == 32 && (len(inventory) > 4096 || len("Screens: "+list+"\nScreen path: "+list+" = apps/web") <= 4096) {
		t.Fatal("expected the compact mapping alone to fix the 32-byte case")
	}
	var id string
	f.write("approve and record a full import inventory", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 CREATE TABLE agent_waiting_notices(lead_id text);
 CREATE TABLE requests(id text,project_id text,open boolean);
 CREATE TABLE work_recoveries(request_id text);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN resume_mark text;
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Record workspace pages"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES ('project:p1',1,$1)", raw); err != nil {
			return err
		}
		b := f.board
		if _, err := b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		request := &linkv1.WriteEndResultRequest{
			Statements: []*linkv1.StatementSpec{{Number: proto.Uint32(1), Text: goal}},
		}
		// Each path fits the Extras limit, but their UTF-8 bytes together
		// exceed the available space even with one wildcard per path.
		var paths []string
		for i := range 7 {
			paths = append(paths, fmt.Sprintf(`{"component":"%d/%s","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}`, i, strings.Repeat("界界界界界界界界界界/", 28)+"app"))
		}
		oversize := `{"cells":[` + strings.Join(paths, ",") + `]}`
		setPaths := func(raw string) {
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$1 WHERE id='p1'", raw); err != nil {
				t.Fatal(err)
			}
		}
		setPaths(oversize)
		if _, err := b.WriteEndResult(ctx, tx, lead, request); err == nil || !strings.Contains(err.Error(), "8,192") {
			t.Fatal("accepted oversized draft", err)
		}
		if width == 32 {
			// Sixteen potential owners fit with the actual retained names.
			// Charging all 66 of them at maximum width would reject the draft.
			paths = nil
			for i := range 16 {
				paths = append(paths, fmt.Sprintf(`{"component":"apps/web%d","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}`, i))
			}
			setPaths(`{"cells":[` + strings.Join(paths, ",") + `]}`)
			budget, err := projectInventoryBudget(ctx, tx, "p1", map[int]statementRow{1: {Text: goal}})
			if err != nil || budget.screenBytes(nil, 66) > maxInventoryBytes || len(budget.retained) != 66 {
				t.Fatal("did not account for actual retained identifiers", err)
			}
		}
		setPaths(extras)
		draft, err := b.WriteEndResult(ctx, tx, lead, request)
		if err != nil {
			return err
		}
		setPaths(oversize)
		if _, err := f.board.prepareImportAssignments(ctx, tx, project{ID: "p1"}, stageRow{PhaseID: "define"}); err == nil || !strings.Contains(err.Error(), "8,192") {
			t.Fatal("approval ignored changed paths", err)
		}
		setPaths(extras)
		if err := b.AgreeEndResult(ctx, tx, "p1", draft.Revision); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1' AND goal=$1", goal).Scan(&id); err != nil {
			return err
		}
		if err := b.StartTeam(ctx, tx, lead, builder1, id, ""); err != nil {
			return err
		}
		brief, err := TeamBrief(ctx, tx, id, "")
		if err != nil || !strings.Contains(brief, "Screen path: *") || !strings.Contains(brief, "Screen path: #1") {
			t.Fatal("team lacks compact mapping instructions", err)
		}
		if width == 64 {
			inventory += strings.Repeat("x", 8192-len(inventory))
			if _, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: "decompose", Output: inventory + "x"}); err == nil {
				t.Fatal("accepted more than 8192 bytes")
			}
		}
		advanceImport(t, b, ctx, tx, id, "decompose", inventory)
		if _, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: "execute", Output: "Solo: cannot split the work " + strings.Repeat("x", 4096)}); err == nil {
			t.Fatal("extended the limit for a regular move")
		}
		return nil
	})
	f.write("read the recorded screen identities and owners", func(ctx context.Context, tx *store.Tx) error {
		saved, err := importStageOutput(ctx, tx, id, "inventory")
		if err != nil || saved != inventory {
			t.Fatal("lost inventory text", err)
		}
		brief, err := TeamBrief(ctx, tx, id, "")
		if err != nil || !strings.Contains(brief, inventory) {
			t.Fatal("team lost inventory on resume", err)
		}
		if gap, err := inventoryGap(ctx, tx, "p1", id, nil); err != nil || gap != "" {
			t.Fatal(gap, err)
		}
		selected, err := importscope.DecodeExtras(extras)
		if err != nil {
			return err
		}
		var out webv1.GetImportProgressResponse
		if err := screenMeasures(ctx, tx, "p1", selected, &out); err != nil {
			return err
		}
		if len(out.Parts) != 68 || out.ScreensRecorded.GetCount() != 66 || out.ScreensVerified.GetTotal() != 66 {
			t.Fatal("lost or double-counted shared screens", len(out.Parts), out.ScreensRecorded, out.ScreensVerified)
		}
		for _, part := range out.Parts {
			if part.Component == "packages/button kit" && part.ScreenId != ids[0] && part.ScreenId != ids[65] {
				t.Fatal("wrong shared screen", part)
			}
		}
		advanceImport(t, f.board, ctx, tx, id, "execute", "Solo: only one worker is available.")
		advanceImport(t, f.board, ctx, tx, id, "collect", "Integrated the existing record.")
		advanceImport(t, f.board, ctx, tx, id, "verify", "Checked the retained pages.")
		review, err := PrepareImportReview(ctx, tx, lead, builder1)
		if err != nil || !strings.Contains(review.Brief, inventory) {
			t.Fatal("reviewer lost the original inventory", err)
		}
		testReviewedInterface(t, ctx, tx, ids, inventory)
		return nil
	})
}

// A review of 66 screens with six states each has to start, and the reviewer has to see all of them.
func testReviewedInterface(t *testing.T, ctx context.Context, tx *store.Tx, ids []string, inventory string) {
	t.Helper()
	start, refreshed := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if _, err := tx.Exec(ctx, progressItems+`
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 UPDATE projects SET import_start_commit='`+start+`' WHERE id='p1'`); err != nil {
		t.Fatal(err)
	}
	states := []string{"Loading", "Ready", "Empty", "Errored", "Read only", "Offline after a change"}
	for i, id := range ids {
		commit := start
		if i%2 == 0 {
			commit = refreshed
		}
		for _, state := range states {
			if _, err := tx.Exec(ctx, "INSERT INTO ui_items(item_key,repository_id,inventory_project,inventory_team,cell,source_path,component_name,route,state,source_commit,screen_ids) VALUES($1 || $2,'r1','p1','','apps/web','apps/web/src/routes/index.tsx','',$1,$2,$3,$4)", "/workspace/"+id, state, commit, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	// One line per state, as the freshness hash holds them, is longer than a whole brief.
	if rows, err := reviewUIInventory(ctx, tx, "p1", ""); err != nil || len(rows) <= reviewBriefBytes {
		t.Fatal(len(rows), err)
	}
	review, err := PrepareImportReview(ctx, tx, lead, builder1)
	if err != nil {
		t.Fatal("the reviewer cannot start", err)
	}
	if len(review.Brief) > reviewBriefBytes || strings.Count(review.Brief, `"Offline after a change"`) != len(ids) && !strings.Contains(review.Brief, "kind interface") {
		t.Fatal("the brief hides a part of the interface", len(review.Brief))
	}
	// Longer names do not fit any brief. The reviewer reads them in pages.
	states[5] += strings.Repeat(" with unsaved work", 20)
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET state=$1 WHERE state='Offline after a change'", states[5]); err != nil {
		t.Fatal(err)
	}
	if review, err = PrepareImportReview(ctx, tx, lead, builder1); err != nil {
		t.Fatal("the reviewer cannot start", err)
	}
	if len(review.Brief) > reviewBriefBytes || !strings.Contains(review.Brief, inventory) || !strings.Contains(review.Brief, "66 routes with 396 states") {
		t.Fatal("the brief lost a part of the assignment", len(review.Brief))
	}
	if !strings.Contains(review.Brief, "kind interface") {
		t.Fatal("the brief does not say where the whole inventory is")
	}
	if err := review.Bind(ctx, tx, "interface-reviewer"); err != nil {
		t.Fatal(err)
	}
	text, results, err := ReviewedInterface(ctx, tx, "p1", "interface-reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256([]byte(text))); !strings.Contains(review.Brief, digest) {
		t.Fatal("the brief is not bound to the whole inventory")
	}
	for _, id := range ids {
		want := fmt.Sprintf("route %q shows %s: ", "/workspace/"+id, id)
		_, rest, found := strings.Cut(text, want)
		line, _, _ := strings.Cut(rest, "\n")
		if !found || strings.Count(line, `"`) != 2*len(states) {
			t.Fatal("the inventory lost states of", id, line)
		}
	}
	if strings.Count(text, start) != 1 || strings.Count(text, refreshed) != 1 {
		t.Fatal("the inventory repeats its commits")
	}
	if len(results) != len(ids)*len(states) {
		t.Fatal("a state has no result", len(results))
	}
	if other, more, err := ReviewedInterface(ctx, tx, "p1", "someone-else"); err != nil || other != "" || len(more) != 0 {
		t.Fatal("an agent without this review read its inventory", err)
	}
	testReviewedResults(t, ctx, tx, inventory)
	// A small inventory stands in the brief itself.
	if _, err := tx.Exec(ctx, "DELETE FROM import_reviews; DELETE FROM ui_items WHERE screen_ids<>'"+ids[0]+"'"); err != nil {
		t.Fatal(err)
	}
	if review, err = PrepareImportReview(ctx, tx, lead, builder1); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(review.Brief, "longer than this brief") || !strings.Contains(review.Brief, states[5]) {
		t.Fatal("a small inventory is not in the brief")
	}
}

// The reviewer of 1,006 states reads what Studio found for each of them. An accepted review stays
// bound to the declaration alone.
func testReviewedResults(t *testing.T, ctx context.Context, tx *store.Tx, inventory string) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 1006 - 396 {
		exec(`INSERT INTO ui_items(item_key,repository_id,cell,source_path,component_name,route,state) VALUES($1,'r1','apps/web','apps/web/src/kit.tsx',$1,'','Default')`, fmt.Sprintf("part-%d", i))
	}
	declared, err := reviewUIInventory(ctx, tx, "p1", "")
	if err != nil {
		t.Fatal(err)
	}
	// Every state but one is drawn. The others have a check, and three of those did not pass.
	exec("UPDATE ui_items SET node_id='1:2',snapshot='saved',capture=$1,checked=true,valid_digest=$1,placement_ok=true,interaction_ok=true,visual_ok=true WHERE item_key<>'part-0'", []byte("x"))
	exec("UPDATE ui_items SET checked=false WHERE item_key='part-1'")
	exec("UPDATE ui_items SET valid_digest=NULL WHERE item_key='part-2'")
	exec("UPDATE ui_items SET interaction_ok=false,link_checks=$1 WHERE item_key='part-3'", []byte(`[{"hash":"one"},{"problem":"Link \"Save\" landed on \"/old\"."}]`))
	exec("UPDATE ui_items SET visual_ok=false WHERE item_key IN ('part-4','part-1')")
	exec("UPDATE ui_items SET placement_ok=false,placement_problem='The label moved.' WHERE item_key='part-5'")
	exec("INSERT INTO ui_evidence VALUES('r1','a','defect',$1),('r1','b','review',''),('r1','c','false_positive','Only the font smoothing differs.')", "The border is missing. "+strings.Repeat("x", 1000))
	exec("INSERT INTO ui_regions VALUES('r1','part-4','a'),('r1','part-4','b'),('r1','part-6','c'),('r1','part-1','a')")

	if again, err := reviewUIInventory(ctx, tx, "p1", ""); err != nil || again != declared {
		t.Fatal("a check changed the text that an accepted review is bound to", err)
	}
	review, err := PrepareImportReview(ctx, tx, lead, builder1)
	if err != nil {
		t.Fatal("the reviewer cannot start", err)
	}
	if len(review.Brief) > reviewBriefBytes {
		t.Fatal("the brief is too long", len(review.Brief))
	}
	for _, want := range []string{inventory, "with 1006 states", "1005 are drawn, 1003 have a check of the current drawing, 1000 passed, 1 have open picture differences and 1 have link problems",
		"kind interface", "evidence for matching frames and prototype links", "The border is missing.", `\"Save\" landed`, "The label moved."} {
		if !strings.Contains(review.Brief, want) {
			t.Error("the brief lacks", want)
		}
	}
	text, results, err := ReviewedInterface(ctx, tx, "p1", "interface-reviewer")
	if err != nil || len(results) != 1006 {
		t.Fatal(len(results), err)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256([]byte(text))); !strings.Contains(review.Brief, digest) {
		t.Fatal("the brief is not bound to the declaration")
	}
	whole := strings.Join(results, "") + "\n"
	for _, want := range []string{`"part-0" "Default" not drawn`, `"part-1" "Default" drawn, without a check of the current drawing`, `"part-2" "Default" drawn, without a check of the current drawing`,
		`"part-3" "Default" not passed: link problem "Link \"Save\" landed on \"/old\"."`, `"part-5" "Default" not passed: different frame or component placement "The label moved."`, `"part-6" "Default" passed`} {
		if !strings.Contains(whole, want+"\n") {
			t.Error("the results lack", want)
		}
	}
	if !strings.Contains(whole, `"part-4" "Default" not passed: open picture differences: 1 confirmed as a defect "The border is missing. `) || !strings.Contains(whole, "open picture differences: 1 undecided\n") {
		t.Error("the results lack the picture differences")
	}
	// Hostile reasons still give a line that fits a page, and a confirmed defect stands before a long
	// list of links. A link that was compared by its address alone is not a plain pass.
	link := `{"problem":"` + strings.Repeat(`\\u0001`, 400) + `"}`
	exec("UPDATE ui_items SET interaction_ok=false,visual_ok=false,link_checks=$1 WHERE item_key='part-4'", []byte("["+strings.Repeat(link+",", 6)+link+"]"))
	exec("UPDATE ui_items SET link_checks=$1 WHERE item_key='part-6'", []byte(`[{"address_only":"button #2"}]`))
	if _, results, err = ReviewedInterface(ctx, tx, "p1", "interface-reviewer"); err != nil {
		t.Fatal(err)
	}
	for _, line := range results {
		if len(line) > 4096 {
			t.Error("a result does not fit a page", len(line))
		}
		if strings.Contains(line, `"part-4"`) && !strings.Contains(line, `not passed: open picture differences: 1 confirmed as a defect "The border is missing. `) {
			t.Error("links hide a confirmed defect", line)
		}
		if strings.Contains(line, `"part-6"`) && !strings.Contains(line, "passed (links compared by address only: 1)") {
			t.Error("an address-only link looks like a pass", line)
		}
	}
	exec("DELETE FROM ui_items WHERE component_name<>''")
}

func TestScreenInventoryByteBudget(t *testing.T) {
	t.Parallel()
	// A count may include unnamed screens alongside a named one.
	required := map[string]bool{"home": true}
	paths := map[string]bool{"apps/界": true, "packages/ui": true}
	budget := inventoryBudget{selected: paths}
	list := "Screens: home," + strings.Repeat("a", 64) + "," + strings.Repeat("b", 64)
	mapping := "\nScreen path: #2,#3 = apps/界\nScreen path: #2,#3 = packages/ui"
	if got := budget.screenBytes(required, 3); got != len(list+mapping) {
		t.Fatalf("budgeted %d bytes, want %d", got, len(list+mapping))
	}
	delete(paths, "packages/ui")
	if got := budget.screenBytes(required, 3); got != len(list+"\nScreen path: * = apps/界") {
		t.Fatal("unexpected single-path budget", got)
	}
	for _, id := range []string{"*", "#1", strings.Repeat("a", 65)} {
		goal := "- [screen:" + id + "] Save this page."
		if checkImportCapacity(map[int]statementRow{1: {Text: goal}}, budget) == nil || checkInventory(goal, "Screens: "+id) == nil {
			t.Errorf("accepted invalid screen identifier %q", id)
		}
	}
}

func TestCompactScreenReferences(t *testing.T) {
	t.Parallel()
	const screens = "Screens: 2,home,1\n"
	paths, err := inventoryScreenPaths(screens + "Screen path: * = web\nScreen path: #1, 1 = shared")
	if err != nil || strings.Join(paths["2"], ",") != "web,shared" || strings.Join(paths["1"], ",") != "web,shared" || strings.Join(paths["home"], ",") != "web" {
		t.Fatal("literal numeric identifiers and positions must remain distinct", paths, err)
	}
	for _, ref := range []string{"#0", "#4", "#", "#-1", "#01", "#1,2", "*,#1", "#1,#1", "* = web\nScreen path: #3"} {
		if _, err := inventoryScreenPaths(screens + "Screen path: " + ref + " = web"); err == nil {
			t.Errorf("accepted %q", ref)
		}
	}
	if _, err := inventoryScreenPaths("Screens: none\nScreen path: * = web"); err == nil {
		t.Fatal("mapped an empty inventory")
	}
}

func TestCombinedRecordLimits(t *testing.T) {
	t.Parallel()
	var budget inventoryBudget
	goal := func(n int) string { return fmt.Sprintf("- [screens:%d] Record the screens.", n) }
	if err := checkImportCapacity(map[int]statementRow{1: {Text: goal(66)}, 2: {Text: goal(66)}}, budget); err != nil {
		t.Fatal("two assignments of 66 screens", err)
	}
	if err := checkImportCapacity(map[int]statementRow{1: {Text: goal(importlimits.Screens + 1)}}, budget); err == nil || !strings.Contains(err.Error(), strconv.Itoa(importlimits.Screens)) {
		t.Fatal("more than a combined record holds", err)
	}
	// An assignment lists its screens in 8,192 bytes. The refusal names the way on.
	if err := checkImportCapacity(map[int]statementRow{1: {Text: goal(200)}}, budget); err == nil || !strings.Contains(err.Error(), "several assignments") {
		t.Fatal("one assignment with too many screens", err)
	}
	var ids []string
	for i := range importlimits.Screens + 1 {
		ids = append(ids, strconv.Itoa(i))
	}
	if err := checkInventory(goal(66), "Screens: "+strings.Join(ids[:66], ",")); err != nil {
		t.Fatal(err)
	}
	if err := checkInventory(goal(66), "Screens: "+strings.Join(ids, ",")); err == nil {
		t.Fatal("accepted more screens than a combined record holds")
	}
}
