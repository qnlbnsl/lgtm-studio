package graph

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// childrenOf counts the areas of a plan below each parent. The empty parent is the system view.
func childrenOf(plan *lgtmv1.ArchitecturePlan) map[string]int {
	out := map[string]int{}
	for _, a := range plan.GetAreas() {
		out[a.GetParent()]++
	}
	return out
}

func TestDefaultPlanFollowsTheFoldersAndSaysSo(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	plan := DefaultPlan(scan)
	if plan.GetName() == "" || !strings.Contains(plan.GetSummary(), "no agent has reviewed") {
		t.Errorf("name %q, summary %q", plan.GetName(), plan.GetSummary())
	}
	kids := childrenOf(plan)
	if kids[""] < 3 || kids[""] > 9 {
		t.Errorf("the system view has %d areas, want 3 to 9", kids[""])
	}
	ids := map[string]bool{}
	for i, a := range plan.GetAreas() {
		if !validAreaID(a.GetId()) || ids[a.GetId()] {
			t.Errorf("areas[%d] has the identifier %q", i, a.GetId())
		}
		ids[a.GetId()] = true
		if a.GetLabel() == "" || a.GetSummary() == "" {
			t.Errorf("areas[%d] (%s) has no label or no summary", i, a.GetId())
		}
		if a.GetParent() != "" && !ids[a.GetParent()] {
			t.Errorf("areas[%d] (%s) comes before its parent %q", i, a.GetId(), a.GetParent())
		}
	}
	for parent, n := range kids {
		if parent != "" && n > 12 {
			t.Errorf("the area %s has %d children", parent, n)
		}
	}
	// A derived plan has no problem, and it maps every file that can be drawn.
	if problems, _ := CheckPlan(scan, plan); len(problems) != 0 {
		t.Errorf("the derived plan has problems: %v", problems)
	}
	g, err := Build(Input{Scan: scan, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	if n := g.Info().GetCoverage().GetFilesUnassigned(); n != 0 {
		t.Errorf("the derived plan leaves %d files unmapped", n)
	}
	// A build without a plan derives the same plan, and says that no agent reviewed it.
	bare, err := Build(Input{Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	if bare.Info().GetAgentReviewed() {
		t.Errorf("a derived graph says that an agent reviewed it")
	}
	a, _ := g.Board("", 0, nil, nil)
	b, _ := bare.Board("", 0, nil, nil)
	if strings.Join(idsOf(a), " ") != strings.Join(idsOf(b), " ") {
		t.Errorf("a build without a plan differs: %v and %v", idsOf(a), idsOf(b))
	}
	// The three programs are areas of the system view, and they come first.
	cards := idsOf(b)
	labels := map[string]bool{}
	for _, c := range b.GetCards() {
		labels[c.GetLabel()] = true
		if c.GetSummary() == "" {
			t.Errorf("the card %s has no summary", c.GetId())
		}
	}
	if len(cards) < 3 || len(cards) > 9 {
		t.Errorf("derived system cards = %v", cards)
	}
	for _, id := range cards[:3] {
		item, _ := bare.Item(id)
		if !item.GetCard().GetEntryPoint() {
			t.Errorf("the card %s is among the first three and is no entry point: %v", id, cards)
		}
	}
	// A graph without a plan has no flow of an agent, so it traces some from the scan. Each
	// starts where work enters and follows observed connections.
	flows := bare.Summary().GetFlows()
	if len(flows) == 0 || len(flows) > 6 {
		t.Fatalf("a derived graph has %d flows", len(flows))
	}
	crossing := false
	for _, f := range flows {
		if f.GetOrigin() != "traced" || len(f.GetSteps()) < 2 || f.GetTitle() == "" {
			t.Errorf("traced flow = %v", f)
		}
		for i, s := range f.GetSteps() {
			if i > 0 && (s.GetBasis() != lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED || len(s.GetEvidence()) == 0) {
				t.Errorf("step %d of the traced flow %s is not observed: %v", i+1, f.GetId(), s)
			}
			crossing = crossing || s.GetCrossesProcess()
		}
	}
	if !crossing {
		t.Errorf("no traced flow crosses a process boundary: %v", flows)
	}
	if tour := bare.Summary().GetTour(); len(tour) < 2 || tour[0].GetItemId() != "sys" {
		t.Errorf("the tour of a derived graph = %v", tour)
	}
	// The legacy folder and the tests are not hidden inside what ships.
	if item, err := bare.Item("server/legacy/old_orders.go"); err != nil || item.GetCard().GetStatus() != statusLegacy {
		t.Errorf("legacy file = %v, %v", item.GetCard(), err)
	}
}

func idsOf(b *lgtmv1.ArchitectureBoard) []string { return ids(b.GetCards()) }

func TestDerivedPlanNeverChangesWhatTheScanSaysAboutAFile(t *testing.T) {
	t.Parallel()
	// A folder with two files of code and many test files looks like a test folder. A derived
	// plan must not turn its code into test code, and a use that was matched by its name alone
	// must not raise a finding.
	scan := shopScan()
	for i := 0; i < 30; i++ {
		scan.Files = append(scan.Files, scanFile(fmt.Sprintf("server/screen/testdata/case%02d.txt", i), catTest, "", "server", 5))
	}
	rules := scanFile("server/screen/rules.go", catCode, "go", "server", 50)
	rules.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("Rules", "type", 5, 20, true, "")}
	fake := scanFile("server/screen/rules_test.go", catTest, "go", "server", 30)
	fake.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("fakeRules.Match", "method", 5, 9, false, "")}
	scan.Files = append(scan.Files, rules, fake)
	sortFiles(scan)
	for _, f := range scan.GetFiles() {
		if f.GetPath() == "server/orders/handler.go" {
			f.Imports = append(f.Imports, scanImport("shop/server/screen", 7, "server/screen/rules.go", "server/screen/rules_test.go"))
			from := uint32(0)
			f.References = append(f.References,
				scanReference(0, 33, "server/screen/rules.go", "Rules"),
				&linkv1.ArchitectureScanReference{FromSymbol: &from, Line: 34, File: "server/screen/rules_test.go", Name: "fakeRules.Match", ByName: true})
		}
	}
	g, err := Build(Input{Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	code, err := g.Item("server/screen/rules.go")
	if err != nil || code.GetCard().GetStatus() != statusShipped {
		t.Fatalf("the code file has the status %v, %v", code.GetCard().GetStatus(), err)
	}
	if data, _ := g.Item("server/screen/testdata/case00.txt"); data.GetCard().GetStatus() != statusTest {
		t.Errorf("the test file has the status %v", data.GetCard().GetStatus())
	}
	// The folder holds code that ships, so hiding the tests does not hide it.
	if area, err := g.Item("server/screen"); err != nil || area.GetCard().GetStatus() != statusShipped {
		t.Errorf("the folder has the status %v, %v", area.GetCard().GetStatus(), err)
	}
	if only, err := g.Item("server/screen/testdata"); err != nil || only.GetCard().GetStatus() != statusTest {
		t.Errorf("the folder of test data has the status %v, %v", only.GetCard().GetStatus(), err)
	}
	for _, f := range g.Summary().GetFindings() {
		if f.GetKind() == "test_imported_by_product" {
			t.Errorf("a use that was matched by its name alone raised a finding: %v", f)
		}
	}
	// The connection itself stays on the map, and it says how weak it is.
	uses, err := g.Connection("server/orders/handler.go", "server/screen/rules_test.go", 0)
	if err != nil || uses.GetTotal() != 1 || uses.GetConnections()[0].GetKind() != kCall || !strings.Contains(uses.GetConnections()[0].GetEvidence()[0].GetNote(), "name alone") {
		t.Errorf("the weak connection = %v, %v", uses, err)
	}
	// The import of the package reaches the file that is really used, and not its test file.
	if imports, _ := g.Connection("server/orders/handler.go", "server/screen/rules.go", 0); imports.GetTotal() != 2 {
		t.Errorf("the import and the use of the code file = %v", imports)
	}
	// A status that an agent states does change the files that the scan took for shipped.
	plan := DefaultPlan(scan)
	for _, a := range plan.GetAreas() {
		if len(a.GetPaths()) == 1 && a.GetPaths()[0] == "server/screen/**" {
			a.Status = statusExperiment
		}
	}
	stated, err := Build(Input{Scan: scan, Plan: plan, AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := stated.Item("server/screen/rules.go"); code.GetCard().GetStatus() != statusExperiment {
		t.Errorf("a stated status did not reach the code file: %v", code.GetCard().GetStatus())
	}
	if data, _ := stated.Item("server/screen/rules_test.go"); data.GetCard().GetStatus() != statusTest {
		t.Errorf("a stated status changed a test file: %v", data.GetCard().GetStatus())
	}
}

func TestDefaultPlanOfALargeRepositoryStaysReadable(t *testing.T) {
	t.Parallel()
	scan := largeScan(40, 12, 4, 3)
	plan := DefaultPlan(scan)
	kids := childrenOf(plan)
	if kids[""] < 3 || kids[""] > 9 {
		t.Errorf("the system view has %d areas, want 3 to 9", kids[""])
	}
	if len(plan.GetAreas()) > maxPlanAreas {
		t.Errorf("the plan has %d areas", len(plan.GetAreas()))
	}
	for parent, n := range kids {
		if parent != "" && (n > 12 || n < 2) {
			t.Errorf("the area %s has %d children", parent, n)
		}
	}
	if problems, _ := CheckPlan(scan, plan); len(problems) != 0 {
		t.Errorf("the derived plan has problems: %v", problems)
	}
	// Eleven programs are more than one view holds: the smallest move into one area.
	programs := largeScan(11, 3, 4, 1)
	for s := 8; s < 11; s++ {
		id := fmt.Sprintf("svc%02d", s)
		programs.Processes = append(programs.Processes, &linkv1.ArchitectureScanProcess{Id: id, Name: id, Kind: "server", EntryPath: id + "/pkg00/file00.go", EntryLine: 1, Folder: id})
	}
	for _, f := range programs.GetFiles() {
		f.Process = f.GetPath()[:5]
	}
	crowded := DefaultPlan(programs)
	if n := childrenOf(crowded)[""]; n < 3 || n > 9 {
		t.Errorf("the system view of eleven programs has %d areas", n)
	}
	if problems, _ := CheckPlan(programs, crowded); len(problems) != 0 {
		t.Errorf("the plan of eleven programs has problems: %v", problems)
	}
	if g, err := Build(Input{Scan: programs, Plan: crowded}); err != nil || g.Info().GetCoverage().GetFilesUnassigned() != 0 {
		t.Errorf("the plan of eleven programs leaves files unmapped, %v", err)
	}
	// A tiny repository and an empty one still give a plan.
	tiny := &linkv1.ArchitectureScan{Files: []*linkv1.ArchitectureScanFile{scanFile("main.go", catCode, "go", "", 10), scanFile("README.md", catDoc, "markdown", "", 5)}}
	if p := DefaultPlan(tiny); len(p.GetAreas()) == 0 || p.GetSummary() == "" {
		t.Errorf("tiny plan = %v", p)
	}
	if problems, _ := CheckPlan(tiny, DefaultPlan(tiny)); len(problems) != 0 {
		t.Errorf("the tiny plan has problems: %v", problems)
	}
	if p := DefaultPlan(&linkv1.ArchitectureScan{}); p == nil {
		t.Errorf("an empty scan gives no plan")
	}
}

func TestCheckPlanNamesTheFieldAndTheNearestPath(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	problem := func(problems []Problem, field string) *Problem {
		for i := range problems {
			if problems[i].Field == field {
				return &problems[i]
			}
		}
		return nil
	}
	plan := &lgtmv1.ArchitecturePlan{
		Name: "Shop", Summary: "A shop.",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "web", Label: "Website", Summary: "The website.", Paths: []string{"web/**", "web/src/screen/**"}},
			{Id: "server", Label: "Server", Summary: "The server.", Paths: []string{"servr/orders/handler.go"}},
			{Id: "web", Label: "Again", Summary: "Again.", Paths: []string{"worker/**"}},
			{Id: "Bad Id", Label: "Bad", Summary: "Bad.", Paths: []string{"docs/**"}},
			{Id: "child", Parent: "nobody", Label: "Child", Summary: "A child.", Paths: []string{"db/**"}},
			{Id: "loop1", Parent: "loop2", Label: "Loop", Summary: "A loop.", Paths: []string{"scripts/**"}},
			{Id: "loop2", Parent: "loop1", Label: "Loop", Summary: "A loop.", Paths: []string{"orphan/**"}},
		},
		Links: []*lgtmv1.ArchitecturePlanLink{{From: "web", To: "server"}, {From: "web", To: "web", Reason: "Itself."}},
		Flows: []*lgtmv1.ArchitecturePlanFlow{
			{Id: "one", Title: "One step", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}}},
			{Id: "one", Title: "Again", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "server"}}},
		},
	}
	problems, _ := CheckPlan(scan, plan)
	for field, want := range map[string]string{
		"areas[0].paths[1]": `"web/src/screens"`,
		"areas[1].paths[0]": `"server/orders/handler.go"`,
		"areas[2].id":       "earlier",
		"areas[3].id":       "",
		"areas[4].parent":   "nobody",
		"links[0].reason":   "reason",
		"links[1].to":       "itself",
		"flows[0].steps":    "2 to 16",
		"flows[1].id":       "earlier",
	} {
		p := problem(problems, field)
		if p == nil {
			t.Errorf("no problem at %s: %v", field, problems)
			continue
		}
		if !strings.Contains(p.Message, want) {
			t.Errorf("problem at %s = %q, want it to hold %q", field, p.Message, want)
		}
	}
	if problem(problems, "areas[5].parent") == nil && problem(problems, "areas[6].parent") == nil {
		t.Errorf("the loop of parents is not reported: %v", problems)
	}

	// References are checked when the structure is sound.
	sound := shopPlan()
	sound.Flows[0].Steps[2].Item = "server/orders/handlr.go"
	problems, warnings := CheckPlan(scan, sound)
	if p := problem(problems, "flows[0].steps[2].item"); p == nil || !strings.Contains(p.Message, `"server/orders/handler.go"`) {
		t.Errorf("flow step problem = %v in %v", p, problems)
	}
	if p := problem(problems, "links[1].to"); p == nil || !strings.Contains(p.Message, "nowhere/at/all.go") {
		t.Errorf("link problem = %v", p)
	}
	if p := problem(problems, "tour[2].item"); p == nil {
		t.Errorf("no tour problem in %v", problems)
	}
	if len(problems) != 3 {
		t.Errorf("problems = %v", problems)
	}
	_ = warnings

	// A plan that is sound has no problem. Its warnings are advice.
	good := shopPlan()
	good.Links = good.Links[:1]
	good.Flows[0].Steps = append(good.Flows[0].Steps[:2], good.Flows[0].Steps[3:]...)
	good.Tour = good.Tour[:2]
	good.Descriptions = append(good.Descriptions, &lgtmv1.ArchitecturePlanDescription{Item: "nothing/here.go", Label: "Nothing"})
	good.Ignore = []string{"vendor/**"}
	good.Areas = append(good.Areas, &lgtmv1.ArchitecturePlanArea{Id: "empty", Label: "Empty", Summary: "Holds nothing yet."})
	problems, warnings = CheckPlan(scan, good)
	if len(problems) != 0 {
		t.Errorf("a sound plan has problems: %v", problems)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"descriptions[2]", "ignore[0]", "(empty) has no path", "holds 34 of 48 files"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings miss %q:\n%s", want, joined)
		}
	}

	// A plan that claims little of the code is refused, and the refusal names the folders to place.
	thin := &lgtmv1.ArchitecturePlan{Areas: []*lgtmv1.ArchitecturePlanArea{{Id: "web", Label: "Website", Summary: "The website.", Paths: []string{"web/**"}}}}
	problems, warnings = CheckPlan(scan, thin)
	if p := problem(problems, CoverageField); p == nil || !strings.Contains(p.Message, "belong to no area") || !strings.Contains(p.Message, "server/catalog/prices/ (10)") {
		t.Errorf("a thin plan was not refused by its coverage: %v", problems)
	}
	joined = strings.Join(warnings, "\n")
	for _, want := range []string{"name is empty", "summary is empty", "The system view has 1 areas"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings miss %q:\n%s", want, joined)
		}
	}
	// An area without a summary or a label states no responsibility, and is refused.
	vague := shopPlan()
	vague.Areas[0].Summary, vague.Areas[1].Label = "", " "
	problems, _ = CheckPlan(scan, vague)
	if problem(problems, "areas[0].summary") == nil || problem(problems, "areas[1].label") == nil {
		t.Errorf("areas without a responsibility were not refused: %v", problems)
	}

	// Limits.
	big := &lgtmv1.ArchitecturePlan{Name: "Big", Summary: "Big."}
	for i := 0; i < 121; i++ {
		big.Areas = append(big.Areas, &lgtmv1.ArchitecturePlanArea{Id: fmt.Sprintf("a%d", i), Label: "A", Summary: "A.", Paths: []string{"web/**"}})
	}
	for i := 0; i < 13; i++ {
		big.Flows = append(big.Flows, &lgtmv1.ArchitecturePlanFlow{Id: fmt.Sprintf("f%d", i), Title: "F", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "a0"}, {Item: "a1"}}})
	}
	problems, warnings = CheckPlan(scan, big)
	if problem(problems, "areas") == nil || problem(problems, "flows") == nil {
		t.Errorf("limits are not reported: %v", problems)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "The system view has 121 areas") {
		t.Errorf("warnings = %v", warnings)
	}
	if problems, _ := CheckPlan(scan, nil); len(problems) != 1 || problems[0].Field != "plan" {
		t.Errorf("a missing plan gives %v", problems)
	}
	if problems, _ := CheckPlan(scan, &lgtmv1.ArchitecturePlan{}); problem(problems, "areas") == nil {
		t.Errorf("an empty plan gives %v", problems)
	}
}

