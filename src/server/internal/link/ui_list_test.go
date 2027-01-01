package link_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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
			// Save the good prefix. The next team gets one whole turn.
			peer.rejectKey = a[1]
			step()
			svc = restart()
			step()
			if !strings.Contains(submit(uiTeam, "second"), b[1]) || peer.writes != 2 || len(peer.groups) != 2 || peer.groups[0] != 3 || peer.groups[1] != 2 {
				t.Fatal("teams did not alternate after the split", peer.groups, peer.writes, notices)
			}
			exec("UPDATE agents SET state='idle'")
			step()
			if len(peer.groups) != 3 || peer.groups[2] != 1 {
				t.Fatal("replayed the good prefix", peer.groups)
			}
			exec("UPDATE agents SET state='working'")
			result := submit(uiLead, "first", a...)
			if len(notices) != 2 || peer.writes != 3 || !strings.Contains(result, "Cannot reach this selector.") || !strings.Contains(result, a[1]) || !strings.Contains(result, a[2]) || !strings.Contains(result, `"passed_count":2`) {
				t.Fatal(result, notices, peer.writes)
			}
			peer.rejectKey = ""
			// One installed file, lost acknowledgement and disconnect before comparisons.
			peer.doc = []byte("owner edit between groups")
			submit(uiTeam, "lost", b...)
			peer.loseReply, peer.disconnectOnCheck = true, true
			step()
			if peer.writes != 4 || !strings.Contains(submit(uiTeam, "lost"), "queued") {
				t.Fatal("group did not wait", peer.writes)
			}
			svc = restart()
			peer.loseReply, peer.disconnectOnCheck, peer.offline, peer.fastReconnect = false, false, false, false
			exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			for range 3 {
				step()
			}
			if got := submit(uiTeam, "lost"); peer.writes != 4 || !strings.Contains(got, `"passed_count":2`) {
				t.Fatal("repeated group", got, peer.writes)
			}
			submit(uiLead, "unknown", strings.Repeat("a", 64), a[0])
			step()
			step()
			if result := submit(uiLead, "unknown"); !strings.Contains(result, "unavailable") || peer.writes != 5 {
				t.Fatal(result, peer.writes)
			}
			submit(uiTeam, "stop", b...)
			peer.during = func() {
				peer.during = nil
				exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiTeam, uiStart)
			}
			step()
			exec("DELETE FROM agent_stop_intents")
			svc = restart()
			step()
			if peer.writes != 5 || !strings.Contains(submit(uiTeam, "stop"), "stopped") {
				t.Fatal("stopped work resumed", peer.writes)
			}
			submit(uiTeam, "editor-stop", b...)
			peer.blockEditor = func(ctx context.Context, expires time.Time) {
				if time.Until(expires) < 5*time.Minute {
					t.Error("short import deadline")
				}
				exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiTeam, uiStart)
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
					t.Error("editor stayed open after stop")
				}
			}
			step()
			peer.blockEditor = nil
			exec("DELETE FROM agent_stop_intents")
			if peer.writes != 5 || !strings.Contains(submit(uiTeam, "editor-stop"), "stopped") {
				t.Fatal("did not cancel stopped editor")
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
			inv := &pb.RecordUiInventoryRequest{Cell: "web", Screens: []*pb.UiScreen{{SourcePath: "web/routes.ts", Route: "/", States: []string{"Home"}}}}
			page := call(uiLead, 913, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()[0].Key
			args := `{"list_id":"mixed","preview_id":"preview","states":[{"key":"` + a[0] + `","script":{"route":"/","selector":"button"}},{"key":"` + page + `","script":{"route":"/","instances":[{"key":"` + a[0] + `","selector":"button"}]}}]}`
			peer.discrepancy = false
			call(uiLead, 914, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: args}}})
			step()
			if got := submit(uiLead, "mixed"); peer.writes != 7 || !strings.Contains(got, `"passed_count":1`) {
				t.Fatal("master must finish first", got)
			}
			step()
			if got := submit(uiLead, "mixed"); peer.writes != 8 || !strings.Contains(got, `"passed_count":2`) {
				t.Fatal("page did not follow master", got)
			}
			// Adding the page carried the master. Checking the master again
			// must leave the page alone, even if the new check fails.
			current := sha256.Sum256(peer.doc)
			checks := func(master, screen bool) {
				t.Helper()
				var m, s bool
				err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM ui_item_proofs WHERE item_key=$1 AND checked AND visual_ok AND current_digest=$3),
 EXISTS(SELECT 1 FROM ui_item_proofs WHERE item_key=$2 AND checked AND visual_ok AND current_digest=$3)`, a[0], page, current[:]).Scan(&m, &s)
				})
				if err != nil || m != master || s != screen {
					t.Fatalf("master and screen passes: got %t %t, want %t %t: %v", m, s, master, screen, err)
				}
			}
			checks(true, true)
			recheck := fmt.Sprintf(`{"list_id":"master","states":[{"key":%q}]}`, a[0])
			call(uiLead, 920, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: recheck}}})
			step()
			checks(true, true)
			check := func(n int, key string) *pb.CallToolResponse {
				return call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: key}}})
			}
			peer.refusal = "The preview did not start."
			if r := check(921, a[0]); r.GetRefusal() == nil {
				t.Fatal(r)
			}
			peer.refusal = ""
			checks(false, true)
			// A new launch has its own evidence. Replaying the previous request
			// would require the same renderer receipt.
			exec("INSERT INTO previews VALUES ('integrated','running','p',$1,5001)", uiMachineID)
			exec("INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,superseded,failure_reason,sprint_id,source_commit) VALUES('integrated',$1,'/work','integrated-launch',false,0,NULL,'"+strings.Repeat("c", 40)+"')", uiLead)
			peer.missing = true
			if r := call(uiLead, 922, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: a[0], PreviewId: "integrated"}}}); r.GetCheckUiItem() == nil || r.GetCheckUiItem().VisualOk {
				t.Fatal(r)
			}
			peer.missing = false
			checks(false, true)
			if r := check(923, page); !strings.Contains(r.GetRefusal().GetSentence(), "master and a fresh instance") {
				t.Fatal("page check accepted a failed master", r)
			}
			// Model a crash at the checkpoint, after the check and its
			// evidence committed. The next worker must only fold the results.
			peer.comparator = strings.Repeat("a", 64)
			submit(uiTeam, "checkpoint", b...)
			plans := peer.plans
			var before []byte
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, "SELECT progress FROM ui_lists WHERE list_id='checkpoint'").Scan(&before)
			}); err != nil {
				t.Fatal(err)
			}
			step()
			if peer.plans != plans+1 || peer.reads != 0 {
				t.Fatal("expected a single runner plan and no drawing downloads for the group and its checks", peer.plans-plans, peer.reads)
			}
			compared := peer.compares
			exec("UPDATE ui_lists SET status='queued',progress=$1,call_id=id WHERE list_id='checkpoint'", before)
			svc = restart()
			step()
			if got := submit(uiTeam, "checkpoint"); peer.compares != compared || peer.writes != 9 || !strings.Contains(got, `"passed_count":2`) {
				t.Fatal("lost finished results", got, peer.writes, peer.compares, compared)
			}
			// The final check must still render the entire group and replay
			// the preview. The four identical comparisons need no runner call.
			replays, groups := peer.captures, len(peer.groups)
			final := `{"list_id":"final","preview_id":"preview","states":[{"key":"` + b[0] + `"},{"key":"` + b[1] + `"}]}`
			call(uiLead, 915, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: final}}})
			step()
			if peer.captures != replays+2 || len(peer.groups) != groups+1 || peer.groups[groups] != 2 || peer.compares != compared || !strings.Contains(notices[len(notices)-1], `"passed_count":2`) {
				t.Fatal("final group must render and replay every state", peer.groups, peer.captures-replays, peer.compares-compared)
			}
			peer.comparator = ""
			// Lose the entire connection after the file replacement, so the
			// original worker cannot even read the digest to confirm it.
			submit(uiTeam, "installed", b...)
			peer.dropAfterSave = true
			step()
			peer.dropAfterSave, peer.offline = false, false
			svc = restart()
			exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			step()
			var staged int
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE pending_save IS NOT NULL").Scan(&staged)
			}); err != nil || staged != 0 {
				t.Fatal("did not recover both installed states", staged, err)
			}
			for range 2 {
				step()
			}
			if got := submit(uiTeam, "installed"); peer.writes != 10 || !strings.Contains(got, `"passed_count":2`) {
				t.Fatal("redrew after disconnect", got, peer.writes)
			}
			submit(uiTeam, "foreign", a[0])
			step()
			if result := submit(uiTeam, "foreign"); peer.writes != 10 || !strings.Contains(result, `"failed_count":1`) {
				t.Fatal("cross-team capture", result)
			}
			// The editor can reach its render budget after saving all 32.
			// A restart then needs only the 12 missing checks.
			states := make([]string, 65)
			for i := range states {
				states[i] = fmt.Sprint("State", i)
			}
			keys := declare(uiTeam, states...)
			submit(uiTeam, "large", keys...)
			groups = len(peer.groups)
			peer.checkLimit = 20
			step()
			peer.checkLimit = 0
			svc = restart()
			for range 3 {
				step()
			}
			if got := submit(uiTeam, "large"); !slices.Equal(peer.groups[groups:], []int{32, 12, 32, 1}) || peer.writes != 13 || !strings.Contains(got, `"passed_count":65`) {
				t.Fatal("saved group after partial render", peer.groups[groups:], peer.writes, got)
			}
			var items []map[string]string
			for _, key := range keys {
				items = append(items, map[string]string{"key": key})
			}
			body, _ := json.Marshal(map[string]any{"list_id": "all", "states": items, "preview_id": "preview"})
			call(uiLead, 916, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: string(body)}}})
			groups = len(peer.groups)
			step()
			step()
			if !slices.Equal(peer.groups[groups:], []int{64, 1}) || !strings.Contains(notices[len(notices)-1], `"passed_count":65`) {
				t.Fatal("final groups", peer.groups[groups:], notices[len(notices)-1])
			}
			exec("UPDATE import_preview_launches SET source_commit='wrong' WHERE preview_id='preview'")
			submit(uiLead, "stale", a[1])
			step()
			if result := submit(uiLead, "stale"); peer.writes != 13 || !strings.Contains(result, "source commit") {
				t.Fatal("wrong preview revision", result)
			}
		})
	}
}

func TestUIComparisonReuse(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer})
			inventory := &pb.RecordUiInventoryRequest{Cell: "web", Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/button.ts", States: []string{"Normal"}}}}
			key := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inventory}}).GetRecordUiInventory().GetItems()[0].Key
			peer.comparator = strings.Repeat("a", 64)
			peer.discrepancy = true
			capture := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: key, PreviewId: "preview", Script: &pb.UiPageScript{Route: "/", Selector: "button"}}}}
			if r := call(uiLead, 2, capture); r.GetRefusal() != nil {
				t.Fatal(r)
			}
			check := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: key, PreviewId: "preview"}}}
			got := call(uiLead, 3, check).GetCheckUiItem()
			if len(got.GetEntries()) != 1 || peer.compares != 2 {
				t.Fatal(got, peer.compares)
			}
			hash := got.Entries[0].EvidenceHash
			decide := &pb.CallToolRequest{Tool: &pb.CallToolRequest_DecideUiRegion{DecideUiRegion: &pb.DecideUiRegionRequest{EvidenceHash: hash, Reason: "The label is shifted.", Verdict: pb.UiVerdict_UI_VERDICT_DEFECT}}}
			if r := call(uiLead, 4, decide); r.GetRefusal() != nil {
				t.Fatal(r)
			}
			got = call(uiLead, 5, check).GetCheckUiItem()
			if peer.compares != 2 || got.GetVisualOk() || len(got.GetEntries()) != 1 || got.Entries[0].EvidenceHash != hash || got.Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_DEFECT {
				t.Fatal("did not reuse rejection", got, peer.compares)
			}
			// A changed rendering requires a new drawing revision. A replay of
			// the same runner operation must return the same evidence.
			peer.doc = append(peer.doc, 1)
			peer.render = append(append([]byte{}, peer.picture...), 1)
			call(uiLead, 6, check)
			if peer.compares != 3 {
				t.Fatal("changed render", peer.compares)
			}
			peer.doc = append(peer.doc, 2)
			peer.render[len(peer.render)-1]++
			call(uiLead, 7, check)
			if peer.compares != 4 {
				t.Fatal("changed byte", peer.compares)
			}
			peer.comparator = strings.Repeat("b", 64)
			call(uiLead, 8, check)
			if peer.compares != 6 {
				t.Fatal("changed comparator", peer.compares)
			}
			peer.comparator = ""
			call(uiLead, 11, check)
			call(uiLead, 12, check)
			if peer.compares != 10 {
				t.Fatal("reused an unversioned comparison", peer.compares)
			}
			req := func(args string) *pb.CallToolRequest {
				return &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: args}}}
			}
			call(uiLead, 9, req(`{"list_id":"retry","states":[{"key":"`+key+`"}]}`))
			peer.dropOnStat = true
			if busy, e := svc.StepUILists(t.Context()); e != nil || !busy {
				t.Fatal("interrupted file read", e)
			}
			exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			peer.unavailable = true
			for i := range 3 {
				if busy, e := svc.StepUILists(t.Context()); e != nil || !busy {
					t.Fatal(i, e)
				}
				if busy, e := svc.StepUILists(t.Context()); e != nil || busy {
					t.Fatal("did not yield", i, e)
				}
				exec("UPDATE ui_lists SET ready_at=clock_timestamp()")
			}
			if answer := call(uiLead, 10, req(`{"list_id":"retry"}`)).GetOpenpencil().GetResultJson(); !strings.Contains(answer, "queued") {
				t.Fatalf("A disconnect consumed a check attempt: %s", answer)
			}
			peer.unavailable = false
			peer.discrepancy = false
			if busy, e := svc.StepUILists(t.Context()); e != nil || !busy {
				t.Fatal("check did not resume", e)
			}
			if answer := call(uiLead, 13, req(`{"list_id":"retry"}`)).GetOpenpencil().GetResultJson(); !strings.Contains(answer, `"passed_count":1`) {
				t.Fatal(answer)
			}
		})
	}
}

func TestOpenPencilReadsLeaveRoomForCaptures(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			_, peer, call, _ := uiFixture(t, backend == "PostgreSQL")
			peer.doc = []byte("original")
			register := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordDesign{RecordDesign: &pb.RecordDesignRequest{File: "design/example.fig", Commit: strings.Repeat("a", 40)}}}
			if r := call(uiLead, 1, register); r.GetRecordDesign() == nil {
				t.Fatal(r)
			}
			inventory := &pb.RecordUiInventoryRequest{Cell: "web", Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/Button.ts", States: []string{"A"}}}}
			items := call(uiLead, 2, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inventory}}).GetRecordUiInventory().GetItems()
			if len(items) != 1 {
				t.Fatal(items)
			}
			list := func(n int, args string) string {
				t.Helper()
				request := &pb.OpenPencilRequest{Operation: "call", Tool: "capture_ui_page", ArgumentsJson: args}
				return call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: request}}).GetOpenpencil().GetResultJson()
			}
			list(3, fmt.Sprintf(`{"list_id":"busy","preview_id":"preview","states":[{"key":"%s","script":{"route":"/","selector":"button"}}]}`, items[0].Key))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			entered, release := make(chan struct{}, 2), make(chan struct{})
			peer.pencil = func(ctx context.Context) {
				entered <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			done := make(chan error, 2)
			read := func(n int) {
				request := &pb.OpenPencilRequest{Operation: "call", Tool: "list_pages"}
				r, err := peer.sendTool(ctx, uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: request}})
				if err == nil && r.GetOpenpencil() == nil {
					err = fmt.Errorf("read failed: %v", r)
				}
				done <- err
			}
			go read(4)
			select {
			case <-entered:
			case err := <-done:
				t.Fatal(err)
			}
			second := make(chan struct{})
			peer.transfer = func() {
				peer.transfer = nil
				close(second)
			}
			go read(5)
			select {
			case <-second:
			case err := <-done:
				t.Fatal(err)
			}
			if ran, err := peer.service.StepUILists(ctx); !ran || err != nil {
				t.Fatal("capture could not start", err)
			}
			if got := list(6, `{"list_id":"busy"}`); !strings.Contains(got, `"passed_count":1`) || len(entered) != 0 {
				t.Errorf("capture with %d extra reads in the editor: %s", len(entered), got)
			}
			close(release)
			for range 2 {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestUIListDrawingChanges(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, _ := uiFixture(t, backend == "PostgreSQL")
			inv := &pb.RecordUiInventoryRequest{Cell: "web", Screens: []*pb.UiScreen{
				{SourcePath: "web/routes.ts", Route: "/?page=home#start", States: []string{"Home"}},
				{SourcePath: "web/routes.ts", Route: "/?page=receipt#next", States: []string{"Next"}},
			}}
			pages := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
			for i, p := range pages {
				capture := &pb.CaptureUiPageRequest{Key: p.Key, PreviewId: "preview", Script: &pb.UiPageScript{Route: p.Route}}
				if r := call(uiLead, 2+i, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: capture}}); r.GetCaptureUiPage() == nil {
					t.Fatal(r)
				}
			}
			edit := &pb.AddUiFlowRequest{ScreenKey: pages[0].Key, Links: []*pb.UiFlow{{LayerName: "menu", DestinationKey: pages[1].Key}}}
			if r := call(uiLead, 4, &pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: edit}}); r.GetAddUiFlow() == nil {
				t.Fatal(r)
			}
			list := func(n int, args string) string {
				r := call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: args}}})
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				return r.GetOpenpencil().GetResultJson()
			}
			list(5, fmt.Sprintf(`{"list_id":"saving","states":[{"key":%q},{"key":%q}]}`, pages[0].Key, pages[1].Key))
			peer.comparator = strings.Repeat("a", 64)
			for round := range 3 {
				// A different save lands during the first two browser waves. Restart
				// the worker to require a durable cursor and cache.
				svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer})
				peer.during = func() {
					if round < 2 {
						peer.doc = []byte(fmt.Sprintf("new revision %d", round))
					}
				}
				if busy, err := svc.StepUILists(t.Context()); !busy || err != nil {
					t.Fatal(round, busy, err)
				}
				result := list(6+round, `{"list_id":"saving"}`)
				if !strings.Contains(result, `"failed_count":0`) || round < 2 && !strings.Contains(result, `"queued"`) || round == 2 && !strings.Contains(result, `"passed_count":2`) {
					t.Fatal(round, result)
				}
				if round == 2 && !strings.Contains(result, `"address_only"`) {
					t.Fatal("lost the prepared-page result", result)
				}
				if peer.clicks != 1 || peer.compares != 2 {
					t.Fatal(round, peer.clicks, peer.compares)
				}
			}
			// A newly declared ordinary route invalidates the earlier
			// address-only success, even if the clicked page is unchanged.
			inv.Screens = append(inv.Screens, &pb.UiScreen{SourcePath: "web/routes.ts", Route: "/next", States: []string{"Other"}})
			if r := call(uiLead, 9, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}); r.GetRefusal() != nil {
				t.Fatal(r)
			}
			check := &pb.CheckUiItemRequest{Key: pages[0].Key}
			r := call(uiLead, 10, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: check}})
			if r.GetCheckUiItem() == nil || r.GetCheckUiItem().InteractionOk || peer.clicks != 2 {
				t.Fatal("reused a disallowed address-only match", r, peer.clicks)
			}

		})
	}
}

func TestUIListDuringFlowSave(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, _ := uiFixture(t, backend == "PostgreSQL")
			inv := &pb.RecordUiInventoryRequest{Cell: "web", Screens: []*pb.UiScreen{
				{SourcePath: "web/routes.ts", Route: "/", States: []string{"Home"}},
				{SourcePath: "web/routes.ts", Route: "/next", States: []string{"Next"}},
			}}
			pages := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
			for i, p := range pages {
				capture := &pb.CaptureUiPageRequest{Key: p.Key, PreviewId: "preview", Script: &pb.UiPageScript{Route: p.Route}}
				if r := call(uiLead, 2+i, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: capture}}); r.GetCaptureUiPage() == nil {
					t.Fatal(r)
				}
			}
			list := func(n int, args string) string {
				r := call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: args}}})
				return r.GetOpenpencil().GetResultJson()
			}
			step := func() {
				t.Helper()
				if busy, err := peer.service.StepUILists(t.Context()); !busy || err != nil {
					t.Fatal(busy, err)
				}
			}
			save := func(n int, edit *pb.UiFlow) {
				flow := &pb.AddUiFlowRequest{ScreenKey: pages[0].Key, Links: []*pb.UiFlow{edit}}
				r, err := peer.sendTool(t.Context(), uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: flow}})
				if err != nil || r.GetAddUiFlow() == nil {
					t.Error("flow failed", r, err)
				}
			}
			rendered := sha256.Sum256(peer.doc)
			list(4, fmt.Sprintf(`{"list_id":"other","states":[{"key":%q}]}`, pages[1].Key))
			peer.onCompare = func() {
				save(5, &pb.UiFlow{LayerName: "menu", DestinationKey: pages[1].Key})
			}
			step()
			if got := list(6, `{"list_id":"other"}`); !strings.Contains(got, `"passed_count":1`) || peer.compares != 1 || peer.writes != 3 {
				t.Fatal("unchanged destination did not finish in one turn", got, peer.compares, peer.writes)
			}
			current := sha256.Sum256(peer.doc)
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var valid bool
				if err := tx.QueryRow(ctx, "SELECT checked AND checked_digest=$2 AND current_digest=$3 FROM ui_item_proofs WHERE item_key=$1", pages[1].Key, rendered[:], current[:]).Scan(&valid); err != nil {
					return err
				}
				if !valid || current == rendered {
					t.Error("lost the distinction between the rendered and saved drawing")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			list(7, fmt.Sprintf(`{"list_id":"source","states":[{"key":%q}]}`, pages[0].Key))
			peer.onCompare = func() {
				save(8, &pb.UiFlow{LayerName: "menu", Remove: true})
			}
			step()
			if got := list(9, `{"list_id":"source"}`); !strings.Contains(got, `"queued"`) || peer.compares != 2 || peer.writes != 4 {
				t.Fatal("changed source kept its verdict", got, peer.compares, peer.writes)
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var checked bool
				if err := tx.QueryRow(ctx, "SELECT checked FROM ui_items WHERE item_key=$1", pages[0].Key).Scan(&checked); err != nil {
					return err
				}
				if checked {
					t.Error("stored a stale verdict")
				}
				saved := sha256.Sum256(peer.doc)
				var carried bool
				if err := tx.QueryRow(ctx, "SELECT checked AND checked_digest=$2 AND current_digest=$3 FROM ui_item_proofs WHERE item_key=$1", pages[1].Key, rendered[:], saved[:]).Scan(&carried); err != nil || !carried {
					t.Fatal("removing the link lost the destination's check", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			peer.onCompare = nil
			step()
			if got := list(10, `{"list_id":"source"}`); !strings.Contains(got, `"passed_count":1`) || peer.compares != 3 {
				t.Fatal("did not recheck the source", got, peer.compares)
			}
		})
	}
}
