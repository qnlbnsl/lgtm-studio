package mockups

import (
	"context"
	"encoding/json"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestUISavedComposition(t *testing.T) {
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	s := New(Options{Store: db, Machines: designMachineFunc(func(_ string, r machinecalls.Request) machinecalls.Result {
		if !r.Call.GetHttpExchange().CompareUi {
			t.Fatal("unexpected machine operation")
		}
		return machinecalls.Result{Data: []byte("[]"), Reply: &pb.CallReply{Result: &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200}}}}
	})})
	j := &uiJob{Key: "page", Path: "d.fig", Kind: "screen", Capture: uiCapture{
		Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: "panel"}}},
		Spec:   []byte("{}"), Browser: testPNG(0),
		Observations: json.RawMessage(`[{"path":"0","source":"web/app.ts#Unknown"}]`),
		Questions:    json.RawMessage(`[{"id":"q","reason":"mapping","occurrences":[{"item":"page","path":"0"},{"item":"other","path":"0"}]}]`),
	}}
	if _, err := captureEvidence(j.Key, &j.Capture, &placementCounts{Linked: 1, Overrides: 2}); err != errMachineReply {
		t.Fatal(err)
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", []*pb.UiItem{{Key: j.Key, SourcePath: "web/app.ts", Route: "/", State: "Home"}}, nil); err != nil {
			return err
		}
		verify := func(want placementCounts) {
			t.Helper()
			var raw []byte
			if err := tx.QueryRow(ctx, `SELECT composition FROM ui_items WHERE repository_id='r' AND item_key='page'`).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var got placementEvidence
			if err := json.Unmarshal(raw, &got); err != nil || got.placementCounts != want || len(got.Questions) != 1 || got.Questions[0] != (familyEvidence{ID: "q", Reason: "mapping", Source: "web/app.ts#Unknown", Count: 1}) {
				t.Fatal(string(raw), err)
			}
		}
		// There is just one outer placement. Its checked descendants also count.
		d := uiDrawing{Node: "1:2", Snapshot: "s", Instances: []*pb.UiInstanceNode{{}}, Composition: &placementCounts{Linked: 3, Overrides: 1}}
		if _, err := saveUIDrawing(ctx, tx, "r", j, d); err != nil {
			return err
		}
		verify(*d.Composition)
		// A check after a hand edit supersedes the original count.
		for _, step := range []uiCheck{
			{Renders: [][]byte{testPNG(0)}, Placement: true, Composition: &placementCounts{Linked: 4, Overrides: 2}},
			{Missing: true, Composition: &placementCounts{}},
		} {
			raw, err := json.Marshal(step)
			if err != nil {
				return err
			}
			check, err := s.compareUI(ctx, "r", j, raw)
			if err != nil {
				return err
			}
			if err = saveUICheck(ctx, tx, "r", j.Key, check); err != nil {
				return err
			}
			verify(*step.Composition)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCompositionProgressUsesTheCurrentQuestionsOnce(t *testing.T) {
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('r','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit,import_extras)
 VALUES ('p','r','f','m','lead','Import','Goal','import','work','main','request','commit','{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}')`); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", []*pb.UiItem{{Key: "one", SourcePath: "web/app.ts", Route: "/", State: "Home"}, {Key: "two", SourcePath: "web/app.ts", Route: "/two", State: "Second"}}, nil); err != nil {
			return err
		}
		saved := []byte(`{"Linked":4,"Overrides":2,"Questions":[{"ID":"q","Reason":"repeated","Count":1}]}`)
		blocked := []byte(`{"Questions":[{"ID":"q","Reason":"repeated","Count":1},{"ID":"help","Reason":"mapping","Count":1}]}`)
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET composition=$1,blocked_composition=$2 WHERE item_key='one'", saved, blocked); err != nil {
			return err
		}
		out := new(web.GetImportProgressResponse)
		if err := compositionProgress(ctx, tx, "p", out); err != nil {
			return err
		}
		if out.LinkedOccurrences != 4 || out.LocalOverrides != 2 || len(out.UnresolvedFamilies) != 1 || out.UnresolvedFamilies[0].Id != "help" {
			t.Errorf("a blocked recapture duplicated saved evidence: %v", out)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET composition=$1 WHERE item_key='two'", saved); err != nil {
			return err
		}
		out = new(web.GetImportProgressResponse)
		if err := compositionProgress(ctx, tx, "p", out); err != nil {
			return err
		}
		if len(out.UnresolvedFamilies) != 2 || len(out.UnresolvedFamilies[1].Screens) != 2 || out.LinkedOccurrences != 8 {
			t.Errorf("a second occurrence did not count: %v", out)
		}
		out = &web.GetImportProgressResponse{LeftOut: []*web.ImportLeftOut{{Kind: "interface"}}}
		if err := compositionProgress(ctx, tx, "p", out); err != nil {
			return err
		}
		if out.LinkedOccurrences != 0 || out.LocalOverrides != 0 || len(out.UnresolvedFamilies) != 0 {
			t.Errorf("a deferred drawing contributed evidence: %v", out)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
