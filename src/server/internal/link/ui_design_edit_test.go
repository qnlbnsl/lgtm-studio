package link_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A design edit reaches the file without a proof from the import. Only the pages that it changed, and
// the pages that open them, may lose a completed check.
func TestUIChecksAcrossDesignEdits(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, _ := uiFixture(t, backend == "PostgreSQL")
			peer.extraPages, peer.edited = 3, map[string]int{}
			inv := &pb.RecordUiInventoryRequest{Cell: "web"}
			for _, route := range []string{"/", "/next", "/p0", "/p1", "/p2"} {
				inv.Screens = append(inv.Screens, &pb.UiScreen{SourcePath: "web/routes.ts", Route: route, States: []string{"Ready"}})
			}
			keys := map[string]string{}
			n := 0
			send := func(req *pb.CallToolRequest) *pb.CallToolResponse {
				t.Helper()
				n++
				r := call(uiLead, n, req)
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				return r
			}
			check := func(route string) {
				t.Helper()
				r := send(&pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: keys[route]}}})
				if c := r.GetCheckUiItem(); !c.GetPlacementOk() || !c.GetInteractionOk() || !c.GetVisualOk() {
					t.Fatal(route, r)
				}
			}
			passed := func(want ...string) {
				t.Helper()
				var got []string
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					rows, err := tx.Query(ctx, "SELECT route FROM ui_item_proofs WHERE checked AND placement_ok AND interaction_ok AND visual_ok AND current_digest=(SELECT digest FROM ui_drawing_heads) ORDER BY route")
					if err != nil {
						return err
					}
					got, err = pgx.CollectRows(rows, pgx.RowTo[string])
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if len(got) != len(want) {
					t.Fatalf("Pages with a check are %q, want %q.", got, want)
				}
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("Pages with a check are %q, want %q.", got, want)
					}
				}
			}
			for _, item := range send(&pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().Items {
				keys[item.Route] = item.Key
				send(&pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: item.Key, PreviewId: "preview", Script: &pb.UiPageScript{Route: item.Route}}}})
			}
			for _, route := range []string{"/", "/next", "/p0", "/p1", "/p2"} {
				check(route)
			}
			passed("/", "/next", "/p0", "/p1", "/p2")

			// Another team sets a link after the edit. Its page is checked again, as is the edited one.
			peer.doc, peer.edited["9:1"] = []byte("edited once"), 1
			send(&pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: &pb.AddUiFlowRequest{ScreenKey: keys["/"], Links: []*pb.UiFlow{{LayerName: "menu", DestinationKey: keys["/next"]}}}}})
			passed("/next", "/p0", "/p2")
			if peer.proves != 1 {
				t.Fatalf("Compared the drawing %d times, want once.", peer.proves)
			}

			// A check by another team keeps the others too, and the edited page stays open.
			check("/")
			peer.doc, peer.edited["9:0"] = []byte("edited twice"), 1
			check("/p2")
			passed("/", "/next", "/p2")

			// A page loses its check when an edit changes the page that its link opens.
			peer.doc, peer.edited["1:4"] = []byte("edited a third time"), 1
			check("/p0")
			passed("/p0", "/p2")

			// The same bytes as in an earlier version never revive a check that an edit removed.
			peer.doc, peer.edited["1:4"] = []byte("edited twice"), 0
			check("/p1")
			passed("/p0", "/p1", "/p2")

			// A comparison that the editor refuses leaves no evidence, and the work goes on.
			peer.doc, peer.refuseProof = []byte("edited a fourth time"), true
			check("/p0")
			passed("/p0")
		})
	}
}

// A file that cannot be read says nothing about the drawing, so it must not cost a page its check.
func TestUIChecksAcrossFailedReads(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			inv := &pb.RecordUiInventoryRequest{Cell: "web"}
			for _, route := range []string{"/", "/next"} {
				inv.Screens = append(inv.Screens, &pb.UiScreen{SourcePath: "web/routes.ts", Route: route, States: []string{"Ready"}})
			}
			items := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
			check := func(key string) *pb.CallToolRequest {
				return &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: key}}}
			}
			for i, item := range items {
				call(uiLead, 10+i, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: item.Key, PreviewId: "preview", Script: &pb.UiPageScript{Route: item.Route}}}})
			}
			for i, item := range items {
				if r := call(uiLead, 20+i, check(item.Key)); !r.GetCheckUiItem().GetVisualOk() {
					t.Fatal(r)
				}
			}
			kept := func(step string, want bool) {
				t.Helper()
				var got bool
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, "SELECT checked AND current_digest IS NOT NULL FROM ui_item_proofs WHERE item_key=$1", items[0].Key).Scan(&got)
				}); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Fatalf("After %s the other page has a check: %t, want %t.", step, got, want)
				}
			}
			peer.dropOnStat = true
			if r, err := peer.sendTool(t.Context(), uiLead, 30, check(items[1].Key)); err == nil {
				t.Fatal("checked without the file", r)
			}
			kept("a lost connection", true)

			list := &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: `{"list_id":"lost","states":[{"key":"` + items[1].Key + `"}]}`}}}
			if r := call(uiLead, 31, list); r.GetRefusal() != nil {
				t.Fatal(r)
			}
			peer.dropOnStat = true
			if busy, err := peer.service.StepUILists(t.Context()); err != nil || !busy {
				t.Fatal("interrupted file read", err)
			}
			if peer.dropOnStat {
				t.Fatal("the list read no file")
			}
			kept("a lost connection of a list", true)
			exec("DELETE FROM ui_lists")

			// A drawing that is gone holds no page that a check could describe.
			peer.doc = nil
			call(uiLead, 32, check(items[1].Key))
			kept("the loss of the drawing", false)
		})
	}
}
