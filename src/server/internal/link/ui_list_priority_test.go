package link_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestUIQueue(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			notices := []string{}
			step := func() bool {
				t.Helper()
				svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer, UINotice: func(_ context.Context, _ *store.Tx, _, _ string, text string) error {
					notices = append(notices, text)
					return nil
				}})
				busy, err := svc.StepUILists(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				return busy
			}
			n := 2000
			declare := func(owner, name string, screen bool) string {
				t.Helper()
				n++
				i := &pb.RecordUiInventoryRequest{Cell: "web"}
				if screen {
					i.Screens = []*pb.UiScreen{{SourcePath: "web/routes.ts", Route: "/", States: []string{name}}}
				} else {
					i.Components = []*pb.UiComponent{{SourcePath: "web/" + name + ".ts", Name: "Button", States: []string{"main"}}}
				}
				result := call(owner, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: i}})
				if result.GetRefusal() != nil {
					t.Fatal(result)
				}
				return result.GetRecordUiInventory().Items[0].Key
			}
			run := func(owner, json string) *pb.CallToolResponse {
				n++
				return call(owner, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: json}}})
			}
			ok := func(owner, json string) string {
				t.Helper()
				r := run(owner, json)
				if r.GetOpenpencil() == nil {
					t.Fatal(r)
				}
				return r.GetOpenpencil().ResultJson
			}
			submit := func(owner, id, key, master string) {
				t.Helper()
				script := map[string]any{"route": "/", "selector": "button"}
				if master != "" {
					delete(script, "selector")
					script["instances"] = []any{map[string]any{"key": master, "selector": "button"}}
				}
				args, _ := json.Marshal(map[string]any{"list_id": id, "preview_id": "preview", "states": []any{map[string]any{"key": key, "script": script}}})
				ok(owner, string(args))
			}
			sidebar := declare(uiTeam, "Sidebar", false)
			page := declare(uiLead, "Home", true)
			other := declare(uiLead, "Other", false)
			submit(uiLead, "background", other, "")
			submit(uiLead, "page", page, sidebar)
			submit(uiTeam, "sidebar", sidebar, "")
			submit(uiTeam, "duplicate", sidebar, "")
			if got := run(uiTeam, `{"list_id":"background","agent_id":"`+uiLead+`","cancel":true}`); got.GetRefusal() == nil {
				t.Fatal("cross-team cancellation", got)
			}
			if got := run(uiLead, `{"list_queued":true}`).GetOpenpencil().GetResultJson(); !strings.Contains(got, "duplicate") || !strings.Contains(got, "background") || strings.Contains(got, "selector") {
				t.Error("lead cannot find lists or scripts disclosed", got)
			}
			cancel := `{"list_id":"duplicate","agent_id":"` + uiTeam + `","cancel":true}`
			for range 2 {
				if got := run(uiLead, cancel).GetOpenpencil().GetResultJson(); !strings.Contains(got, `"status":"cancelled"`) {
					t.Error("queued list was not cancelled", got)
				}
			}
			if !step() || len(notices) != 1 || !strings.Contains(notices[0], `"status":"cancelled"`) || peer.writes != 0 {
				t.Fatal("queued cancellation notice not delivered exactly once", notices)
			}
			notices = nil
			exec("UPDATE ui_lists SET ready_at=$1 WHERE list_id='sidebar'", time.Now().Add(5*time.Minute))
			step()
			if got := ok(uiLead, `{"list_id":"page"}`); !strings.Contains(got, `"status":"queued"`) {
				t.Fatal("consumer lost while master unavailable", got)
			}
			if step() {
				t.Error("a blocked consumer spun while the master waited")
			}
			exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			submit(uiLead, "unrelated", other, "")
			exec("UPDATE ui_lists SET last_turn=20 WHERE list_id='sidebar'")
			step()
			if got := ok(uiTeam, `{"list_id":"sidebar"}`); !strings.Contains(got, `"passed_count":1`) {
				t.Fatal("shared component was not promoted", got, notices)
			}
			step()
			if got := ok(uiLead, `{"list_id":"page"}`); !strings.Contains(got, `"passed_count":1`) {
				t.Fatal("consumer did not wake after master", got, notices)
			}
			if got := run(uiLead, `{"list_id":"page","cancel":true}`); got.GetRefusal() == nil {
				t.Fatal("finished work cancelled", got)
			}
			step()
			if step() || peer.writes != 4 || len(notices) != 4 {
				t.Fatal("unexpected duplicate work", peer.writes, notices)
			}

			// The caller's order and ID remain valid even when the master
			// originally followed the screen. Reopen between every turn.
			raw := `{"list_id":"reverse","preview_id":"preview","states":[{"key":"` + page + `","script":{"route":"/","instances":[{"key":"` + other + `","selector":"button"}]}},{"key":"` + other + `","script":{"route":"/","selector":"button"}}]}`
			ok(uiLead, raw)
			probed := false
			peer.during = func() {
				peer.during = nil
				probed = true
				if got := run(uiLead, `{"list_id":"reverse","cancel":true}`); got.GetRefusal() == nil {
					t.Error("cancelled an active capture")
				}
			}
			step()
			if got := ok(uiLead, raw); !probed || !strings.Contains(got, `"passed":["`+other+`"]`) || !strings.Contains(got, `"status":"queued"`) {
				t.Fatal("did not persist reordered prefix", got)
			}
			if got := run(uiLead, `{"list_id":"reverse","cancel":true}`); got.GetRefusal() == nil {
				t.Fatal("cancelled partially processed work")
			}
			step()
			if got := ok(uiLead, raw); !strings.Contains(got, `"passed":["`+other+`","`+page+`"]`) || !strings.Contains(got, `"status":"finished"`) || step() {
				t.Fatal("incorrect restart after reordered prefix", got)
			}
			// No script travels with a recheck. Load just the saved script,
			// and use the same dependency when the producer is delayed.
			n++
			result := call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: `{"list_id":"recheck","states":[{"key":"` + page + `"}]}`}}})
			if result.GetRefusal() != nil {
				t.Fatal(result)
			}
			submit(uiLead, "later", other, "")
			exec("UPDATE ui_lists SET ready_at=$1 WHERE list_id='later'", time.Now().Add(5*time.Minute))
			if step() {
				t.Fatal("check ran before its saved master")
			}
			ok(uiLead, `{"list_id":"later","cancel":true}`)
			if !step() {
				t.Fatal("check lost after cancellation")
			}
			// A removed machine cannot receive a notice. Transient errors
			// retry later, without keeping an unrelated batch from running.
			for _, id := range []string{"gone", "transient"} {
				submit(uiTeam, id, sidebar, "")
				ok(uiLead, `{"list_id":"`+id+`","agent_id":"`+uiTeam+`","cancel":true}`)
				exec("UPDATE ui_lists SET machine_id=$1 WHERE list_id=$1", id)
			}
			registry := machines.NewRegistry()
			retry := errors.New("temporary")
			svc := mockups.New(mockups.Options{Store: db, UINotice: func(ctx context.Context, tx *store.Tx, machine, _, _ string) error {
				if machine == "transient" {
					return retry
				}
				_, err := registry.Lock(ctx, tx, machine)
				return err
			}})
			var failures int
			for range 2 {
				if _, err := svc.StepUILists(t.Context()); err != nil {
					failures++
				}
			}
			if failures != 1 || step() {
				t.Fatal("failed notices looped", failures)
			}
			submit(uiLead, "other-work", other, "")
			if !step() || step() {
				t.Fatal("transient notice blocked a batch")
			}
			exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			if !step() || step() || !strings.Contains(notices[len(notices)-1], "transient") {
				t.Fatal("notice retry lost")
			}
			for i := 0; i < 33; i++ {
				submit(uiLead, fmt.Sprintf("batch-%d", i), other, "")
			}
			var list struct {
				Next   string `json:"next_cursor"`
				Queued []struct {
					ID string `json:"list_id"`
				}
			}
			if err := json.Unmarshal([]byte(ok(uiLead, `{"list_queued":true}`)), &list); err != nil || list.Next == "" || len(list.Queued) != 32 {
				t.Fatal("missing queue cursor", list, err)
			}
			ok(uiLead, `{"list_id":"`+list.Queued[0].ID+`","cancel":true}`)
			if err := json.Unmarshal([]byte(ok(uiLead, `{"list_queued":true,"cursor":"`+list.Next+`"}`)), &list); err != nil || len(list.Queued) != 1 {
				t.Fatal("skipped a batch after cancellation", list, err)
			}
		})
	}
}
