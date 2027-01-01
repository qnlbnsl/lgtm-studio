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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportComparesAgreedScreens(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testImportComparesAgreedScreens(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testImportComparesAgreedScreens(t, newFixture(t)) })
}

func testImportComparesAgreedScreens(t *testing.T, f *fixture) {
	sprint := f.plan(lead, "- [screens:66] Import the screens.")
	f.write("finish with 65 of 66 agreed screens", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_session bytea;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE agents SET start_id='start';
 ALTER TABLE agents ADD COLUMN session_id text DEFAULT 'old';
 ALTER TABLE agents ADD COLUMN run_id text DEFAULT 'run';
 CREATE TABLE import_local_delivery(project_id text,base_commit text,delivered_commit text);
 CREATE TABLE import_github_delivery(project_id text,base_commit text,verified_commit text,previous_basic text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 CREATE TABLE repository_imports(repository_id text,state text);
 CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text);
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','mapped');
 UPDATE agents SET state='working';
 UPDATE project_stages SET phase_id='handover',end_result_agreed=true WHERE project_id='p1';
 UPDATE projects SET kind='import',import_extras='{"cells":[
 {"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"later","part":"IMPORT_PART_INTERFACE","timing":2}]}' WHERE id='p1';`+progressItems); err != nil {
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
		// The team of the sprint declares every route.
		if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES('screens','p1',9,'Screens',$1)", []string{sprint.SprintId}); err != nil {
			return err
		}
		var ids []string
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		add := func(i int) {
			t.Helper()
			if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest,valid_digest,route,screen_ids,inventory_team)
 VALUES('r1','web',$1,'web/router.ts','design.fig',$1,'snapshot',$2,true,true,true,true,$2,$2,$3,$1,'screens')`, ids[i], digest, "/"+ids[i]); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 66 {
			ids = append(ids, fmt.Sprintf("page-%d", i))
			if i != 7 {
				add(i)
			}
		}
		inventory := "Screens: " + strings.Join(ids, ",") + ",deferred\nScreen path: " + strings.Join(ids, ",") + " = web\nScreen path: deferred = later"
		if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ($1,1,'inventory',$2,false)", sprint.SprintId, inventory); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$2 WHERE id=$1", sprint.SprintId, digest); err != nil {
			return err
		}
		finish := func(want web.ImportStatus) *link.ImportRemainder {
			t.Helper()
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_status=1,import_end_requested=$1 WHERE id='p1'", want == web.ImportStatus_IMPORT_STATUS_PARTIAL); err != nil {
				t.Fatal(err)
			}
			_, got, err := FinishImport(ctx, tx, "m1", &link.CallToolRequest{AgentId: lead, StartId: "start", RunId: "run", Tool: &link.CallToolRequest_FinishImport{FinishImport: &link.FinishImportRequest{SessionReport: "The screens are imported."}}})
			if err != nil || got != want {
				t.Fatal(got, want, err)
			}
			var data []byte
			if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE id='p1'").Scan(&data); err != nil {
				t.Fatal(err)
			}
			var session link.ImportSession
			if err := proto.Unmarshal(data, &session); err != nil {
				t.Fatal(err)
			}
			return session.Remaining
		}
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "page-7.") || strings.Contains(gap, "deferred") {
			t.Fatal("the delivery accepts 65 of 66 agreed screens", gap, err)
		}
		checks := acceptance.Checks("sprint/"+sprint.SprintId, "- [screens:66] Import the screens.", "")
		if gap, err := sprintInterfaceGap(ctx, tx, "p1", sprint.SprintId, 1, checks); err != nil || !strings.Contains(gap, "page-7.") {
			t.Fatal("the assignment check passes without the screen", gap, err)
		}
		left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
		if len(left.Cells) != 1 || left.Cells[0].Component != "web" || left.MissingScreenCount != 1 || len(left.MissingScreens) != 1 || left.MissingScreens[0] != "page-7" {
			t.Fatal("the remainder does not name the missing screen", left)
		}
		// A route that no agent captured is no capture of its screen.
		add(7)
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET capture=NULL WHERE item_key='page-7'"); err != nil {
			return err
		}
		if left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); left.MissingScreenCount != 1 {
			t.Fatal("an uncaptured route counts as its screen", left)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET capture=checked_digest WHERE item_key='page-7'"); err != nil {
			return err
		}
		// Adding page-7 carried the other pages from an earlier drawing.
		previous := make([]byte, 32)
		previous[0] = 1
		exec("UPDATE ui_items SET checked_digest=$1 WHERE item_key<>'page-7'", previous)
		// A registration of the earlier file cannot use the carried checks.
		exec("UPDATE design_file_revisions SET content_digest=$1", previous)
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "page-6 ") {
			t.Fatal("accepted the rendered file after a later save", gap, err)
		}
		if left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); len(left.Cells) != 1 {
			t.Fatal("wrong registration", left)
		}
		exec("UPDATE design_file_revisions SET content_digest=$1", digest)
		// Even an exact rendering is insufficient if the proof was lost.
		exec("UPDATE ui_items SET valid_digest=NULL WHERE item_key='page-7'")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "page-7 ") || strings.Contains(gap, "page-6 ") {
			t.Fatal("only the broken chain needs another check", gap, err)
		}
		if left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); len(left.Cells) != 1 {
			t.Fatal("broken chain", left)
		}
		exec("UPDATE ui_items SET valid_digest=$1 WHERE item_key='page-7'", digest)
		// The right address already shows page-7. The wrong address blocks the
		// final check only while it belongs to this import's inventory.
		exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,checked,placement_ok,interaction_ok,visual_ok,route,screen_ids)
 VALUES('r1','web','wrong','web/router.ts','','','',false,false,false,false,'/wrong','page-7')`)
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "/wrong") || !strings.Contains(gap, "without a drawing") {
			t.Fatal("the final check missed the undrawn route", gap, err)
		}
		exec("UPDATE ui_items SET inventory_project='' WHERE item_key='wrong'")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || gap != "" {
			t.Fatal("refused all agreed screens", gap, err)
		}
		if left := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); left.MissingScreenCount != 0 {
			t.Fatal(left)
		}

		// The mockups of a screen have named states. A capture of the route alone shows none of them.
		mock, err := proto.Marshal(&link.RecordMocksRequest{Screens: []*link.MockScreenRecord{
			{Id: "page-0", States: []*link.MockStateRecord{{Name: "Empty"}, {Name: "Loaded list"}}},
			{Id: "deferred", States: []*link.MockStateRecord{{Name: "Empty"}}},
		}})
		if err != nil {
			return err
		}
		exec("INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", mock)
		// Only the check of a captured state is left to the Import lead.
		teamCaptured := false
		lacks := func(what string, states ...string) {
			t.Helper()
			exec("UPDATE projects SET import_status=1 WHERE id='p1'")
			delivery, err := uiDeliveryGap(ctx, tx, "p1")
			if err != nil {
				t.Fatal(err)
			}
			assignment, err := sprintInterfaceGap(ctx, tx, "p1", sprint.SprintId, 1, checks)
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range states {
				if !strings.Contains(delivery, state) || strings.Contains(assignment, state) == teamCaptured {
					t.Fatal("accepts", what, "without", state, delivery, assignment)
				}
			}
			if len(states) == 0 {
				if delivery != "" || assignment != "" {
					t.Fatal("refused", what, delivery, assignment)
				}
				if left := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); left.MissingStateCount != 0 {
					t.Fatal(left)
				}
				return
			}
			left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
			if left.MissingScreenCount != 0 || int(left.MissingStateCount) != len(states) || !slices.Equal(left.MissingStates, states) || len(left.Cells) != 1 || left.Cells[0].Component != "web" {
				t.Fatal("the remainder does not name the missing states of", what, left)
			}
		}
		lacks("only the default state", "page-0/Empty", "page-0/Loaded list")
		addState := func(state, agreed string, checked bool) {
			t.Helper()
			exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest,valid_digest,route,screen_ids,state,agreed_states,inventory_team)
 VALUES('r1','web',$1,'web/router.ts','design.fig',$1,'snapshot',$2,$3,true,true,true,$2,$2,'/page-0','page-0',$4,$5,'screens')`, "page-0-"+state, digest, checked, state, agreed)
		}
		addState("empty", "", true)
		lacks("one of two states", "page-0/Loaded list")
		addState("Busy", `["page-0/Loaded list"]`, false)
		teamCaptured = true
		lacks("a state that lost its check", "page-0/Loaded list")
		teamCaptured = false
		exec("UPDATE ui_items SET checked=true WHERE item_key='page-0-Busy'")
		lacks("every agreed state")
		// One captured state shows one agreed state of a screen, by its own name or by a mapping.
		remock := func(record *link.RecordMocksRequest) {
			t.Helper()
			data, err := proto.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			exec("UPDATE mockup_revisions SET record=$1", data)
		}
		remock(&link.RecordMocksRequest{Screens: []*link.MockScreenRecord{{Id: "page-0", States: []*link.MockStateRecord{{Name: "Empty"}, {Name: "Loaded list"}, {Name: "Busy"}}}}})
		lacks("a mapped state for its own name too", "page-0/Busy")
		exec(`UPDATE ui_items SET agreed_states='["page-0/Loaded list","page-0/Busy"]' WHERE item_key='page-0-Busy'`)
		lacks("two mappings of one state", "page-0/Busy")
		addState("Other", `["page-0/Busy"]`, true)
		lacks("a state for each agreed state")
		exec(`DELETE FROM ui_items WHERE item_key='page-0-Other'; UPDATE ui_items SET agreed_states='["page-0/Loaded list"]' WHERE item_key='page-0-Busy'`)
		// A state that a later record leaves out stays agreed, also when its screen left the record.
		remock(&link.RecordMocksRequest{
			Screens:       []*link.MockScreenRecord{{Id: "page-0", States: []*link.MockStateRecord{{Name: "Empty"}, {Name: "Loaded list"}}}},
			OmittedStates: []*link.MockOmittedState{{ScreenId: "page-0", Name: "Error"}, {ScreenId: "page-1", Name: "Error"}, {ScreenId: "deferred", Name: "Error"}},
		})
		lacks("a record that leaves states out", "page-0/Error", "page-1/Error")
		remock(&link.RecordMocksRequest{Screens: []*link.MockScreenRecord{{Id: "page-0", States: []*link.MockStateRecord{{Name: "Empty"}, {Name: "Loaded list"}}}}})
		exec("DELETE FROM ui_items WHERE item_key='page-0-Busy'")
		// Only the owner leaves a state out, by dropping the proposal to import it.
		exec("INSERT INTO end_result_statements(project_id,number,text,exclusion,revision,proposed,pending,failure_prevented,owner_work,can_defer) VALUES('p1',90,$1,false,1,true,true,'A gap','None',true)", "Import the loaded list.\n[state:page-0/Loaded list] It needs live data.")
		lacks("an open proposal", "page-0/Loaded list")
		if err := decideAdditions(ctx, tx, &web.AgreeEndResultRequest{ProjectId: "p1", Revision: 1, DropNumbers: []uint32{90}}, true); err != nil {
			t.Fatal(err)
		}
		lacks("a state that the owner left out")
		exec("DELETE FROM proposal_decisions; DELETE FROM end_result_statements WHERE number=90; DELETE FROM ui_items WHERE item_key='page-0-empty'; DELETE FROM mockup_revisions")

		// A second application is selected too, and each application has its own screens.
		exec(`UPDATE projects SET import_extras='{"cells":[
 {"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"admin","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='p1'`)
		agree := func(number int, admin string) {
			t.Helper()
			exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ($1,$2,'inventory',$3,false)", sprint.SprintId, number,
				"Screens: "+strings.Join(ids, ",")+",console\nScreen path: "+strings.Join(ids, ",")+" = web\nScreen path: "+admin+" = admin")
		}
		addAdmin := func(route, screens string) {
			t.Helper()
			exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,checked_digest,valid_digest,route,screen_ids,inventory_team)
 VALUES('r1','admin',$1,'admin/router.ts','design.fig',$1,'snapshot',$2,true,true,true,true,$2,$2,$3,$4,'screens')`, "admin"+route, digest, route, screens)
		}
		agree(2, "console")
		addAdmin("/console", "console")
		if left := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); left.MissingScreenCount != 0 {
			t.Fatal(left)
		}
		wrong := func(what string) {
			t.Helper()
			// A completed import compares nothing any more.
			exec("UPDATE projects SET import_status=1 WHERE id='p1'")
			if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || !strings.Contains(gap, "page-7 (web).") {
				t.Fatal("the delivery accepts", what, gap, err)
			}
			if gap, err := sprintInterfaceGap(ctx, tx, "p1", sprint.SprintId, 1, checks); err != nil || !strings.Contains(gap, "page-7 (web).") {
				t.Fatal("the assignment check accepts", what, gap, err)
			}
			if left := finish(web.ImportStatus_IMPORT_STATUS_PARTIAL); left.MissingScreenCount != 1 || left.MissingScreens[0] != "page-7" || len(left.Cells) != 1 || left.Cells[0].Component != "web" {
				t.Fatal("the remainder does not name the screen of", what, left)
			}
		}
		exec("DELETE FROM ui_items WHERE item_key='page-7'")
		exec("UPDATE ui_items SET screen_ids='console,page-7' WHERE route='/console'")
		wrong("65 web routes and a claim on another route")
		exec("UPDATE ui_items SET screen_ids='console' WHERE route='/console'")
		addAdmin("/page-7", "page-7")
		wrong("66 routes with one in the wrong application")
		// A screen that both applications share needs a route in one of them.
		agree(3, "console,page-7")
		exec("UPDATE projects SET import_status=1 WHERE id='p1'")
		if gap, err := uiDeliveryGap(ctx, tx, "p1"); err != nil || gap != "" {
			t.Fatal("refused a shared screen", gap, err)
		}
		if left := finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); left.MissingScreenCount != 0 {
			t.Fatal(left)
		}
		return nil
	})
}
