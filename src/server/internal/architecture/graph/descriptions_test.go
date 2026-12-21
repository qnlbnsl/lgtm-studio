package graph

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func buildShop(t *testing.T, scan *linkv1.ArchitectureScan, descriptions []Description) *Graph {
	t.Helper()
	g, err := Build(Input{ID: "g", RepositoryID: "r", CreatedAt: time.Unix(0, 0), Scan: scan, Plan: shopPlan(), AgentReviewed: true, Descriptions: descriptions})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// describeAll writes a description for every pending item of a graph, as an agent would.
func describeAll(g *Graph) []Description {
	pending, _ := g.PendingDescriptions(1 << 20)
	var out []Description
	for _, p := range pending {
		target, _ := g.DescriptionTarget(p.Item)
		out = append(out, Description{Item: target.Item, Fingerprint: target.Fingerprint, Signature: target.Signature,
			Label: "Shop part " + strings.Repeat("x", len(out)%5), Summary: "Keeps the shop running for every buyer today."})
	}
	return out
}

// TestDescriptionsProgressAndReuse covers the required items, the progress, the reuse across a
// rebuild, an edit inside a body, a changed interface, a moved file and a deleted file.
func TestDescriptionsProgressAndReuse(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	g := buildShop(t, scan, nil)
	done, required, review := g.DescriptionProgress()
	// The plan describes one file well enough, and that description counts until a saved one replaces it.
	if fromPlan := g.PlanDescriptions(); len(fromPlan) != 1 || done != 1 || required < 2 || review != 0 {
		t.Fatalf("a graph without saved descriptions has %d of %d done, %d to review, %v from the plan", done, required, review, fromPlan)
	}
	if g.Info().GetDescriptionsRequired() != uint32(required) || g.Info().GetDescriptionsDone() != 1 {
		t.Fatalf("the info counts %v", g.Info())
	}
	pending, total := g.PendingDescriptions(5)
	if len(pending) != 5 || total != required-done {
		t.Fatalf("pending lists %d of %d, want 5 of %d", len(pending), total, required)
	}
	for _, p := range pending {
		if strings.Contains(p.Path, "_test.go") || strings.Contains(p.Path, "/gen/") || p.Path == "web/public/logo.png" {
			t.Errorf("%s needs no description, yet it is pending", p.Path)
		}
		if len(p.Facts) == 0 {
			t.Errorf("%s is pending without facts", p.Item)
		}
	}
	// The server saves the plan's counted descriptions with their fingerprints, and the agent describes the rest.
	saved := append(append([]Description{}, g.PlanDescriptions()...), describeAll(g)...)
	g = buildShop(t, scan, saved)
	if done, required, _ := g.DescriptionProgress(); done != required {
		t.Fatalf("every item was described, yet %d of %d count", done, required)
	}
	if got := g.n[g.resolve("server/orders/store.go")]; got.by != byAgent || !strings.HasPrefix(got.label, "Shop part") {
		t.Fatalf("the description did not reach the card: %+v", got)
	}

	// An edit inside a body keeps the description. A changed interface asks for a new look. A
	// moved file keeps its description. A deleted file drops out of the count.
	next := shopScan()
	var kept []*linkv1.ArchitectureScanFile
	for _, f := range next.Files {
		switch f.GetPath() {
		case "server/orders/store.go":
			f.Hash, f.Signature = "edited-body", ""
			f.Signature = "" // no signature: the hash decides, see below
		case "server/orders/handler.go":
			f.Hash, f.Signature = "new-content", "new-exports"
		case "web/src/screens/cart.tsx":
			f.Path = "web/src/screens/basket.tsx"
		case "server/catalog/item01.go":
			continue
		}
		kept = append(kept, f)
	}
	next.Files = kept
	// A signature that stays the same lets an edited file keep its description.
	for _, d := range saved {
		if d.Item == "f:server/orders/store.go" {
			for _, f := range next.Files {
				if f.GetPath() == "server/orders/store.go" {
					f.Signature = d.Signature
				}
			}
		}
	}
	g = buildShop(t, next, saved)
	state := func(path string) uint8 { return g.described[g.resolve(path)] }
	if state("server/orders/store.go") != describedYes {
		t.Error("an edit inside a body dropped the description")
	}
	if state("server/orders/handler.go") != describedReview {
		t.Error("a changed interface did not ask for a new look")
	}
	// The details of the item tell the person that its description predates the change.
	outdated := func(path string) bool {
		item, err := g.Item("f:" + path)
		if err != nil {
			t.Fatal(err)
		}
		return item.GetDescriptionOutdated()
	}
	if !outdated("server/orders/handler.go") || outdated("server/orders/store.go") {
		t.Error("the details do not tell an outdated description from a current one")
	}
	if state("web/src/screens/basket.tsx") != describedYes || !strings.HasPrefix(g.n[g.resolve("web/src/screens/basket.tsx")].label, "Shop part") {
		t.Error("a moved file lost its description")
	}
	if g.resolve("server/catalog/item01.go") >= 0 {
		t.Fatal("the deleted file is still drawn")
	}
	_, required2, review := g.DescriptionProgress()
	if required2 != required-1 || review == 0 {
		t.Errorf("after the refresh %d items need a description (want %d) and %d need a new look", required2, required-1, review)
	}
	gaps := map[string]bool{}
	for _, gap := range g.Info().GetCoverage().GetGaps() {
		gaps[gap.GetKind()] = true
	}
	if !gaps["description_review"] {
		t.Error("the gap description_review is missing")
	}
}

// TestDescriptionsNotRequiredWithoutAgent keeps a folder map honest: it needs no descriptions and
// reports no description gap, because the analysis that would write them did not run.
func TestDescriptionsNotRequiredWithoutAgent(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{ID: "g", Scan: shopScan()})
	if err != nil {
		t.Fatal(err)
	}
	if g.Info().GetDescriptionsRequired() != 0 {
		t.Fatal("a folder map counts descriptions")
	}
}

// TestCheckDescription refuses names and sentences that only repeat what the scan knows.
func TestCheckDescription(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	target, ok := g.DescriptionTarget("server/orders/store.go")
	if !ok || !target.Required || target.Kind != "file" {
		t.Fatalf("the target is %+v, %t", target, ok)
	}
	if _, ok := g.DescriptionTarget("server/orders/handler_test.go"); !ok {
		t.Fatal("a test file cannot be described at all")
	}
	if test, _ := g.DescriptionTarget("server/orders/handler_test.go"); test.Required {
		t.Error("a test file is required")
	}
	for _, tc := range []struct{ label, summary, want string }{
		{"Order store", "Saves each new order and reads the list back for the order screen.", ""},
		{"store.go", "Saves each new order and reads the list back for the order screen.", "file name"},
		{"Store", "Saves each new order and reads the list back for the order screen.", "file name"},
		{"insertOrder", "Saves each new order and reads the list back for the order screen.", "identifier"},
		{"Order store", "Defines InsertOrder and SelectOrders.", "too short"},
		{"Order store", "This file defines the InsertOrder and SelectOrders functions.", "restates"},
		{"Order store", "Code for server/orders/store.go in the server.", "path"},
		{"", "Saves each new order and reads the list back.", "empty"},
		{"Order store", "Order store", "too short"},
	} {
		got := CheckDescription(target, tc.label, tc.summary)
		if (tc.want == "") != (got == "") || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%q / %q: got %q, want a refusal with %q", tc.label, tc.summary, got, tc.want)
		}
	}
}
