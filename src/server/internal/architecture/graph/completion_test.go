package graph

import (
	"fmt"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// coverageScan holds `covered` files of code under covered/ and the rest of 100 under rest/, plus
// files that are not code: a document and a settings file.
func coverageScan(covered int) *linkv1.ArchitectureScan {
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: "r1", Fingerprint: "fp"}
	code := func(path string) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: path, Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Lines: 20, Bytes: 400, Hash: "h-" + path, Signature: "s-" + path}
	}
	for i := 0; i < 100; i++ {
		folder := "rest"
		if i < covered {
			folder = "covered"
		}
		scan.Files = append(scan.Files, code(fmt.Sprintf("%s/f%02d.go", folder, i)))
	}
	scan.Files = append(scan.Files,
		&linkv1.ArchitectureScanFile{Path: "README.md", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION, Hash: "doc"},
		&linkv1.ArchitectureScanFile{Path: "go.mod", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CONFIGURATION, Hash: "mod"})
	return scan
}

// coveragePlan claims the covered folder only.
func coveragePlan() *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{Name: "Probe", Summary: "A probe of the coverage rule.", Areas: []*lgtmv1.ArchitecturePlanArea{
		{Id: "covered", Label: "Covered code", Summary: "The code that the plan places.", Paths: []string{"covered/**"}},
	}}
}

// coverageProblem returns the refusal of a plan by its coverage.
func coverageProblem(problems []Problem) *Problem {
	for i := range problems {
		if problems[i].Field == CoverageField && strings.Contains(problems[i].Message, "belong to no area") {
			return &problems[i]
		}
	}
	return nil
}