func lookup(g *Graph, kind linkv1.ArchitectureLookupKind, query, item, to string, page uint32) string {
	return g.Lookup(&linkv1.ArchitectureLookup{Kind: kind, Query: query, Item: item, To: to, Page: page})
}

const (
	lookOverview = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW
	lookFind     = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND
	lookShow     = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW
	lookPath     = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH
	lookFiles    = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES
)

// wants fails the test for each text that an answer does not hold.
func wants(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	if len(text) > MaxLookupBytes {
		t.Errorf("%s has %d bytes, which is more than %d", what, len(text), MaxLookupBytes)
	}
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s does not hold %q:\n%s", what, part, text)
			return
		}
	}
}

func TestLookupAnswersTheAgentOnAGraphWithoutAPlan(t *testing.T) {
	t.Parallel()
	// The agent reads the scan before any plan exists, so every lookup works on a derived graph.
	g, err := Build(Input{Scan: shopScan()})
	if err != nil {
		t.Fatal(err)
	}
	all := lookup(g, lookOverview, "", "", "", 0)
	wants(t, "overview", all,
		"== summary ==", "== processes (3) ==", "== tree", "== entries", "== connections", "== endpoints", "== stores", "== externals", "== gaps",
		"derived from the folders", "server/cmd/main.go:10", "POST /orders", "orders", "pay.example.com", "web/src/screens/orders.tsx")
	for _, section := range overviewSections {
		text := lookup(g, lookOverview, section, "", "", 0)
		wants(t, "overview "+section, text, "ARCHITECTURE OVERVIEW", "== "+section)
		for _, other := range overviewSections {
			if other != section && strings.Contains(text, "== "+other) {
				t.Errorf("the section %s also holds the section %s", section, other)
			}
		}
	}
	wants(t, "overview processes", lookup(g, lookOverview, "processes", "", "", 0), "web  kind website", "worker/main.go:5")
	wants(t, "overview tree", lookup(g, lookOverview, "tree", "", "", 0), "server/catalog", "web/src")
	wants(t, "overview entries", lookup(g, lookOverview, "entries", "", "", 0), "server/cmd/main.go:10", "/orders", "/cart")
	wants(t, "overview connections", lookup(g, lookOverview, "connections", "", "", 0), "web", "server", "observed")
	wants(t, "overview endpoints", lookup(g, lookOverview, "endpoints", "", "", 0), "POST /orders", "server/orders/handler.go:10", "web/src/api/client.ts:5", "GET /health", "GET /missing")
	wants(t, "overview stores", lookup(g, lookOverview, "stores", "", "", 0), "orders", "db/migrations/001_orders.sql:1", "server/orders/store.go:12", "shipments")
	wants(t, "overview externals", lookup(g, lookOverview, "externals", "", "", 0), "pay.example.com", "preact")
	wants(t, "overview gaps", lookup(g, lookOverview, "gaps", "", "", 0), "shell")
	wants(t, "unknown section", lookup(g, lookOverview, "nonsense", "", "", 0), "does not exist", "== summary ==")

	wants(t, "find", lookup(g, lookFind, "PlaceOrder", "", "", 0), "s:server/orders/handler.go#PlaceOrder", "server/orders/handler.go:10")
	wants(t, "find nothing", lookup(g, lookFind, "zzzz-nothing", "", "", 0), "zzzz-nothing")
	wants(t, "find without words", lookup(g, lookFind, " ", "", "", 0), "")

	show := lookup(g, lookShow, "", "server/orders/handler.go", "", 0)
	wants(t, "show file", show, "f:server/orders/handler.go", "PlaceOrder", "POST /orders", "server/orders/store.go", "web/src/api/client.ts", "observed", "legacy")
	wants(t, "show symbol", lookup(g, lookShow, "", "server/orders/handler.go#PlaceOrder", "", 0), "s:server/orders/handler.go#PlaceOrder", "InsertOrder", "server/cmd/main.go")
	wants(t, "show endpoint", lookup(g, lookShow, "", "POST /orders", "", 0), "e:http POST /orders", "web/src/api/client.ts:5")
	wants(t, "show store", lookup(g, lookShow, "", "table orders", "", 0), "t:table orders", "server/orders/store.go", "worker/main.go")
	wants(t, "show system", lookup(g, lookShow, "", "sys", "", 0), "sys")
	wants(t, "show nothing", lookup(g, lookShow, "", "nothing/here.go", "", 0), "nothing/here.go")
	wants(t, "show near miss", lookup(g, lookShow, "", "server/orders/handlr.go", "", 0), "server/orders/handler.go")

	path := lookup(g, lookPath, "", "web/src/screens/orders.tsx", "table orders", 0)
	wants(t, "path", path, "f:web/src/screens/orders.tsx", "f:web/src/api/client.ts", "f:server/orders/handler.go", "f:server/orders/store.go", "t:table orders", "observed", "process")
	wants(t, "no path", lookup(g, lookPath, "", "docs/README.md", "worker/main.go", 0), "no path of connections joins")
	wants(t, "path to nothing", lookup(g, lookPath, "", "docs/README.md", "nothing", 0), "nothing")

	files := lookup(g, lookFiles, "", "server/orders", "", 0)
	wants(t, "files", files, "server/orders/handler.go", "server/orders/store.go", "PlaceOrder", "InsertOrder", "server/orders/handler_test.go")
	if strings.Contains(files, "server/cmd/main.go") {
		t.Errorf("the files of a folder hold a file of another folder:\n%s", files)
	}
	wants(t, "files of the checkout", lookup(g, lookFiles, "", "", "", 0), "go.mod", "web/src/main.tsx", "worker/main.go")
	wants(t, "files of nothing", lookup(g, lookFiles, "", "nothing/here", "", 0), "nothing/here")
	wants(t, "no kind", g.Lookup(&linkv1.ArchitectureLookup{}), "names no kind")
	wants(t, "nil", g.Lookup(nil), "names no kind")

	// A private file is counted and never listed with a definition or a value.
	for name, text := range map[string]string{"overview": all, "files": lookup(g, lookFiles, "", "", "", 0)} {
		if strings.Contains(text, "h-") {
			t.Errorf("the %s holds a hash of a file", name)
		}
	}

	// With the plan of the agent, the lookups name its areas and mark what it stated.
	planned := shopGraph(t)
	wants(t, "planned show", lookup(planned, lookShow, "", "a:worker", "", 0), "a:worker", "Shipping worker", "inferred", "refunds")
	wants(t, "planned files", lookup(planned, lookFiles, "", "server.orders", "", 0), "server/orders/handler.go", "server/orders/store.go")
	wants(t, "planned path", lookup(planned, lookPath, "", "a:worker", "x:host:pay.example.com", 0), "inferred")
	if strings.Contains(lookup(planned, lookOverview, "", "", "", 0), "derived from the folders") {
		t.Errorf("the overview of a planned graph says that its areas were derived")
	}
}

