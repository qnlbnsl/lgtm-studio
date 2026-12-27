package graph

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// renamedIn returns a copy of a scan in which every mention of one path names another.
func renamedIn(t *testing.T, scan *linkv1.ArchitectureScan, from, to string) *linkv1.ArchitectureScan {
	t.Helper()
	data, err := protojson.Marshal(scan)
	if err != nil {
		t.Fatal(err)
	}
	out := &linkv1.ArchitectureScan{}
	if err := protojson.Unmarshal([]byte(strings.ReplaceAll(string(data), `"`+from+`"`, `"`+to+`"`)), out); err != nil {
		t.Fatal(err)
	}
	return out
}

// signedShop is the shop's scan with a signature for each file, as the runner's scan gives one.
func signedShop() *linkv1.ArchitectureScan {
	scan := shopScan()
	for _, f := range scan.Files {
		f.Signature = "offers " + f.GetPath()
	}
	// A second route of the handler of GET /orders, for the tie of two routes with one handler.
	scan.Endpoints = append(scan.Endpoints, &linkv1.ArchitectureScanEndpoint{Id: "http GET /orders/all", Kind: epHTTP, Method: "GET",
		Address: "/orders/all", Path: "server/orders/handler.go", Line: 42, Symbol: "ListOrders", Process: "server"})
	return scan
}

func fileOf(scan *linkv1.ArchitectureScan, path string) *linkv1.ArchitectureScanFile {
	for _, f := range scan.Files {
		if f.GetPath() == path {
			return f
		}
	}
	return nil
}

