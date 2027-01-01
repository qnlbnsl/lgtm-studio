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
		want := &link.ImportLabel{Cell: "web", SourcePath: item.SourcePath, Route: route, State: "Signed in", ScreenId: "project-profile", Title: "Personal details"}
		if !proto.Equal(first.Label, want) || first.Kind != "screen" || first.Path != drawing || first.Capture.Landed != route {
			t.Fatal(first.Label)
		}
		// Different preview routes and inventory keys can represent one screen.
		second := &uiJob{Key: "another-key"}
		alternate := &uiInventoryItem{
			UiItem: &link.UiItem{Route: "/?page=profile-signed-out#/p/example/account", State: "Signed out"},
			cell:   "web", screenIDs: "project-profile",
		}
		if err := second.drawingFacts(ctx, tx, c.target, alternate); err != nil {
			return err
		}
		if second.Label.ScreenId != first.Label.ScreenId || second.Label.Title != first.Label.Title || second.Label.State != "Signed out" {
			t.Fatal("states of one agreed screen lost their common title or identifier")
		}
		data, err := json.Marshal(uiBatch{Jobs: []uiJob{*first}})
		if err != nil {
			return err
		}
		var batch uiBatch
		if err = json.Unmarshal(data, &batch); err != nil || len(batch.Jobs) != 1 || !proto.Equal(batch.Jobs[0].Label, want) || strings.Contains(string(data), `"GroupKey"`) {
			t.Fatal("batch changed the source facts or included display labels", err)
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
		if next.Label.Title != "My profile" || next.Key != first.Key || next.Label.ScreenId != first.Label.ScreenId || next.Node != "1:7" || next.Path != drawing || next.Snapshot != "before" {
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
		if !proto.Equal(check.Label, next.Label) || check.Key != item.Key || check.Kind != "screen" || check.Snapshot != "before" || check.Node != "1:7" || check.Path != drawing {
			t.Fatal("check lost saved identity or accepted an owner edit as an imported snapshot")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