func TestLookupPagesALongAnswer(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{Scan: largeScan(30, 10, 6, 2)})
	if err != nil {
		t.Fatal(err)
	}
	first := lookup(g, lookFiles, "", "", "", 0)
	if len(first) > MaxLookupBytes || len(first) < MaxLookupBytes/2 {
		t.Fatalf("the first page has %d bytes", len(first))
	}
	if !strings.Contains(first, "[Page 0 of pages 0 to ") || !strings.Contains(first, "Ask for page 1 to read on.") {
		t.Fatalf("the first page does not say how to read on: %q", first[len(first)-200:])
	}
	var pages int
	if _, err := fmt.Sscanf(first[strings.LastIndex(first, "[Page 0 of pages 0 to "):], "[Page 0 of pages 0 to %d.", &pages); err != nil || pages < 2 {
		t.Fatalf("pages = %d, %v", pages, err)
	}
	seen := map[string]bool{}
	for page := 0; page <= pages; page++ {
		text := lookup(g, lookFiles, "", "", "", uint32(page))
		if len(text) > MaxLookupBytes {
			t.Errorf("page %d has %d bytes", page, len(text))
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, ".go") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "[") {
				if seen[line] {
					t.Errorf("the line %q is on two pages", line)
				}
				seen[line] = true
			}
		}
	}
	if len(seen) < 30*10*6 {
		t.Errorf("the pages list %d files, want at least %d", len(seen), 30*10*6)
	}
	last := lookup(g, lookFiles, "", "", "", uint32(pages))
	if strings.Contains(last, "to read on") {
		t.Errorf("the last page asks to read on")
	}
	if past := lookup(g, lookFiles, "", "", "", uint32(pages+1)); !strings.Contains(past, "does not exist") {
		t.Errorf("a page past the end gives %q", past)
	}
	// Every kind stays inside the limit on a large graph.
	for _, text := range []string{
		lookup(g, lookOverview, "", "", "", 0), lookup(g, lookOverview, "tree", "", "", 0), lookup(g, lookOverview, "connections", "", "", 0),
		lookup(g, lookOverview, "endpoints", "", "", 0), lookup(g, lookFind, "handler", "", "", 0), lookup(g, lookShow, "", "sys", "", 0),
		lookup(g, lookShow, "", "svc00/pkg00/file00.go", "", 0),
	} {
		if len(text) > MaxLookupBytes || len(text) == 0 {
			t.Errorf("a lookup has %d bytes", len(text))
		}
	}
}