// TestEditedRenamesAndMovedRoutesKeepTheirDescriptions covers the rules that carry a description
// to a file or a route with a new identifier, and the ties and strangers that take nothing.
func TestEditedRenamesAndMovedRoutesKeepTheirDescriptions(t *testing.T) {
	t.Parallel()
	before := signedShop()
	g := buildShop(t, before, nil)
	pending, _ := g.PendingDescriptions(1<<20, nil)
	var saved []Description
	for _, p := range pending {
		target, _ := g.DescriptionTarget(p.Item)
		saved = append(saved, Description{Item: target.Item, Fingerprint: target.Fingerprint, Signature: target.Signature,
			Label: "Part " + target.Item, Summary: "Described as " + target.Item, Technical: "Technically " + target.Item})
	}

	after := signedShop()
	// A rename inside one package with an edit: the content changes and the signature stays.
	after = renamedIn(t, after, "server/orders/store.go", "server/orders/storage.go")
	fileOf(after, "server/orders/storage.go").Hash = "edited storage"
	// A move to another folder with an edit: the package, so the signature, changes too.
	after = renamedIn(t, after, "server/legacy/old_orders.go", "server/archive/old_orders.go")
	moved := fileOf(after, "server/archive/old_orders.go")
	moved.Hash, moved.Signature = "edited archive", "offers the archive"
	// A tie: the cart screen is gone and two new screens offer what it offered.
	after = renamedIn(t, after, "web/src/screens/cart.tsx", "web/src/screens/basket.tsx")
	basket := fileOf(after, "web/src/screens/basket.tsx")
	basket.Hash = "basket"
	trolley := &linkv1.ArchitectureScanFile{Path: "web/src/screens/trolley.tsx", Category: catCode, Language: "tsx", Process: "web", Lines: 40,
		Hash: "trolley", Signature: basket.GetSignature(), Symbols: basket.GetSymbols()}
	after.Files = append(after.Files, trolley)
	// A stranger: the huge file is gone, and a new file of the same folder offers something else.
	after = renamedIn(t, after, "orphan/huge.go", "orphan/tiny.go")
	tiny := fileOf(after, "orphan/tiny.go")
	tiny.Hash, tiny.Signature = "tiny", "offers Little"
	tiny.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("Little", "function", 1, 5, true, "")}
	// A stranger that offers nothing: the signature of a file without exports, comment or routes
	// is the package's alone, so it tells nothing apart.
	util := fileOf(after, "orphan/util.go")
	util.Hash, util.Signature = "util edited", "the orphan package"
	saved = append(saved, Description{Item: "f:orphan/gone.go", Fingerprint: "gone", Signature: "the orphan package", Label: "Gone part", Summary: "Described as gone"})
	after = renamedIn(t, after, "orphan/util.go", "orphan/misc.go")
	// The handler of GET /health answers at a new address.
	after = renamedIn(t, after, "/health", "/healthz")
	after = renamedIn(t, after, "http GET /health", "http GET /healthz")
	// The handler of GET /orders and GET /orders/all answers both at new addresses: a tie.
	for _, ep := range after.Endpoints {
		if ep.GetSymbol() == "ListOrders" {
			ep.Address = "/v2" + ep.GetAddress()
			ep.Id = "http GET " + ep.GetAddress()
		}
	}

	g, err := Build(Input{ID: "g2", RepositoryID: "r", CreatedAt: time.Unix(0, 0), Scan: after, Previous: before, Plan: shopPlan(),
		AgentReviewed: true, Descriptions: saved})
	if err != nil {
		t.Fatal(err)
	}
	carried := map[string]Description{}
	for _, d := range g.PlanDescriptions() {
		carried[d.Item] = d
	}
	follows := func(item, from string) {
		t.Helper()
		at := g.resolve(item)
		if at < 0 {
			t.Fatalf("%s is not drawn", item)
		}
		if got := g.n[at].summary; got != "Described as "+from {
			t.Errorf("%s carries %q, want the description of %s", item, got, from)
		}
		if got := g.technical[at]; got != "Technically "+from {
			t.Errorf("%s carries the technical sentence %q, want the one of %s", item, got, from)
		}
		if g.described[at] != describedReview {
			t.Errorf("%s changed on the way, yet its description is not marked for a new look", item)
		}
		if d, ok := carried[item]; !ok || !d.Review || d.Summary != "Described as "+from {
			t.Errorf("the description of %s is not saved under its new identifier with its mark: %+v", item, d)
		}
	}
	follows("f:server/orders/storage.go", "f:server/orders/store.go")
	follows("f:server/archive/old_orders.go", "f:server/legacy/old_orders.go")
	follows("e:http GET /healthz", "e:http GET /health")
	for _, item := range []string{"f:web/src/screens/basket.tsx", "f:web/src/screens/trolley.tsx", "f:orphan/tiny.go", "f:orphan/misc.go",
		"e:http GET /v2/orders", "e:http GET /v2/orders/all"} {
		at := g.resolve(item)
		if at < 0 {
			t.Fatalf("%s is not drawn", item)
		}
		if strings.HasPrefix(g.n[at].summary, "Described as") || g.described[at] != describedNone {
			t.Errorf("%s took a description that is not its own: %q", item, g.n[at].summary)
		}
		if _, ok := carried[item]; ok {
			t.Errorf("a description was saved for %s", item)
		}
	}

	// The next build reads the carried descriptions as the item's own, and keeps the mark.
	g, err = Build(Input{ID: "g3", RepositoryID: "r", CreatedAt: time.Unix(0, 0), Scan: after, Previous: after, Plan: shopPlan(),
		AgentReviewed: true, Descriptions: append(g.PlanDescriptions(), saved...)})
	if err != nil {
		t.Fatal(err)
	}
	if at := g.resolve("f:server/orders/storage.go"); g.described[at] != describedReview || g.n[at].summary != "Described as f:server/orders/store.go" {
		t.Errorf("the carried description lost its mark on the next build: %d %q", g.described[at], g.n[at].summary)
	}
}

// TestASameContentMoveStaysCurrent keeps the older rule: a file that moved without an edit takes
// its description as current, and needs no previous scan.
func TestASameContentMoveStaysCurrent(t *testing.T) {
	t.Parallel()
	before := signedShop()
	g := buildShop(t, before, nil)
	target, _ := g.DescriptionTarget("server/orders/store.go")
	saved := []Description{{Item: target.Item, Fingerprint: target.Fingerprint, Signature: target.Signature, Label: "Order rows", Summary: "Keeps the orders for later."}}
	after := renamedIn(t, before, "server/orders/store.go", "server/orders/rows.go")
	g = buildShop(t, after, saved)
	at := g.resolve("server/orders/rows.go")
	if g.described[at] != describedYes || g.n[at].summary != "Keeps the orders for later." {
		t.Fatalf("a moved file with the same content does not keep a current description: %d %q", g.described[at], g.n[at].summary)
	}
}
