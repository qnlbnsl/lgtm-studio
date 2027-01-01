package mockups

import (
	"context"
	"encoding/json"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
