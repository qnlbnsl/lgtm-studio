package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestEverythingBehindAScreenKeepsEveryRequestAheadOfASharedLibrary checks the items behind a
// screen, as Floorplan's board of a screen shows them. The orders screen makes two requests, draws
// a form component that is not on the walkthrough's path, and imports a library of 60 components
// through one file. Both requests, the code that answers each, the data where they end and the
// form are behind the screen, and the library is one item instead of 60.
func TestEverythingBehindAScreenKeepsEveryRequestAheadOfASharedLibrary(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	var orders *linkv1.ArchitectureScanFile
	for _, f := range scan.Files {
		if f.GetPath() == "web/src/screens/orders.tsx" {
			orders = f
		}
	}
	// The library comes first among the imports, as a barrel file often does.
	barrel := scanFile("web/src/ui/index.ts", catCode, "typescript", "web", 70)
	for i := 1; i <= 60; i++ {
		path := fmt.Sprintf("web/src/ui/part%02d.tsx", i)
		scan.Files = append(scan.Files, scanFile(path, catCode, "tsx", "web", 20))
		barrel.Imports = append(barrel.Imports, scanImport(fmt.Sprintf("./part%02d", i), uint32(i), path))
	}
	form := scanFile("web/src/components/order-form.tsx", catCode, "tsx", "web", 30)
	form.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("OrderForm", "component", 3, 28, true, "The form of a new order.")}
	scan.Files = append(scan.Files, barrel, form)
	orders.Imports = append([]*linkv1.ArchitectureScanImport{scanImport("../ui", 1, "web/src/ui/index.ts")}, orders.Imports...)
	orders.Imports = append(orders.Imports, scanImport("../components/order-form", 4, "web/src/components/order-form.tsx"))

	g, err := Build(Input{Scan: scan, Plan: shopPlan()})
	if err != nil {
		t.Fatal(err)
	}
	var behind, walk []string
	for _, screen := range g.Summary().GetScreens() {
		if screen.GetPath() != "web/src/screens/orders.tsx" {
			continue
		}
		behind = screen.GetBehind()
		for _, step := range screen.GetWalkthrough().GetSteps() {
			walk = append(walk, step.GetItemId())
		}
	}
	t.Logf("walk: %v", walk)
	t.Logf("behind: %v", behind)
	if len(behind) == 0 || len(behind) > screenBehind {
		t.Fatalf("The orders screen lists %d items behind it.", len(behind))
	}
	for _, want := range []string{
		// Both requests as their endpoints, the code that answers them, and the data. The walk moves
		// between files, so the code is the file that holds each handler.
		"e:http POST /orders", "e:http GET /orders", "f:server/orders/handler.go", "f:server/orders/store.go", "t:table orders",
		// The form is off the walkthrough's path, and the library is one item.
		"f:web/src/components/order-form.tsx", "f:web/src/ui/index.ts",
	} {
		if !slices.Contains(behind, want) {
			t.Errorf("%s is not behind the orders screen.", want)
		}
	}
	if slices.Contains(walk, "f:web/src/components/order-form.tsx") {
		t.Errorf("The form is on the walkthrough, so the test proves nothing about items off its path.")
	}
	for _, id := range behind {
		if strings.HasPrefix(id, "f:web/src/ui/part") {
			t.Fatalf("A part of the library crowds the screen: %s.", id)
		}
	}
	// Each request comes before the file that answers it.
	if slices.Index(behind, "e:http POST /orders") > slices.Index(behind, "f:server/orders/handler.go") {
		t.Errorf("The request does not come before its handler: %v", behind)
	}
}

// TestAScreenWithoutARequestStillListsItsComponents checks a static screen, as Floorplan's board
// of a screen opens without a walkthrough. The about screen draws two components and makes no
// request and reads no data, so it has no walkthrough, and both components are behind it.
func TestAScreenWithoutARequestStillListsItsComponents(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	about := scanFile("web/src/screens/about.tsx", catCode, "tsx", "web", 24)
	about.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("AboutScreen", "component", 3, 22, true, "The page about the shop.")}
	about.Imports = []*linkv1.ArchitectureScanImport{
		scanImport("../components/team-card", 1, "web/src/components/team-card.tsx"),
		scanImport("../components/map-card", 2, "web/src/components/map-card.tsx"),
	}
	scan.Files = append(scan.Files, about,
		scanFile("web/src/components/team-card.tsx", catCode, "tsx", "web", 18),
		scanFile("web/src/components/map-card.tsx", catCode, "tsx", "web", 16))
	scan.Screens = append(scan.Screens, &linkv1.ArchitectureScanScreen{Path: "web/src/screens/about.tsx", Line: 3, Symbol: "AboutScreen", Route: "/about", Label: "About"})

	g, err := Build(Input{Scan: scan, Plan: shopPlan()})
	if err != nil {
		t.Fatal(err)
	}
	var found *lgtmv1.ArchitectureScreen
	for _, screen := range g.Summary().GetScreens() {
		if screen.GetPath() == "web/src/screens/about.tsx" {
			found = screen
		}
	}
	if found == nil {
		t.Fatal("The about screen is not in the summary.")
	}
	if found.GetWalkthrough() != nil {
		t.Errorf("A screen without a request or data has a walkthrough: %v", found.GetWalkthrough())
	}
	// Both components, in the order of the graph, and nothing else.
	if behind := slices.Sorted(slices.Values(found.GetBehind())); !slices.Equal(behind, []string{"f:web/src/components/map-card.tsx", "f:web/src/components/team-card.tsx"}) {
		t.Errorf("Behind the about screen: %v", found.GetBehind())
	}
}
