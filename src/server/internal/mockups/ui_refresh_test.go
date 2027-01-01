package mockups

import (
	"context"
	"fmt"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestInterfaceInventoryAcrossCommits(t *testing.T) {
	t.Parallel()
	checkInventoryAcrossCommits(t, migrated.NewStore(t, "ui_refresh", projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()))
}

func TestSQLiteInterfaceInventoryAcrossCommits(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	checkInventoryAcrossCommits(t, db)
}

const runningPreview = "01900000-0000-7000-8000-000000000001"

func checkInventoryAcrossCommits(t *testing.T, db *store.Store) {
	started, refreshed := strings.Repeat("a", 40), strings.Repeat("b", 40)
	sources := map[string]string{
		started + ":web/kit.ts":      "export function Button(){} export function Legacy(){}",
		started + ":web/routes.ts":   "routes = ['/', '/old']",
		refreshed + ":web/kit.ts":    "export function Button(){}",
		refreshed + ":web/routes.ts": "routes = ['/', '/new']",
	}
	s := New(Options{Machines: designMachineFunc(func(_ string, req machinecalls.Request) machinecalls.Result {
		read := req.Call.GetResolveObjects()
		got := &link.ResolvedObjects{}
		for _, d := range read.Declarations {
			data := sources[read.Commit+":"+d.SourcePath]
			object := ""
			if data != "" {
				object = strings.Repeat("a", 40)
			}
			got.Objects = append(got.Objects, object)
			got.Matches = append(got.Matches, strings.Contains(data, d.Name+d.Route))
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: got}}}
	})})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := setupUIImport(ctx, tx, started); err != nil {
			return err
		}
		declare := func(agent string, req *link.RecordUiInventoryRequest) (*link.RecordUiInventoryResult, string) {
			t.Helper()
			req.Cell = "web"
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_RecordUiInventory{RecordUiInventory: req}})
			if err != nil {
				t.Fatal(err)
			}
			return reply.GetRecordUiInventory(), reply.GetRefusal().GetSentence()
		}
		component := func(name string, states ...string) *link.UiComponent {
			return &link.UiComponent{SourcePath: "web/kit.ts", Name: name, States: states}
		}
		screen := func(route string, states ...string) *link.UiScreen {
			return &link.UiScreen{SourcePath: "web/routes.ts", Route: route, States: states}
		}
		commitOf := func(key string) (commit string) {
			t.Helper()
			if err := tx.QueryRow(ctx, "SELECT source_commit FROM ui_items WHERE item_key=$1", key).Scan(&commit); err != nil {
				t.Fatal(err)
			}
			return commit
		}
		all := &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Button", "Default"), component("Legacy", "Default")}, Screens: []*link.UiScreen{screen("/", "Ready"), screen("/old", "Ready")}}
		// A path with nothing to draw is finished by its reason, until its interface is declared.
		empty := func() (rows int) {
			t.Helper()
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_empty_cells WHERE project_id='import' AND cell='web' AND sprint_id='sprint' AND source_commit=$1", started).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			return rows
		}
		nothing := &link.RecordUiInventoryRequest{NothingToDraw: "It holds helpers only."}
		for range 2 {
			if got, why := declare("first", nothing); got == nil || len(got.Items) != 0 || empty() != 1 {
				t.Fatal("the empty path was not saved", got, why)
			}
		}
		if got, _ := declare("first", &link.RecordUiInventoryRequest{NothingToDraw: "It holds helpers only.", Components: all.Components}); got != nil {
			t.Fatal("accepted components for an empty path")
		}
		first, why := declare("first", all)
		if empty() != 0 {
			t.Fatal("the path still counts as empty after its interface was declared")
		}
		if got, why := declare("first", nothing); got != nil || !strings.Contains(why, "the declared component Button") || !strings.Contains(why, "the declared route /old") || empty() != 0 {
			t.Fatal("a path with a declared interface was called empty", why)
		}
		if len(first.GetItems()) != 4 || first.Total != 4 || first.NextOffset != 0 {
			t.Fatal(first, why)
		}
		button := first.Items[0].Key
		if commitOf(button) != started {
			t.Fatal("the evidence names no source commit")
		}
		if _, why := declare("second", &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Button", "Default")}}); !strings.Contains(why, "team first") {
			t.Fatal("a running team lost its item", why)
		}
		if _, why := declare("first", &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Legacy")}}); !strings.Contains(why, "still in its source") {
			t.Fatal("retired a component that is still there", why)
		}
		for name, gone := range map[string]*link.RecordUiInventoryRequest{
			"a mistyped router":    {Screens: []*link.UiScreen{{SourcePath: "web/route.ts", Route: "/old"}}},
			"a mistyped component": {Components: []*link.UiComponent{{SourcePath: "web/kti.ts", Name: "Legacy"}}},
		} {
			if _, why := declare("first", gone); !strings.Contains(why, "recorded at web/") {
				t.Fatal(name, "was taken as a disappearance", why)
			}
		}
		if _, why := declare("first", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{screen("/typo")}}); !strings.Contains(why, "/typo is not recorded") {
			t.Fatal("retired a route that was never recorded", why)
		}

		// The base branch moved, and the refresh released the items.
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit=$1 WHERE id='import'", refreshed); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET source_commit='',node_id='1:2',design_path='design/import-interface.fig',snapshot='snapshot'"); err != nil {
			return err
		}
		plan := &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", Tool: &link.CallToolRequest_CheckUiItem{CheckUiItem: &link.CheckUiItemRequest{Key: button}}}
		if reply, err := fixtureTool(ctx, tx, s, plan); err != nil || reply.GetRefusal().GetSentence() != errUIReleased.Error() {
			t.Fatal("old evidence stayed usable", reply, err)
		}
		if _, why := declare("second", all); !strings.Contains(why, "not found in its source") {
			t.Fatal("read the sources of the old commit", why)
		}
		second, why := declare("second", &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Button", "Default"), component("Legacy")}, Screens: []*link.UiScreen{screen("/", "Ready"), screen("/old"), screen("/new", "Ready")}})
		if len(second.GetItems()) != 3 {
			t.Fatal("another team could not take over the released items", why)
		}
		if _, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{screen("/old")}}); why != "" {
			t.Fatal("a repeated retirement was refused", why)
		}
		// The application of the first start still answers. It shows the code before the refresh.
		if _, err := tx.Exec(ctx, `INSERT INTO previews(id,project_id,name,command,port,machine_id,state) VALUES ('`+runningPreview+`','import','App','npm run dev',3100,'machine','running');
 INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,source_commit) VALUES ('`+runningPreview+`','lead','/import','launch','`+started+`');
 UPDATE agents SET permission_level=3`); err != nil {
			return err
		}
		c, err := toolCaller(ctx, tx, "machine", "lead")
		if err != nil {
			return err
		}
		capture := func() error {
			t.Helper()
			_, err := uiPlan(ctx, tx, c, "lead", &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", Tool: &link.CallToolRequest_CaptureUiPage{
				CaptureUiPage: &link.CaptureUiPageRequest{PreviewId: runningPreview, Key: button, Script: &link.UiPageScript{Route: "/", Selector: "button"}}}})
			return err
		}
		if err := capture(); err != errUIPreview {
			t.Fatal("captured an application that runs the code before the refresh", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET source_commit=$1", refreshed); err != nil {
			return err
		}
		if err := capture(); err != nil {
			t.Fatal("refused the application of the declared commit", err)
		}
		// Evidence of one commit is none for the next, even when nothing released the item.
		evidence := func() (captured, checked bool) {
			t.Helper()
			if err := tx.QueryRow(ctx, "SELECT capture IS NOT NULL,checked FROM ui_items WHERE item_key=$1", button).Scan(&captured, &checked); err != nil {
				t.Fatal(err)
			}
			return captured, checked
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET capture=$1,checked=true WHERE item_key=$2", []byte("{}"), button); err != nil {
			return err
		}
		same := &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Button", "Default")}}
		if _, why := declare("second", same); why != "" {
			t.Fatal(why)
		}
		if captured, checked := evidence(); !captured || !checked {
			t.Fatal("a repeated declaration lost its evidence")
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET source_commit=$1 WHERE item_key=$2", started, button); err != nil {
			return err
		}
		if _, why := declare("second", same); why != "" {
			t.Fatal(why)
		}
		if captured, checked := evidence(); captured || checked {
			t.Fatal("the evidence of the earlier commit counts for the new one", captured, checked)
		}
		if second.Items[0].Key != button || second.Items[0].NodeId != "1:2" || commitOf(button) != refreshed {
			t.Fatal("the new declaration lost the drawing or its commit", second)
		}
		// A route names the agreed screens that it shows, and the reviewer reads the whole declaration.
		home := screen("/", "Ready")
		home.ScreenIds = []string{"Home page"}
		if got, _ := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); got != nil {
			t.Fatal("accepted an invalid screen identifier")
		}
		home.ScreenIds = []string{"home", "start"}
		if _, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); why != "" {
			t.Fatal(why)
		}
		// A state can show an agreed state that has another name in the mockups.
		for name, wrong := range map[string]*link.UiAgreedState{
			"an unknown state":  {ScreenId: "home", AgreedState: "Loaded", State: "Gone"},
			"a foreign screen":  {ScreenId: "settings", AgreedState: "Loaded", State: "Ready"},
			"an unnamed target": {ScreenId: "home", State: "Ready"},
		} {
			home.AgreedStates = []*link.UiAgreedState{wrong}
			if got, _ := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); got != nil {
				t.Fatal("accepted", name)
			}
		}
		// One state shows at most one agreed state of a screen.
		home.AgreedStates = []*link.UiAgreedState{{ScreenId: "home", AgreedState: "Loaded", State: "Ready"}, {ScreenId: "home", AgreedState: "Empty", State: "Ready"}}
		if got, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); got != nil || !strings.Contains(why, "only one agreed state") {
			t.Fatal("one state shows two agreed states of a screen", why)
		}
		home.AgreedStates = []*link.UiAgreedState{{ScreenId: "home", AgreedState: "Loaded", State: "Ready"}, {ScreenId: "start", AgreedState: "First visit", State: "Ready"}}
		if _, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); why != "" {
			t.Fatal(why)
		}
		// The agreed inventory gives a screen to its application. Another application cannot claim it.
		agree := func(number int, home string) {
			t.Helper()
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('sprint',$1,'inventory',$2,false)", number, "Screens: home,start\nScreen path: start = web\n"+home); err != nil {
				t.Fatal(err)
			}
		}
		agree(11, "Screen path: home = apps/admin")
		if _, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); !strings.Contains(why, "home belongs to apps/admin") || !strings.Contains(why, "not to web") {
			t.Fatal("a route claimed a screen of another application", why)
		}
		agree(12, "Screen path: home = apps/admin\nScreen path: home = web")
		if _, why := declare("second", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{home}}); why != "" {
			t.Fatal("refused a shared screen", why)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
 VALUES ('check','import','machine','Check','codex',1,'working',false,'check-start','run',1,1,1,1,1,'reviewer','lead','Review');
 INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES ('check',1,1,transaction_timestamp(),1,'user','Review.')`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('sprint',1,'collect','Drawn.',false)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest) VALUES ('import','commit','key','scope','candidate');
INSERT INTO import_review_workers(project_id,manifest,assignment_id,area,worker_id) VALUES('import','candidate','a','interface','check')`); err != nil {
			return err
		}
		read := func(agent, cursor string) *link.ReadDesignRecordResult {
			t.Helper()
			req := &link.ReadDesignRecordRequest{Kind: "interface"}
			if cursor != "" {
				req.Cursor = &cursor
			}
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_ReadDesignRecord{ReadDesignRecord: req}})
			if err != nil {
				t.Fatal(err)
			}
			return reply.GetReadDesignRecord()
		}
		if got := read("check", "").GetFragment(); !strings.Contains(got, `route "/" shows home,start: "Ready" (agreed ["home/Loaded","start/First visit"])`) || !strings.Contains(got, refreshed) || !strings.Contains(got, `route "/new"`) {
			t.Fatal("the reviewer cannot read the declared interface", got)
		}
		if got := read("first", ""); got.GetFragment() != "" {
			t.Fatal("another agent read the inventory of a review", got)
		}
		// The same record holds what Studio's own check found, with the stored reasons.
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET node_id='1:3',snapshot='saved',capture=$1,checked=true,valid_digest=$1,placement_ok=true,link_checks=$2 WHERE route='/'", []byte("{}"), []byte(`[{"problem":"The link is dead."}]`)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ui_evidence(repository_id,evidence_hash,verdict,reason,scores,browser_crop,design_crop) SELECT 'repo','hash','defect','The border is missing.','{}',capture,capture FROM ui_items WHERE route='/';
 INSERT INTO ui_regions(repository_id,item_key,element,x,y,width,height,evidence_hash) SELECT 'repo',item_key,'button',0,0,1,2,'hash' FROM ui_items WHERE route='/'`); err != nil {
			return err
		}
		if got := read("check", "").GetFragment(); !strings.Contains(got, `"/" "Ready" not passed: open picture differences: 1 confirmed as a defect "The border is missing."; link problem "The link is dead."`) || !strings.Contains(got, `"/new" "Ready" not drawn`) {
			t.Fatal("the reviewer cannot read the results of the checks", got)
		}
		var left int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE inventory_project='import'").Scan(&left); err != nil || left != 3 {
			t.Fatal("a removed component or route still counts", left, err)
		}

		sources[refreshed+":web/pages.ts"] = "routes = ['/wrong', '/right', '/past', '/other']"
		sources[refreshed+":web/other.ts"] = "routes = ['/other', '/alias']"
		checkUndrawnRoute(t, ctx, tx, declare)

		// A replacement takes the sprint of its predecessor, and with it the items.
		if _, err := tx.Exec(ctx, "UPDATE teams SET sprint_ids=$1 WHERE id='second'", []string{}); err != nil {
			return err
		}
		if got, why := declare("first", &link.RecordUiInventoryRequest{Screens: []*link.UiScreen{screen("/new", "Ready")}}); len(got.GetItems()) != 1 {
			t.Fatal(why)
		}

		// One declaration of more than 128 states is saved whole and read in pages.
		var states []string
		for i := range 50 {
			states = append(states, fmt.Sprintf("State %d", i))
		}
		large := &link.RecordUiInventoryRequest{Components: []*link.UiComponent{component("Button", states...)}, Screens: []*link.UiScreen{screen("/", states...), screen("/new", states...)}}
		keys := map[string]bool{}
		for pages := 0; ; pages++ {
			got, why := declare("lead", large)
			if got == nil || got.Total != 150 || len(got.Items) > maxUIPage || len(got.Items)%50 != 0 || pages > 3 {
				t.Fatal("a page divided the states of one screen", len(got.GetItems()), why)
			}
			for _, item := range got.Items {
				keys[item.Key] = true
			}
			if large.Offset = got.NextOffset; large.Offset == 0 {
				break
			}
		}
		if len(keys) != 150 {
			t.Fatalf("read %d of 150 states", len(keys))
		}
		// The pages of a review belong to one version of the inventory.
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET state=state || $1 WHERE inventory_project='import'", strings.Repeat(" and more", 12)); err != nil {
			return err
		}
		whole, page := "", read("check", "")
		for page.NextCursor != nil {
			if len(page.Fragment) > recordPageBytes {
				t.Fatal("a page is too long", len(page.Fragment))
			}
			whole, page = whole+page.Fragment, read("check", *page.NextCursor)
			// A check that ends between two pages does not send the reviewer back to the start.
			if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=NOT checked"); err != nil {
				return err
			}
		}
		declared, results, found := strings.Cut(whole+page.Fragment, "Studio's own result")
		if !found || strings.Count(declared, "State ") != 150 || strings.Count(results, "State ") != 150 {
			t.Fatal("the reviewer read an incomplete inventory", strings.Count(declared, "State "), strings.Count(results, "State "))
		}
		cursor := read("check", "").GetNextCursor()
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET state=state || '.' WHERE inventory_project='import' AND route='/'"); err != nil {
			return err
		}
		if got := read("check", cursor); got != nil {
			t.Fatal("joined the pages of two inventories")
		}
		large.Offset = 7
		if got, _ := declare("lead", large); got != nil {
			t.Fatal("accepted an offset inside the states of one component")
		}
		large.Offset, large.Screens[1].States = 100, append(states, "Unsaved")
		if _, why := declare("lead", large); !strings.Contains(why, "without an offset") {
			t.Fatal("read items that are not saved", why)
		}
		large.Offset = 0
		for i := range maxUIPage {
			large.Screens[1].States = append(large.Screens[1].States, fmt.Sprintf("Extra %d", i))
		}
		if _, why := declare("lead", large); !strings.Contains(why, "/new") || !strings.Contains(why, "Nothing was saved") {
			t.Fatal("no reason for too many states of one screen", why)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%#v", err)
	}
}

func checkUndrawnRoute(t *testing.T, ctx context.Context, tx *store.Tx, declare func(string, *link.RecordUiInventoryRequest) (*link.RecordUiInventoryResult, string)) {
	t.Helper()
	route := func(address string, states ...string) *link.UiScreen {
		return &link.UiScreen{SourcePath: "web/pages.ts", Route: address, States: states, ScreenIds: []string{"orders", "list"}}
	}
	record := func(screens ...*link.UiScreen) {
		t.Helper()
		if got, why := declare("first", &link.RecordUiInventoryRequest{Screens: screens}); got == nil {
			t.Fatal("could not record", screens, why)
		}
	}
	refuse := func(agent, reason string, screens ...*link.UiScreen) {
		t.Helper()
		got, why := declare(agent, &link.RecordUiInventoryRequest{Screens: screens})
		if got != nil || !strings.Contains(why, reason) {
			t.Errorf("expected refusal mentioning %q for %v, got %v %q", reason, screens, got, why)
		}
	}
	wrong := route("/wrong", "Ready", "Empty")
	wrong.AgreedStates = []*link.UiAgreedState{{ScreenId: "orders", State: "Ready", AgreedState: "Loaded"}}
	gone := route("/wrong")
	gone.ScreenIds = nil // A removal cannot choose which recorded screens to protect.
	other := route("/other", "Ready", "Empty")
	other.AgreedStates = wrong.AgreedStates
	other.SourcePath = "web/other.ts"
	record(wrong, other)
	refuse("first", "web/pages.ts", gone)

	// Even a matching source path and state list cannot cross import or cell boundaries.
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET source_path='web/pages.ts',inventory_project='elsewhere' WHERE route='/other'`); err != nil {
		t.Fatal(err)
	}
	refuse("first", "web/pages.ts", gone)
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET inventory_project='import',cell='other' WHERE route='/other'`); err != nil {
		t.Fatal(err)
	}
	refuse("first", "web/pages.ts", gone)
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET source_path='web/other.ts',cell='web' WHERE route='/other'`); err != nil {
		t.Fatal(err)
	}

	right := route("/right", "Ready", "Empty")
	right.ScreenIds = []string{"orders", "listing"}
	right.AgreedStates = wrong.AgreedStates
	record(right)
	refuse("first", "screen list", gone)
	right.ScreenIds = []string{"list", "orders"}
	right.States = []string{"Ready"}
	record(right)
	refuse("first", "Empty", gone)
	right.States = []string{"Ready", "Empty"}
	right.AgreedStates = nil
	record(right)
	refuse("first", "Loaded", gone)
	right.AgreedStates = wrong.AgreedStates
	record(right)
	refuse("second", "team first", gone)
	refuse("first", "web/pages.ts", gone, route("/right"))
	right.States = []string{"Ready"}
	refuse("first", "Empty", gone, right)
	record(gone)
	record(gone)
	var retired int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE route='/wrong' AND inventory_project='' AND retired_project='import'").Scan(&retired); err != nil || retired != 2 {
		t.Fatal("did not retire both states", retired, err)
	}
	refuse("first", "/right", route("/right"))

	record(route("/past", "Ready", "Empty"), route("/right", "Ready", "Empty"))
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET node_id='1:2' WHERE route='/past' AND state='Empty'"); err != nil {
		t.Fatal(err)
	}
	refuse("first", "drawn", route("/past"))
	record(route("/past", "Ready"))
	refuse("first", "drawn", route("/past"))

	// A shared state name alone does not prove that two routes show the same page.
	alias := &link.UiScreen{Route: "/alias", SourcePath: "web/other.ts", States: []string{"Default"}}
	other = &link.UiScreen{Route: "/other", SourcePath: "web/other.ts", States: []string{"Default"}}
	record(alias, other)
	alias.States = nil
	refuse("first", "agreed screen", alias)
	refuse("first", "agreed screen", alias, other)
}

