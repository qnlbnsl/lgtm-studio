package link_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func flowPages(t *testing.T, peer *uiPeer, call uiCall, extra int) map[string]string {
	t.Helper()
	peer.extraPages = extra
	inv := &pb.RecordUiInventoryRequest{Cell: "web"}
	routes := []string{"/", "/next"}
	for i := range extra {
		routes = append(routes, fmt.Sprintf("/p%d", i))
	}
	for _, route := range routes {
		inv.Screens = append(inv.Screens, &pb.UiScreen{SourcePath: "web/routes.ts", Route: route, States: []string{"Ready"}})
	}
	pages := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
	if len(pages) != len(routes) {
		t.Fatal(pages)
	}
	keys := map[string]string{}
	for i, p := range pages {
		keys[p.Route] = p.Key
		if r := call(uiLead, 1000+i, flowCapture(p.Key, p.Route)); r.GetCaptureUiPage() == nil {
			t.Fatal(r)
		}
	}
	return keys
}

func flowCapture(key, route string) *pb.CallToolRequest {
	capture := &pb.CaptureUiPageRequest{Key: key, PreviewId: "preview", Script: &pb.UiPageScript{Route: route}}
	return &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: capture}}
}

func menuFlow(keys map[string]string) *pb.CallToolRequest {
	edit := &pb.AddUiFlowRequest{ScreenKey: keys["/"], Links: []*pb.UiFlow{{LayerName: "menu", DestinationKey: keys["/next"]}}}
	return &pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: edit}}
}

func TestUIFlowLostReceipt(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			keys := flowPages(t, peer, call, 1)
			lose := func(n int, route string) *pb.CallToolRequest {
				req := menuFlow(keys)
				req.GetAddUiFlow().Links[0].DestinationKey = keys[route]
				peer.dropAfterSave = true
				writes := peer.writes
				r := call(uiLead, n, req)
				peer.dropAfterSave, peer.offline = false, false
				if r.GetAddUiFlow() != nil || peer.writes != writes+1 {
					t.Fatal("expected an unconfirmed write", r)
				}
				return req
			}
			lose(10, "/next")
			exec("INSERT INTO previews VALUES ('failed','failed','p',$1,5002)", uiMachineID)
			exec("INSERT INTO import_preview_launches VALUES ('failed',$1,'/work','bad',false,1,NULL,'"+strings.Repeat("c", 40)+"')", uiLead)
			if r := call(uiLead, 10, menuFlow(keys)); r.GetAddUiFlow() == nil || peer.writes != 4 {
				t.Error("installed links reported as refused or rewritten", r)
			}
			exec("UPDATE import_preview_launches SET superseded=true WHERE preview_id='failed'")
			if r := call(uiLead, 11, menuFlow(keys)); r.GetAddUiFlow() == nil {
				t.Error("blocked later save", r)
			}
			if r := call(uiLead, 12, flowCapture(keys["/next"], "/next")); r.GetCaptureUiPage() == nil {
				t.Fatal("blocked later capture", r)
			}

			// A refusal recorded before recovery must not poison the drawing.
			req := lose(13, "/next")
			hash, err := link.ToolRequestHash(req)
			if err != nil {
				t.Fatal(err)
			}
			refusal, _ := proto.Marshal(&pb.CallToolResponse{Result: &pb.CallToolResponse_Refusal{Refusal: &pb.ToolRefusal{Sentence: "Unavailable."}}})
			exec("INSERT INTO tool_call_receipts VALUES ($1,$2,$3,$4,$5)", uiLead, uiStart, req.CallId, hash, refusal)
			if r := call(uiLead, 14, flowCapture(keys["/next"], "/next")); r.GetCaptureUiPage() == nil {
				t.Error("existing receipt blocked capture", r)
			}
			if r := call(uiLead, 13, menuFlow(keys)); r.GetAddUiFlow() == nil {
				t.Error("wrong receipt after recovery", r)
			}
			// A vanished destination makes the installed link impossible
			// to restore. The next capture must still commit.
			lose(15, "/p0")
			exec("DELETE FROM ui_items WHERE item_key=$1", keys["/p0"])
			if r := call(uiLead, 16, flowCapture(keys["/next"], "/next")); r.GetCaptureUiPage() == nil {
				t.Fatal("missing destination blocked capture", r)
			}
			// A damaged record for another screen cannot block unrelated work.
			exec("UPDATE ui_items SET pending_save=$1 WHERE item_key=$2", []byte("{"), keys["/next"])
			if r := call(uiLead, 17, menuFlow(keys)); r.GetAddUiFlow() == nil {
				t.Error("damaged record blocked save", r)
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var n int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE item_key=$1 AND pending_save IS NOT NULL", keys["/"]).Scan(&n); err != nil {
					return err
				}
				if n != 0 {
					t.Error("pending flow was not cleared")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUIListDuringFlowStream(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			_, peer, call, _ := uiFixture(t, backend == "PostgreSQL")
			const pages = 15
			keys := flowPages(t, peer, call, pages)
			var states []string
			for i := range pages {
				states = append(states, fmt.Sprintf(`{"key":%q}`, keys[fmt.Sprintf("/p%d", i)]))
			}
			list := func(n int, args string) string {
				op := &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: args}
				r := call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: op}})
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				return r.GetOpenpencil().GetResultJson()
			}
			list(40, `{"list_id":"stream","states":[`+strings.Join(states, ",")+`]}`)
			var rounds atomic.Int32
			start, entered, stop := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			// Start the stream when comparison starts, so we count only rounds
			// during this list turn. Keep at least one save waiting for the file.
			peer.onCompare = func() {
				once.Do(func() {
					close(start)
					select {
					case <-entered:
					case <-time.After(5 * time.Second):
						t.Error("no save could enter during the comparison")
					}
				})
			}
			peer.onEdit = func() {
				if rounds.Add(1) == 1 {
					close(entered)
				}
				time.Sleep(150 * time.Millisecond)
			}
			var wg sync.WaitGroup
			for a := range 3 {
				wg.Go(func() {
					select {
					case <-start:
					case <-stop:
						return
					}
					for n := 0; ; n++ {
						select {
						case <-stop:
							return
						default:
						}
						r, e := peer.sendTool(t.Context(), uiLead, 100000*(a+1)+n, menuFlow(keys))
						if e != nil || r.GetAddUiFlow() == nil {
							t.Error(r, e)
							return
						}
					}
				})
			}
			busy, err := peer.service.StepUILists(t.Context())
			close(stop)
			count := rounds.Load()
			wg.Wait()
			result := list(41, `{"list_id":"stream"}`)
			t.Logf("%d pages finished with %d link rounds started", pages, count)
			if !busy || err != nil || !strings.Contains(result, `"passed_count":15`) || count < 1 || count > 2 {
				t.Fatalf("15 pages took %d save rounds, busy=%v, err=%v, list=%.200s", count, busy, err, result)
			}
		})
	}
}
