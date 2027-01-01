package link_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// submitButtons hands over one list for each of two components.
func submitButtons(t *testing.T, call uiCall, lead, preview string) {
	t.Helper()
	for i, item := range call(lead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: &pb.RecordUiInventoryRequest{Cell: "web",
		Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/button.ts", States: []string{"A", "B"}}}}}}).GetRecordUiInventory().GetItems() {
		body, err := json.Marshal(map[string]any{"list_id": item.Key, "preview_id": preview, "states": []any{map[string]any{"key": item.Key, "script": map[string]any{"route": "/", "selector": "button"}}}})
		if err != nil {
			t.Fatal(err)
		}
		if r := call(lead, 2+i, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: string(body)}}}); r.GetRefusal() != nil {
			t.Fatal(r)
		}
	}
}

// The lists of a lead go on with the start that continues it after an idle release, a restart or a new
// secret. A lead that stopped for good, or that came back in another role, ends its lists.
func TestUIListFollowsItsLead(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		for _, name := range []string{"released", "released during a turn", "released before a pause", "restarted", "renewed", "stopped", "other role"} {
			t.Run(backend+"/"+name, func(t *testing.T) {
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
				finished := func(want int) {
					t.Helper()
					if len(notices) != want {
						t.Fatalf("%d lists finished, want %d: %v", len(notices), want, notices)
					}
					for _, notice := range notices {
						if !strings.Contains(notice, `"passed_count":1`) {
							t.Fatalf("A list lost its state: %s", notice)
						}
					}
				}
				continues := func() {
					t.Helper()
					if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						if _, err := tx.Exec(ctx, "UPDATE agents SET state='starting',start_id='next',run_id=NULL,failure_reason=NULL,resume_mark=NULL,idle_release=NULL,sign_in_renewal=NULL WHERE id=$1", uiLead); err != nil {
							return err
						}
						return mockups.ContinueUILists(ctx, tx, uiLead, uiStart, "next")
					}); err != nil {
						t.Fatal(err)
					}
					step(false)
					exec("UPDATE agents SET state='idle',run_id='next-run' WHERE id=$1", uiLead)
				}
				submitButtons(t, call, uiLead, "preview")
				const released = "UPDATE agents SET state='idle',run_id=NULL,idle_release='released' WHERE id=$1"
				switch name {
				case "released", "released during a turn":
					if name == "released" {
						exec(released, uiLead)
					} else {
						peer.during = func() { peer.during = nil; exec(released, uiLead) }
					}
					step(true)
					finished(1)
					continues()
					step(true)
					finished(2)
				case "released before a pause":
					exec(released, uiLead)
					exec("INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES('p','',clock_timestamp())")
					step(false)
					exec("DELETE FROM project_pauses")
					step(true)
					finished(1)
					continues()
					step(true)
					finished(2)
				case "restarted", "renewed":
					if name == "restarted" {
						exec("UPDATE agents SET state='failed',run_id=NULL,failure_reason='machine_restarted',resume_mark='with_turn' WHERE id=$1", uiLead)
					} else {
						exec("UPDATE agents SET state='stopped',run_id=NULL,sign_in_renewal='stopping' WHERE id=$1", uiLead)
					}
					step(false)
					continues()
					step(true)
					step(true)
					finished(2)
				case "stopped", "other role":
					if name == "stopped" {
						exec("UPDATE agents SET state='stopped',run_id=NULL WHERE id=$1", uiLead)
					} else {
						continues()
						exec("UPDATE agents SET role='builder' WHERE id=$1", uiLead)
					}
					step(true)
					step(true)
					exec("UPDATE agents SET state='working',start_id='next',role='lead' WHERE id=$1", uiLead)
					finished(0)
				}
				step(false)
				if finishes := name != "stopped" && name != "other role"; finishes == (peer.writes == 0) {
					t.Fatalf("The lists saved %d drawings.", peer.writes)
				}
			})
		}
	}
}

// A restart of the runner ends the preview of the lists. The lists wait until the lead starts it again, and the
// lead hears of it once for all of them. A preview that never returns ends the lists with one answer each.
func TestUIListWaitsForItsPreview(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		for _, name := range []string{"returns", "returns for a team", "never returns"} {
			t.Run(backend+"/"+name, func(t *testing.T) {
				returns := name != "never returns"
				caller := uiLead
				if name == "returns for a team" {
					caller = uiTeam // The team draws from the preview of the Import lead.
				}
				db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
				var asked, ended []string
				svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer, UINotice: func(_ context.Context, _ *store.Tx, machine, agent, text string) error {
					if strings.Contains(text, "start_import_preview") {
						if machine != uiMachineID || agent != uiLead {
							t.Errorf("The agent %s on the machine %s was asked for the preview.", agent, machine)
						}
						asked = append(asked, text)
					} else {
						ended = append(ended, text)
					}
					return nil
				}})
				// round gives every list one turn.
				round := func() {
					t.Helper()
					exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
					for range 2 {
						if _, err := svc.StepUILists(t.Context()); err != nil {
							t.Fatal(err)
						}
					}
				}
				submitButtons(t, call, caller, "preview")
				exec("UPDATE previews SET state='stopped'")
				exec("UPDATE import_preview_launches SET failure_reason=$1", int32(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED))
				round()
				if len(asked) != 1 || len(ended) != 0 || peer.captures != 0 {
					t.Fatalf("The lists asked with %v, ended with %v and ran %d captures.", asked, ended, peer.captures)
				}
				if busy, err := svc.StepUILists(t.Context()); err != nil || busy {
					t.Fatalf("The waiting lists ran again at once: %v, %v", busy, err)
				}
				if returns {
					exec("UPDATE previews SET state='starting'")
					round()
					exec("UPDATE import_preview_launches SET failure_reason=0,launch_id='again'")
					round()
					exec("UPDATE previews SET state='running'")
					round()
					if len(asked) != 1 || len(ended) != 2 || !strings.Contains(ended[0], `"passed_count":1`) || !strings.Contains(ended[1], `"passed_count":1`) {
						t.Fatalf("The lists asked with %v and ended with %v.", asked, ended)
					}
					return
				}
				for range 90 {
					round()
				}
				if len(asked) != 3 || len(ended) != 2 || !strings.Contains(ended[0], `"reason":"The sample-data preview stopped."`) {
					t.Fatalf("The lists asked with %v and ended with %v.", asked, ended)
				}
			})
		}
	}
}
