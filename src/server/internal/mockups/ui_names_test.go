package mockups

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func TestDrawingLabels(t *testing.T) {
	for _, tc := range []struct{ route, area, screen string }{
		{"/", "Screens", "Home"},
		{"/settings/notification-preferences?token=private#help", "Settings", "Notification preferences"},
		{"/?page=settings&tab=apiKeys&lang=en", "Settings", "Api Keys"},
		{"/#/orders/123/edit", "Orders", "Edit"},
		{"/teams/:teamId/billing.html", "Teams", "Billing"},
		{"/orders/deadbeef0011", "Screens", "Orders"},
		{"/?page=project-import-progress-end-dialog#/p/importlgtm/center/import", "Project", "Project import progress end dialog"},
		{"/?page=project-import-progress-complete#/p/importlgtm/center/import", "Project", "Project import progress complete"},
		{"/?page=design-architecture-map-flow#/r/hidden-id/design/architecture", "Design", "Design architecture map flow"},
		{"/#/p/importlgtm/center/import", "Center", "Import"},
		{"/r/some-account/design/architecture", "Design", "Architecture"},
		{"/accounts", "Screens", "Accounts"},
	} {
		if area, screen := routeLabels(tc.route); area != tc.area || screen != tc.screen {
			t.Errorf("%s got %q and %q", tc.route, area, screen)
		}
	}
	name := func(cell, file, symbol, route, state string) uiJob {
		t.Helper()
		var job uiJob
		item := &uiInventoryItem{cell: cell, UiItem: &link.UiItem{SourcePath: file, Name: symbol, Route: route, State: state}}
		if err := job.nameDrawing(t.Context(), nil, target{}, item); err != nil {
			t.Fatal(err)
		}
		return job
	}
	button := name("web", "web/ui.ts", "SaveButton", "", "hovered [abc123abcdef]")
	if button.Kind != "component" || button.Name != "Save Button" || button.State != "Hovered" || button.Screen != "" {
		t.Fatalf("unexpected component labels %q %q", button.Name, button.State)
	}
	if name("web", "web/ui.ts", "SaveButton", "", "Default").GroupKey != button.GroupKey ||
		name("web", "web/other.ts", "SaveButton", "", "Default").GroupKey == button.GroupKey {
		t.Fatal("component group must follow its file and symbol")
	}
	home := name("web", "web/home.ts", "", "/", "Home")
	if home.State != "Default" || home.GroupKey == "" || home.GroupKey != name("web", "web/moved.ts", "", "/", "Loading").GroupKey ||
		home.GroupKey == name("other", "other/home.ts", "", "/", "Home").GroupKey {
		t.Fatal("route group must follow its product and route")
	}
}

func TestSQLiteDrawingNamesSurviveRecapture(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		commit := strings.Repeat("a", 40)
		if err := setupUIImport(ctx, tx, commit); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO previews(id,project_id,name,command,port,machine_id,state) VALUES ('`+runningPreview+`','import','App','npm run dev',3100,'machine','running');
 INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,source_commit) VALUES ('`+runningPreview+`','lead','/import','launch','`+commit+`');
 UPDATE agents SET permission_level=3`); err != nil {
			return err
		}
		c, err := toolCaller(ctx, tx, "machine", "lead")
		if err != nil {
			return err
		}
		const drawing = "design/registered.fig"
		if _, err := saveDesign(ctx, tx, c, &link.RecordDesignRequest{Commit: commit, File: drawing}, make([]byte, 32), false); err != nil {
			return err
		}
		const route = "/settings/profile?user=12345"
		item := &link.UiItem{Key: "key", SourcePath: "web/router.ts", Route: route, State: "logged-in"}
		if err := saveUIItems(ctx, tx, "repo", "import", "web", "first", commit, []*link.UiItem{item}, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET screen_ids='account,project-profile',agreed_states='["project-profile/Signed in"]' WHERE item_key='key'`); err != nil {
			return err
		}
		recordTitle := func(rev int, title string) error {
			data, err := proto.Marshal(&link.RecordMocksRequest{Screens: []*link.MockScreenRecord{{Id: "project-profile", Name: title}}})
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES('project:import',$1,'lead','machine','/import',$2)`, rev, data)
			return err
		}
		if err := recordTitle(1, "Personal details"); err != nil {
			return err
		}
		capture := func() (*uiJob, error) {
			return uiPlan(ctx, tx, c, "lead", &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", Tool: &link.CallToolRequest_CaptureUiPage{
				CaptureUiPage: &link.CaptureUiPageRequest{PreviewId: runningPreview, Key: item.Key, Script: &link.UiPageScript{Route: route}}}})
		}
		first, err := capture()
		if err != nil {
			return err
		}
		if first.Name != "Personal details" || first.Screen != first.Name || first.Area != "Project" || first.Kind != "screen" || first.State != "Signed in" || first.GroupKey == "" || first.Path != drawing || first.Capture.Landed != route {
			t.Fatalf("unexpected screen %q / %q / %q in %q", first.Area, first.Screen, first.State, first.Path)
		}
		// Different preview routes and inventory keys can represent one screen.
		second := &uiJob{Key: "another-key"}
		alternate := &uiInventoryItem{
			UiItem: &link.UiItem{Route: "/?page=profile-signed-out#/p/example/account", State: "Signed out"},
			cell:   "web", screenIDs: "project-profile",
		}
		if err := second.nameDrawing(ctx, tx, c.target, alternate); err != nil {
			return err
		}
		if second.GroupKey != first.GroupKey || second.Area != first.Area || second.Screen != first.Screen || second.State != "Signed out" {
			t.Fatal("states of one agreed screen split across sections")
		}
		data, err := json.Marshal(uiBatch{Jobs: []uiJob{*first}})
		if err != nil {
			return err
		}
		for _, field := range []string{`"Area":"Project"`, `"Screen":"Personal details"`, `"State":"Signed in"`, `"GroupKey":"` + first.GroupKey + `"`} {
			if !strings.Contains(string(data), field) {
				t.Errorf("batch lacks %s", field)
			}
		}
		if _, err := saveUIDrawing(ctx, tx, c.repositoryID, first, uiDrawing{Node: "1:7", Snapshot: "before"}); err != nil {
			return err
		}
		if err := recordTitle(2, "My profile"); err != nil {
			return err
		}
		next, err := capture()
		if err != nil {
			return err
		}
		if next.Screen != "My profile" || next.Key != first.Key || next.GroupKey != first.GroupKey || next.Node != "1:7" || next.Path != drawing || next.Snapshot != "before" {
			t.Fatal("title change lost drawing identity")
		}
		reply, err := saveUIDrawing(ctx, tx, c.repositoryID, next, uiDrawing{Node: next.Node, Preserved: true, Snapshot: "owner edit"})
		if err != nil {
			return err
		}
		if !reply.GetCaptureUiPage().GetPreservedEdit() {
			t.Fatal("recapture failed to preserve the owner's edit")
		}
		check, err := uiPlan(ctx, tx, c, "lead", &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", Tool: &link.CallToolRequest_CheckUiItem{CheckUiItem: &link.CheckUiItemRequest{Key: item.Key}}})
		if err != nil {
			return err
		}
		if check.Name != next.Name || check.State != next.State || check.GroupKey != next.GroupKey || check.Key != item.Key || check.Kind != "screen" || check.Snapshot != "before" || check.Node != "1:7" || check.Path != drawing {
			t.Fatal("check lost saved identity or accepted an owner edit as an imported snapshot")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