func TestExportsAreCompleteAndHoldNoFileContent(t *testing.T) {
	t.Parallel()
	g := shopGraph(t, &lgtmv1.ArchitectureCorrection{Id: "note", Kind: correctNote, ItemId: "a:web", Text: "A note of a person."})
	name, media, data, err := g.Export(lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON, nil)
	if err != nil {
		t.Fatal(err)
	}
	if name != "architecture-0123456789ab.json" || media != "application/json" {
		t.Errorf("name %q, media type %q", name, media)
	}
	var doc struct {
		SchemaVersion int                        `json:"schema_version"`
		Info          map[string]json.RawMessage `json:"info"`
		Items         []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Parent   string `json:"parent"`
			Label    string `json:"label"`
			Status   string `json:"status"`
			Path     string `json:"path"`
			Evidence []struct {
				Path string `json:"path"`
				Line int    `json:"line"`
			} `json:"evidence"`
		} `json:"items"`
		Shape string `json:"shape"`
		Links []struct {
			From   int    `json:"from"`
			To     int    `json:"to"`
			Kind   string `json:"kind"`
			Basis  string `json:"basis"`
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"links"`
		Processes   []json.RawMessage `json:"processes"`
		EntryPoints []json.RawMessage `json:"entry_points"`
		Screens     []json.RawMessage `json:"screens"`
		Tour        []json.RawMessage `json:"tour"`
		Flows       []json.RawMessage `json:"flows"`
		Findings    []json.RawMessage `json:"findings"`
		Corrections []json.RawMessage `json:"corrections"`
		Coverage    json.RawMessage   `json:"coverage"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("the JSON export does not parse: %v", err)
	}
	if doc.SchemaVersion != SchemaVersion || len(doc.Info) == 0 || len(doc.Coverage) == 0 {
		t.Errorf("schema version %d, info %d keys", doc.SchemaVersion, len(doc.Info))
	}
	items := map[string]string{}
	for _, it := range doc.Items {
		if it.ID == "" || it.Kind == "" || it.Label == "" {
			t.Errorf("an exported item lacks a part: %+v", it)
		}
		if it.ID != "sys" && it.Parent == "" {
			t.Errorf("the item %s has no parent", it.ID)
		}
		items[it.ID] = it.Kind
	}
	for id, kind := range map[string]string{
		"sys": "system", "a:server.orders": "area", "d:server/catalog/prices": "folder", "f:server/orders/handler.go": "file",
		"e:http POST /orders": "endpoint", "t:table orders": "store", "x:host:pay.example.com": "external",
	} {
		if items[id] != kind {
			t.Errorf("the export holds %s as %q, want %q", id, items[id], kind)
		}
	}
	if int(g.Info().GetCounts().GetFiles()) > len(doc.Items) {
		t.Errorf("the export holds %d items for %d files", len(doc.Items), g.Info().GetCounts().GetFiles())
	}
	if doc.Shape == "" {
		t.Errorf("the export does not explain its shape")
	}
	var remote, stated bool
	for _, l := range doc.Links {
		if l.From < 0 || l.From >= len(doc.Items) || l.To < 0 || l.To >= len(doc.Items) {
			t.Fatalf("the link %d -> %d names an item that the export does not hold", l.From, l.To)
		}
		from, to := doc.Items[l.From].ID, doc.Items[l.To].ID
		// The links join files, and the line is the line of the first single connection.
		if l.Kind == "http" && from == "f:web/src/api/client.ts" && to == "f:server/orders/handler.go" && l.Basis == "" && l.Line == 5 {
			remote = true
		}
		if l.Basis == "inferred" && from == "a:worker" && l.Reason != "" && l.Line == 0 {
			stated = true
		}
	}
	if !remote || !stated {
		t.Errorf("the links lack the remote call (%v) or the stated link (%v)", remote, stated)
	}
	if len(doc.Processes) != 3 || len(doc.EntryPoints) != 3 || len(doc.Screens) != 2 || len(doc.Flows) != 1 || len(doc.Tour) != 2 || len(doc.Corrections) != 1 || len(doc.Findings) == 0 {
		t.Errorf("processes %d, entry points %d, screens %d, flows %d, tour %d, corrections %d, findings %d",
			len(doc.Processes), len(doc.EntryPoints), len(doc.Screens), len(doc.Flows), len(doc.Tour), len(doc.Corrections), len(doc.Findings))
	}
	// One line holds one item or one link, so two exports compare line by line.
	if lines := strings.Count(string(data), "\n"); lines < len(doc.Items)+len(doc.Links) {
		t.Errorf("the export has %d lines for %d items and %d links", lines, len(doc.Items), len(doc.Links))
	}

	name, media, text, err := g.Export(lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN, nil)
	if err != nil {
		t.Fatal(err)
	}
	if name != "architecture-0123456789ab.md" || !strings.HasPrefix(media, "text/markdown") {
		t.Errorf("name %q, media type %q", name, media)
	}
	md := string(text)
	for _, want := range []string{"# Architecture of Shop", "Shop server", "Order handling", "POST /orders", "A customer places an order", "Orders table", "pay.example.com", "inferred", "A note of a person.", "Not mapped", revision[:12]} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown export does not hold %q", want)
		}
	}
	for i, line := range strings.Split(md, "\n") {
		if len(line) > 400 {
			t.Errorf("line %d of the Markdown export has %d bytes", i+1, len(line))
		}
		if strings.Contains(line, "<") && strings.Contains(line, "</") {
			t.Errorf("line %d of the Markdown export holds markup: %s", i+1, line)
		}
	}
	// Neither export holds anything that only the content of a file could give. The scan carries
	// hashes of files, and they stand in here for content: they must not leave the graph.
	for _, out := range []string{string(data), md} {
		if strings.Contains(out, "h-web/") || strings.Contains(out, "h-server/") {
			t.Errorf("an export holds the hash of a file")
		}
	}
	if _, _, _, err := g.Export(lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_UNSPECIFIED, nil); err == nil {
		t.Errorf("an export without a format succeeded")
	}
}