func buildReviewed(t *testing.T, scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) *Graph {
	t.Helper()
	g, err := Build(Input{ID: "g", RepositoryID: "r", CreatedAt: time.Unix(0, 0), Scan: scan, Plan: plan, AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestCoverageDecidesThePlanAndTheCompletion follows Floorplan's rule: a plan that leaves 10
// percent or more of the product code outside every area is refused, and a graph is complete only
// when its code is placed and every file and route of code has a current description.
func TestCoverageDecidesThePlanAndTheCompletion(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		covered    int
		accepted   bool
		unassigned int
	}{{1, false, 99}, {90, false, 10}, {91, true, 9}, {100, true, 0}} {
		scan, plan := coverageScan(c.covered), coveragePlan()
		problems, _ := CheckPlan(scan, plan)
		if got := coverageProblem(problems) == nil; got != c.accepted {
			t.Errorf("%d of 100 placed: accepted=%v, want %v (%v)", c.covered, got, c.accepted, problems)
		}
		g := buildReviewed(t, scan, plan)
		done := g.Completion()
		if done.CodeFiles != 100 || done.Mapped != c.covered || done.Unassigned != c.unassigned || done.CoverageOK() != c.accepted {
			t.Errorf("%d of 100 placed: completion %+v", c.covered, done)
		}
		// Every file of code needs a description, the unassigned ones too, so 1 of 100 is never 1 of 1.
		if done.Required != 100 || done.Complete() {
			t.Errorf("%d of 100 placed: %d descriptions required, complete=%v", c.covered, done.Required, done.Complete())
		}
		if !c.accepted && !strings.Contains(done.Sentence(), fmt.Sprintf("%d of 100 files of product code", c.unassigned)) {
			t.Errorf("%d of 100 placed: the reason does not count the code: %q", c.covered, done.Sentence())
		}
	}
	// The refusal names the folders that the next attempt must place.
	problems, _ := CheckPlan(coverageScan(1), coveragePlan())
	if p := coverageProblem(problems); p == nil || !strings.Contains(p.Message, "rest/ (99)") {
		t.Errorf("the refusal does not name the unassigned folder: %v", p)
	}
}

func TestCoverageWithoutCodeAndWithAPartialScan(t *testing.T) {
	t.Parallel()
	// A repository without product code has nothing to place and nothing to describe.
	docs := &linkv1.ArchitectureScan{Version: 1, Revision: "r1", Files: []*linkv1.ArchitectureScanFile{
		{Path: "docs/guide.md", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION, Hash: "a"},
		{Path: "docs/notes.md", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION, Hash: "b"},
	}}
	plan := &lgtmv1.ArchitecturePlan{Name: "Docs", Summary: "Documents only.", Areas: []*lgtmv1.ArchitecturePlanArea{{Id: "docs", Label: "Guides", Summary: "The written guides.", Paths: []string{"docs/**"}}}}
	if problems, _ := CheckPlan(docs, plan); coverageProblem(problems) != nil {
		t.Errorf("a repository without code was refused: %v", problems)
	}
	if c := buildReviewed(t, docs, plan).Completion(); c.CodeFiles != 0 || c.Required != 0 || !c.Complete() {
		t.Errorf("a repository without code is not complete: %+v", c)
	}
	// A scan that stopped at a limit is never complete, however well the plan places what it read.
	partial := coverageScan(100)
	partial.Partial = true
	c := buildReviewed(t, partial, coveragePlan()).Completion()
	if !c.CoverageOK() || c.Complete() || !strings.Contains(c.Sentence(), "stopped at a limit") {
		t.Errorf("a partial scan reads as complete: %+v %q", c, c.Sentence())
	}
}

func TestCoverageCountsUnsupportedCodeAndKeepsRealExclusions(t *testing.T) {
	t.Parallel()
	// A file of code that the scan could not parse is still code that the map must place.
	scan := coverageScan(91)
	for _, f := range scan.Files[91:] {
		f.Skipped = "unsupported"
	}
	if c := buildReviewed(t, scan, coveragePlan()).Completion(); c.CodeFiles != 100 || c.Unassigned != 9 {
		t.Errorf("unsupported code left the count: %+v", c)
	}
	// Examples, fixtures, mocks, scripts and migrations may be left off with an ignore pattern.
	scan = coverageScan(80)
	for i, f := range scan.Files[80:100] {
		f.Hints = []string{[]string{"example", "fixture", "mock", "script", "migration"}[i%5]}
	}
	plan := coveragePlan()
	plan.Ignore = []string{"rest/**"}
	problems, warnings := CheckPlan(scan, plan)
	if coverageProblem(problems) != nil || strings.Contains(strings.Join(warnings, " "), "cannot hide product code") {
		t.Errorf("a real exclusion was refused: %v %v", problems, warnings)
	}
	c := buildReviewed(t, scan, plan).Completion()
	if c.CodeFiles != 80 || c.Excluded != 20 || c.Unassigned != 0 || c.Required != 80 {
		t.Errorf("the exclusions were not kept: %+v", c)
	}
}

func TestCoverageCannotBeHiddenByIgnoreOrByStatus(t *testing.T) {
	t.Parallel()
	// A broad ignore pattern does not hide product code: it stays unassigned and the plan is refused.
	scan := coverageScan(1)
	plan := coveragePlan()
	plan.Ignore = []string{"**"}
	problems, warnings := CheckPlan(scan, plan)
	if coverageProblem(problems) == nil || !strings.Contains(strings.Join(warnings, " "), "ignore[0] (\"**\") matches 100 files of product code") {
		t.Errorf("a mass ignore hid the code: %v %v", problems, warnings)
	}
	if c := buildReviewed(t, scan, plan).Completion(); c.Unassigned != 99 || c.Excluded != 0 {
		t.Errorf("a mass ignore changed the count: %+v", c)
	}
	// Calling product code a test, generated or vendored places it, but it still needs its descriptions.
	plan = coveragePlan()
	plan.Areas = append(plan.Areas, &lgtmv1.ArchitecturePlanArea{Id: "rest", Label: "Other code", Summary: "Code called generated to hide it.",
		Paths: []string{"rest/**"}, Status: lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_GENERATED})
	c := buildReviewed(t, coverageScan(1), plan).Completion()
	if !c.CoverageOK() || c.Required != 100 || c.Complete() {
		t.Errorf("a status hid the descriptions: %+v", c)
	}
}

// TestPlanDescriptionsPassTheSameChecksAsBatches gives the descriptions written inline in a plan
// the duplicate rule of architecture_describe, and tells the agent which did not count and why.
func TestPlanDescriptionsPassTheSameChecksAsBatches(t *testing.T) {
	t.Parallel()
	scan := coverageScan(100)
	plan := coveragePlan()
	same := "Handles one kind of background work for the shop."
	for i := range 3 {
		plan.Descriptions = append(plan.Descriptions, &lgtmv1.ArchitecturePlanDescription{
			Item: fmt.Sprintf("covered/f%02d.go", i+10), Label: fmt.Sprintf("Background step %d", i+1), Summary: same})
	}
	plan.Descriptions = append(plan.Descriptions, &lgtmv1.ArchitecturePlanDescription{
		Item: "covered/f20.go", Label: "Receipt mailer", Summary: "Mails each buyer a receipt after payment."})
	g, err := Build(Input{Scan: scan, Plan: plan, AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	if counted := len(g.PlanDescriptions()); counted != 1 {
		t.Fatalf("Three plan descriptions that share one sentence counted: %d counted", counted)
	}
	_, warnings := CheckPlan(scan, plan)
	shared := 0
	for _, w := range warnings {
		if strings.Contains(w, "does not count") && strings.Contains(w, "same sentence") {
			shared++
		}
	}
	if shared != 3 {
		t.Fatalf("The plan check does not name each description that does not count: %q", warnings)
	}

	// A saved description with the sentence counts against the plan as well.
	saved := []Description{{Item: "f:covered/f30.go", Label: "Step", Summary: "Mails each buyer a receipt after payment."},
		{Item: "f:covered/f31.go", Label: "Step", Summary: "Mails each buyer a receipt after payment."}}
	g, err = Build(Input{Scan: scan, Plan: plan, AgentReviewed: true, Descriptions: saved})
	if err != nil {
		t.Fatal(err)
	}
	if counted := len(g.PlanDescriptions()); counted != 0 {
		t.Fatalf("A plan description counted though two saved items carry its sentence: %d", counted)
	}
}

func TestGraphUsesOnlySourceContracts(t *testing.T) {
	t.Parallel()
	const live, draft = "covered/api.proto", ".plans/old.proto"
	client := scanFile("covered/tests.ts", catCode, "typescript", "", 3)
	scan := &linkv1.ArchitectureScan{
		Files: []*linkv1.ArchitectureScanFile{
			client, scanFile(live, catCode, "proto", "", 1), scanFile(draft, catCode, "proto", "", 1),
			scanFile("guide/sample.proto", catDoc, "proto", "", 1),
		},
		Endpoints: []*linkv1.ArchitectureScanEndpoint{
			{Id: "ping", Kind: epMessage, DeclaredPath: draft},
			{Id: "ping", Kind: epMessage, DeclaredPath: live},
			{Id: "old", Kind: epMessage, DeclaredPath: "guide/sample.proto"},
			{Id: "receive", Kind: epMessage, DeclaredPath: draft, DeclaredLine: 4, Path: client.Path},
		},
		RemoteCalls: []*linkv1.ArchitectureScanRemoteCall{
			{Path: client.Path, EndpointId: "ping", Address: "ping", Kind: epMessage},
			{Path: client.Path, EndpointId: "old", Address: "old", Kind: epMessage},
		},
	}
	plan := coveragePlan()
	if problems, _ := CheckPlan(scan, plan); coverageProblem(problems) != nil {
		t.Errorf("draft counted against the plan: %v", problems)
	}
	g := buildReviewed(t, scan, plan)
	// The two files need a description. The messages of a contract never do.
	if c := g.Completion(); c.CodeFiles != 2 || c.Required != 2 || c.Unassigned != 0 {
		t.Errorf("completion = %+v", c)
	}
	if g.Info().Coverage.CodeFiles != 2 || g.Info().Counts.Endpoints != 2 || len(g.edges) != 1 || g.n[g.edges[0].to].path != live {
		t.Errorf("counts = %v, edges = %v", g.Info().Counts, g.edges)
	}
	if g.resolve("e:old") >= 0 || g.resolve("e:receive") < 0 {
		t.Error("the graph should keep a real handler and drop the documentation-only endpoint")
	}
	for _, ep := range g.scan.Endpoints {
		if ep.DeclaredPath == draft || ep.DeclaredLine != 0 {
			t.Errorf("draft evidence survived: %v", ep)
		}
	}
	if call := g.scan.RemoteCalls[1]; call.EndpointId != "" || call.Match != "none" {
		t.Errorf("the draft-only call still has a match: %v", call)
	}
	var unanswered int
	for _, finding := range g.summary.Findings {
		if finding.Kind == "unanswered_call" {
			unanswered++
		}
	}
	if unanswered != 1 {
		t.Errorf("findings = %v", g.summary.Findings)
	}
	if scan.Endpoints[0].DeclaredPath != draft || scan.Files[2].Category != catCode {
		t.Error("building the graph changed the input scan")
	}
}

func TestGraphKeepsContractPackageNames(t *testing.T) {
	t.Parallel()
	const plans, orders = "proto/acme/plans/v1/plans.proto", "proto/acme/orders/v1/orders.proto"
	const rpc = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC
	scan := &linkv1.ArchitectureScan{
		Files: []*linkv1.ArchitectureScanFile{
			scanFile(plans, catCode, "proto", "", 1), scanFile(orders, catCode, "proto", "", 1),
			scanFile("client.ts", catCode, "typescript", "", 1),
		},
		Endpoints: []*linkv1.ArchitectureScanEndpoint{
			{Id: "plans", Kind: rpc, DeclaredPath: plans, Address: "/acme.plans.v1.PlanService/List"},
			{Id: "orders", Kind: rpc, DeclaredPath: orders, Address: "/acme.orders.v1.OrderService/List"},
		},
		RemoteCalls: []*linkv1.ArchitectureScanRemoteCall{
			{Path: "client.ts", EndpointId: "plans", Address: "plans.list", Kind: rpc},
		},
	}
	g := buildReviewed(t, scan, coveragePlan())
	if len(g.edges) != 1 || g.n[g.edges[0].to].path != plans || g.Completion().CodeFiles != 3 {
		t.Errorf("edges %v, coverage %+v", g.edges, g.Completion())
	}
}

func TestGraphHonorsContractEvidence(t *testing.T) {
	t.Parallel()
	f := scanFile("plans/types.proto", catCode, "proto", "", 2)
	f.Hints = []string{"contract_source"}
	scan := &linkv1.ArchitectureScan{
		Files:     []*linkv1.ArchitectureScanFile{f},
		Endpoints: []*linkv1.ArchitectureScanEndpoint{{Id: "catalog", Kind: epMessage, DeclaredPath: f.Path}},
	}
	g := buildReviewed(t, scan, coveragePlan())
	if g.resolve("e:catalog") < 0 || g.Completion().CodeFiles != 1 {
		t.Error("the graph discarded a source confirmed by the runner")
	}
	if strings.Contains(g.detailsOf(g.resolve("f:"+f.Path)), "contract_source") {
		t.Error("internal source evidence leaked into the details")
	}
}
