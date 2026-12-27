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

func TestUILists(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			var notices []string
			restart := func() *mockups.Service {
				return mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer, UINotice: func(_ context.Context, _ *store.Tx, _, _ string, text string) error {
					notices = append(notices, text)
					return nil
				}})
			}
			svc := restart()
			step := func() {
				t.Helper()
				if _, err := svc.StepUILists(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			n := 500
			declare := func(agent string, states ...string) []string {
				n++
				r := call(agent, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: &pb.RecordUiInventoryRequest{Cell: "web", Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/" + agent + ".ts", States: states}}}}})
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				var keys []string
				for _, i := range r.GetRecordUiInventory().Items {
					keys = append(keys, i.Key)
				}
				return keys
			}
			submit := func(agent, id string, keys ...string) string {
				t.Helper()
				args := map[string]any{"list_id": id}
				if len(keys) > 0 {
					var states []any
					for _, key := range keys {
						states = append(states, map[string]any{"key": key, "script": map[string]any{"route": "/", "selector": "button"}})
					}
					args["states"] = states
					args["preview_id"] = "preview"
				}
				body, _ := json.Marshal(args)
				n++
				r := call(agent, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: string(body)}}})
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				return r.GetOpenpencil().GetResultJson()
			}
			a := declare(uiLead, "A", "B", "C")
			b := declare(uiTeam, "D", "E")
			submit(uiLead, "first", a...)
			submit(uiLead, "first", a...)
			submit(uiTeam, "second", b...)
			if peer.writes != 0 {
				t.Fatal("list ran inside the call")
			}
			// One lost reply and a new service between turns. No state may be saved twice.
			peer.loseReply = true
			step()
			peer.loseReply = false
			svc = restart()
			for i := 0; i < 2 && peer.writes < 2; i++ {
				step()
			}
			if peer.writes != 2 || !strings.Contains(submit(uiTeam, "second"), b[0]) || !strings.Contains(submit(uiLead, "first"), a[0]) {
				t.Fatal("teams did not alternate", peer.writes, notices)
			}
			peer.refusal = "Cannot reach this selector."
			step()
			peer.refusal = ""
			svc = restart()
			exec("UPDATE agents SET state='idle'")
			for range 4 {
				step()
			}
			exec("UPDATE agents SET state='working'")
			result := submit(uiLead, "first", a...)
			if len(notices) != 2 || peer.writes != 4 || !strings.Contains(result, "Cannot reach this selector.") || !strings.Contains(result, a[1]) || !strings.Contains(result, a[2]) || !strings.Contains(result, `"passed_count":2`) {
				t.Fatal(result, notices, peer.writes)
			}
			submit(uiLead, "unknown", strings.Repeat("a", 64), a[0])
			step()
			step()
			if result := submit(uiLead, "unknown"); !strings.Contains(result, "unavailable") || peer.writes != 5 {
				t.Fatal(result, peer.writes)
			}
			submit(uiTeam, "stop", b...)
			exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiTeam, uiStart)
			step()
			exec("DELETE FROM agent_stop_intents")
			svc = restart()
			step()
			if peer.writes != 5 || !strings.Contains(submit(uiTeam, "stop"), "stopped") {
				t.Fatal("stopped work resumed", peer.writes)
			}
			submit(uiLead, "disconnect", a[0])
			peer.disconnectOnCheck = true
			step()
			if peer.writes != 6 || !strings.Contains(submit(uiLead, "disconnect"), "queued") {
				t.Fatal("did not wait for reconnection", peer.writes)
			}
			svc = restart()
			// The runner can reconnect before the worker observes the failed call.
			peer.offline = false
			exec("UPDATE ui_lists SET ready_at=clock_timestamp() WHERE list_id='disconnect'")
			step()
			if peer.writes != 6 || !strings.Contains(submit(uiLead, "disconnect"), "queued") {
				t.Fatal("fast reconnect lost the interrupted check", peer.writes)
			}
			peer.disconnectOnCheck = false
			peer.discrepancy = true
			exec("UPDATE ui_lists SET ready_at=clock_timestamp() WHERE list_id='disconnect'")
			step()
			var answer struct {
				Failed []struct {
					Hashes []string `json:"evidence_hashes"`
				}
			}
			account := submit(uiLead, "disconnect")
			if peer.writes != 6 || json.Unmarshal([]byte(account), &answer) != nil || len(answer.Failed) != 1 || len(answer.Failed[0].Hashes) != 1 {
				t.Fatal("lost comparison or repeated capture", account, peer.writes)
			}
			detail := &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: `{"detail_key":"` + a[0] + `"}`}}}
			if got := call(uiTeam, 910, detail); got.GetRefusal() == nil {
				t.Fatal("cross-team read", got)
			}
			if got := call(uiLead, 911, detail).GetCheckUiItem(); len(got.GetEntries()) != 1 || got.Entries[0].EvidenceHash != answer.Failed[0].Hashes[0] || len(got.Entries[0].BrowserPng) == 0 {
				t.Fatal("missing evidence", got)
			}
			decide := &pb.CallToolRequest{Tool: &pb.CallToolRequest_DecideUiRegion{DecideUiRegion: &pb.DecideUiRegionRequest{EvidenceHash: answer.Failed[0].Hashes[0], Reason: "The glyph edge is within tolerance.", Verdict: pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE}}}
			if got := call(uiLead, 912, decide); got.GetDecideUiRegion() == nil {
				t.Fatal("could not decide", got)
			}
			submit(uiTeam, "foreign", a[0])
			step()
			if result := submit(uiTeam, "foreign"); peer.writes != 6 || !strings.Contains(result, `"failed_count":1`) {
				t.Fatal("cross-team capture", result)
			}
			exec("UPDATE import_preview_launches SET source_commit='wrong' WHERE preview_id='preview'")
			submit(uiLead, "stale", a[1])
			step()
			if result := submit(uiLead, "stale"); peer.writes != 6 || !strings.Contains(result, "source commit") {
				t.Fatal("wrong preview revision", result)
			}
		})
	}
}