func setupUIImport(ctx context.Context, tx *store.Tx, started string) error {
	// The settings of this import are already promoted. That must not block a capture.
	if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit,import_extras)
VALUES ('import','repo','folder','machine','lead','Import','Goal','import','import','main','request','`+started+`','{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}');
INSERT INTO import_options(project_id,setup_policy,promoted) VALUES ('import','manual',true);
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task,branch,worktree_path)
VALUES ('lead','import','machine','Lead','codex',2,'working',true,'start','run',1,1,1,1,1,'lead',NULL,NULL,'import','/import'),
 ('first','import','machine','First','codex',2,'working',false,'first-start','run',1,1,1,1,1,'team_lead','lead','Draw','first','/first'),
 ('second','import','machine','Second','codex',2,'working',false,'second-start','run',1,1,1,1,1,'team_lead','lead','Draw','second','/second');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) SELECT id,1,1,transaction_timestamp(),1,'user','Import.' FROM agents;`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO project_stages(project_id,repository_id,phase_id,end_result_agreed,workflow_sha256) VALUES ('import','repo','import',true,$1)", make([]byte, 32)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('sprint','import','repo',1,'Screens','- Draw the interface.',1,'execute',1,1,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
		return err
	}
	for i, team := range []string{"first", "second"} {
		if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES ($1,'import',$2,$1,$3)", team, i+1, []string{"sprint"}); err != nil {
			return err
		}
	}
	return nil
}
