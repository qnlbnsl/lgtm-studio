package link_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A pause keeps the list of drawings that an agent handed over, and the start that continues the agent
// finishes it. A pause that arrives during a drawing loses no state of the list.
func TestUIListWaitsDuringAPause(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		for _, timing := range []string{"during", "after"} {
			t.Run(backend+"/"+timing, func(t *testing.T) {
				db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
				var notices []string
				svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer, UINotice: func(_ context.Context, _ *store.Tx, _, _ string, text string) error {
					notices = append(notices, text)
					return nil
				}})
				step := func(want bool) {
					t.Helper()
					if busy, err := svc.StepUILists(t.Context()); err != nil || busy != want {
						t.Fatalf("The step answered %v, %v, and the test expected %v.", busy, err, want)
					}
				}
				items := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: &pb.RecordUiInventoryRequest{Cell: "web",
					Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/button.ts", States: []string{"A", "B"}}}}}}).GetRecordUiInventory().GetItems()
				var states []any
				for _, item := range items {
					states = append(states, map[string]any{"key": item.Key, "script": map[string]any{"route": "/", "selector": "button"}})
				}
				body, err := json.Marshal(map[string]any{"list_id": "paused", "preview_id": "preview", "states": states})
				if err != nil {
					t.Fatal(err)
				}
				if r := call(uiLead, 2, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: string(body)}}}); r.GetRefusal() != nil {
					t.Fatal(r)
				}
				// The old capture can return before or after the new writer takes over.
				resume := func() {
					exec("DELETE FROM agent_stop_intents")
					exec("UPDATE agents SET state='failed',failure_reason='paused',resume_mark='with_turn' WHERE id=$1", uiLead)
					exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
					if timing == "after" {
						step(false)
					}
					// The pause ends, and the agent has not started again yet.
					exec("DELETE FROM project_pauses")
					if timing == "after" {
						step(false)
					}
					if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						if _, err := tx.Exec(ctx, "UPDATE agents SET state='starting',start_id='next',failure_reason=NULL,resume_mark=NULL WHERE id=$1", uiLead); err != nil {
							return err
						}
						return mockups.ContinueUILists(ctx, tx, uiLead, uiStart, "next")
					}); err != nil {
						t.Fatal(err)
					}
					if timing == "after" {
						step(false)
					}
					if peer.writes != 0 {
						t.Fatalf("A paused agent's list wrote %d times.", peer.writes)
					}
					exec("UPDATE agents SET state='working' WHERE id=$1", uiLead)
				}
				// The project pauses while the first drawing runs.
				peer.during = func() {
					peer.during = nil
					exec("INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES('p','',clock_timestamp())")
					exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'paused',clock_timestamp(),false,NULL,false)", uiMachineID, uiLead, uiStart)
					if timing == "during" {
						resume()
					}
				}
				step(true)
				if timing == "after" {
					step(false)
					resume()
				}
				for range 4 {
					if _, err := svc.StepUILists(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if len(notices) != 1 || !strings.Contains(notices[0], `"passed_count":2`) {
					t.Fatalf("The list ended with %v.", notices)
				}
			})
		}
	}
}
