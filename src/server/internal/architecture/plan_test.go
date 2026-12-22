package architecture

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
)

func TestEarlierPlanIsFittedToANewScan(t *testing.T) {
	t.Parallel()
	// The check of this test refuses a pattern without a file, and a reference to an area or a
	// file that is gone, as the graph package does.
	check := func(scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) ([]graph.Problem, []string) {
		var problems []graph.Problem
		known := map[string]bool{}
		for _, file := range scan.GetFiles() {
			known[file.GetPath()] = true
		}
		for index, area := range plan.GetAreas() {
			known[area.GetId()] = true
			for at, pattern := range area.GetPaths() {
				matches := false
				for _, file := range scan.GetFiles() {
					matches = matches || strings.HasPrefix(file.GetPath(), strings.TrimSuffix(pattern, "**"))
				}
				if !matches {
					problems = append(problems, graph.Problem{Field: "areas[" + string(rune('0'+index)) + "].paths[" + string(rune('0'+at)) + "]"})
				}
			}
		}
		for index, link := range plan.GetLinks() {
			if !known[link.GetTo()] {
				problems = append(problems, graph.Problem{Field: "links[" + string(rune('0'+index)) + "].to"})
			}
		}
		for index, flow := range plan.GetFlows() {
			for at, step := range flow.GetSteps() {
				if !known[step.GetItem()] {
					problems = append(problems, graph.Problem{Field: "flows[" + string(rune('0'+index)) + "].steps[" + string(rune('0'+at)) + "].item"})
				}
			}
		}
		for index, stop := range plan.GetTour() {
			if !known[stop.GetItem()] {
				problems = append(problems, graph.Problem{Field: "tour[" + string(rune('0'+index)) + "].item"})
			}
		}
		if plan.GetName() == "" {
			problems = append(problems, graph.Problem{Field: "name"})
		}
		return problems, nil
	}
	s := &Service{engine: Engine{CheckPlan: check}}
	plan := &lgtmv1.ArchitecturePlan{
		Name: "Shop",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "web", Label: "Website", Paths: []string{"web/**", "assets/**"}},
			{Id: "back", Label: "Back end"},
			{Id: "back.api", Parent: "back", Label: "Interface", Paths: []string{"api/**"}},
			{Id: "back.jobs", Parent: "back", Label: "Job runner", Paths: []string{"jobs/**"}},
			{Id: "legacy", Label: "Old importer", Paths: []string{"legacy/**"}},
			{Id: "notes", Label: "Notes"},
		},
		Links: []*lgtmv1.ArchitecturePlanLink{{From: "web", To: "back.api", Reason: "r"}, {From: "web", To: "legacy", Reason: "r"}},
		Flows: []*lgtmv1.ArchitecturePlanFlow{
			{Id: "order", Title: "An order", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "back.api"}}},
			{Id: "import", Title: "An import", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "legacy/old.go"}}},
		},
		Tour: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "back.jobs"}, {Item: "back"}},
	}
	before := makeScan("rev1", map[string]string{"web/app.ts": "1", "assets/logo.svg": "1", "api/main.go": "1", "jobs/run.go": "1", "legacy/old.go": "1"})
	if fitted, notes, fits := s.repairPlan(before, plan); !fits || len(notes) != 0 || len(fitted.GetAreas()) != 6 || len(fitted.GetFlows()) != 2 {
		t.Fatalf("A plan that fits its scan was changed: %q", notes)
	}
	// The assets, the job runner and the old importer are gone.
	after := makeScan("rev2", map[string]string{"web/app.ts": "2", "api/main.go": "1"})
	fitted, notes, fits := s.repairPlan(after, plan)
	if !fits {
		t.Fatalf("The plan was not fitted.")
	}
	var ids []string
	for _, area := range fitted.GetAreas() {
		ids = append(ids, area.GetId())
	}
	// The website keeps its other pattern. The back end keeps its remaining child. The area without
	// patterns that the agent wrote on purpose stays.
	if !slices.Equal(ids, []string{"web", "back", "back.api", "notes"}) || !slices.Equal(fitted.GetAreas()[0].GetPaths(), []string{"web/**"}) {
		t.Fatalf("The fitted plan holds the areas %q.", ids)
	}
	if len(fitted.GetLinks()) != 1 || len(fitted.GetFlows()) != 1 || fitted.GetFlows()[0].GetId() != "order" || len(fitted.GetTour()) != 2 {
		t.Fatalf("The fitted plan keeps parts that name what is gone: %v", fitted)
	}
	for _, want := range []string{
		`The area "Job runner" lost all its files and was left out.`,
		`The area "Old importer" lost all its files and was left out.`,
		`The flow "An import" no longer fits the checkout and was left out.`,
		"2 stated connections, stops or descriptions no longer fit the checkout and were left out.",
	} {
		if !slices.Contains(notes, want) {
			t.Fatalf("The notes %q do not hold %q.", notes, want)
		}
	}
	if len(plan.GetAreas()) != 6 || len(plan.GetAreas()[0].GetPaths()) != 2 {
		t.Fatalf("The earlier plan itself was changed.")
	}
	// A back end that loses every child goes too, and a plan that loses everything does not fit.
	if fitted, _, fits := s.repairPlan(makeScan("rev3", map[string]string{"web/app.ts": "2"}), plan); !fits || len(fitted.GetAreas()) != 2 {
		t.Fatalf("An area that lost every child stayed: %v", fitted.GetAreas())
	}
	lonely := &lgtmv1.ArchitecturePlan{Name: "x", Areas: []*lgtmv1.ArchitecturePlanArea{{Id: "legacy", Paths: []string{"legacy/**"}}}}
	if _, _, fits := s.repairPlan(after, lonely); fits {
		t.Fatalf("A plan without any area left was said to fit.")
	}
	// A problem that names no part of a list cannot be repaired.
	if _, _, fits := s.repairPlan(after, &lgtmv1.ArchitecturePlan{Areas: plan.GetAreas()}); fits {
		t.Fatalf("A plan with a problem outside its lists was said to fit.")
	}
	if _, _, fits := s.repairPlan(after, nil); fits {
		t.Fatalf("No plan was said to fit.")
	}
}

func TestMessagesToTheAgentFitTheConversation(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	var added []string
	for i := 0; i < 500; i++ {
		path := strings.Repeat("d/", 100) + strings.Repeat("x", i)
		files[path], added = "1", append(added, path)
	}
	scan := makeScan(strings.Repeat("f", 40), files)
	changes := scanChanges{added: added, changed: added, deleted: added}
	var references []string
	for i := 0; i < maxAskItems; i++ {
		references = append(references, strings.Repeat("r", 2000))
	}
	question := questionMessage(strings.Repeat("q", maxAskBytes), references)
	messages := map[string]string{
		"opening": planningOpening(scan, false, scanChanges{}), "refresh opening": planningOpening(scan, true, changes),
		"refresh": refreshMessage(scan, changes), "reminder": nudgeMessage(), "question": question, "question opening": questionOpening(question),
	}
	for name, message := range messages {
		if len(message) > 32768 || message == "" {
			t.Fatalf("The %s holds %d bytes.", name, len(message))
		}
	}
	if opening := messages["refresh opening"]; !strings.Contains(opening, "1500 files") && !strings.Contains(opening, "500 files were added") {
		t.Fatalf("The refresh opening does not count the changes.")
	}
	if !strings.Contains(messages["opening"], "3 to 9 areas") || !strings.Contains(messages["opening"], "at most three levels") {
		t.Fatalf("The opening does not hold the rules of the boundaries.")
	}
}
