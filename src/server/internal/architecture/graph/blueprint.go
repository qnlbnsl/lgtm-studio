package graph

import (
	"fmt"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The parity work of 2026-12-18 adds blueprints, after Floorplan: a map that the dedicated agent
// plans from a specification before any code exists. A blueprint has no scan, so its plan is
// checked for structure only. Its areas name no paths, and its links, flows and tour name only
// its own areas.

// BlueprintScan is the scan that a blueprint is built from: it holds no file.
func BlueprintScan() *linkv1.ArchitectureScan { return &linkv1.ArchitectureScan{} }

// CheckBlueprint checks the plan of a blueprint. Problems make the plan unusable. Warnings are
// advice for the agent.
func CheckBlueprint(plan *lgtmv1.ArchitecturePlan) (problems []Problem, warnings []string) {
	if plan == nil {
		return []Problem{{Field: "plan", Message: "The plan is missing. Submit a blueprint with at least one area."}}, nil
	}
	if strings.TrimSpace(plan.GetName()) == "" {
		problems = append(problems, Problem{Field: "name", Message: "The name is empty. Give the planned product a name."})
	}
	if len(plan.GetAreas()) == 0 {
		problems = append(problems, Problem{Field: "areas", Message: "The blueprint has no area. Give it 3 to 9 planned parts for the system view."})
	}
	limit := func(field string, have, most int, what string) {
		if have > most {
			problems = append(problems, Problem{Field: field, Message: fmt.Sprintf("The blueprint has %d %s. The limit is %d: merge or remove some.", have, what, most)})
		}
	}
	limit("areas", len(plan.GetAreas()), maxPlanAreas, "areas")
	limit("links", len(plan.GetLinks()), maxPlanLinks, "links")
	limit("flows", len(plan.GetFlows()), maxPlanFlows, "flows")
	limit("tour", len(plan.GetTour()), maxTourStops, "tour stops")
	if len(plan.GetIgnore()) > 0 {
		problems = append(problems, Problem{Field: "ignore", Message: "A blueprint has no files to leave off. Leave ignore empty."})
	}
	if len(plan.GetDescriptions()) > 0 {
		problems = append(problems, Problem{Field: "descriptions", Message: "A blueprint has no files or routes to describe. Put what a part does in the summary of its area."})
	}

	areas, byID, structural := readAreas(plan)
	problems = append(problems, structural...)
	top := 0
	for i := range areas {
		a := &areas[i]
		raw := plan.GetAreas()[a.index]
		field := fmt.Sprintf("areas[%d]", a.index)
		if len(raw.GetPaths()) > 0 || len(raw.GetExclude()) > 0 {
			problems = append(problems, Problem{Field: field + ".paths", Message: fmt.Sprintf(
				"The area %q names paths, but no code exists yet. Leave paths and exclude empty in a blueprint.", a.id)})
		}
		if strings.TrimSpace(raw.GetLabel()) == "" {
			problems = append(problems, Problem{Field: field + ".label", Message: fmt.Sprintf("The label is empty. Give the planned part %q a plain name of two to five words.", a.id)})
		}
		if a.summary == "" {
			problems = append(problems, Problem{Field: field + ".summary", Message: fmt.Sprintf("The summary is empty. Say in one sentence what the planned part %q will be responsible for.", a.id)})
		}
		if reason := CheckTechnical(a.summary, a.technical); reason != "" {
			problems = append(problems, Problem{Field: field + ".technical", Message: reason})
		}
		if a.parent < 0 {
			top++
		}
	}
	if len(areas) > 0 && (top < minTopAreas || top > maxTopAreas) {
		warnings = append(warnings, fmt.Sprintf("The system view has %d planned parts. It reads best with %d to %d.", top, minTopAreas, maxTopAreas))
	}

	// A reference of a blueprint names one of its own areas, by its identifier or as `a:` and the
	// identifier. Nothing else exists to name.
	known := func(reference string) bool {
		id := strings.TrimPrefix(strings.TrimSpace(reference), "a:")
		_, ok := byID[id]
		return ok
	}
	unknown := func(field, value string) {
		problems = append(problems, Problem{Field: field, Message: fmt.Sprintf(
			"%q names no planned part. Use the identifier of an area of this blueprint.", value)})
	}
	for i, l := range plan.GetLinks() {
		field := fmt.Sprintf("links[%d]", i)
		if !known(l.GetFrom()) {
			unknown(field+".from", l.GetFrom())
		}
		if !known(l.GetTo()) {
			unknown(field+".to", l.GetTo())
		}
		if strings.TrimSpace(l.GetFrom()) != "" && strings.TrimPrefix(strings.TrimSpace(l.GetFrom()), "a:") == strings.TrimPrefix(strings.TrimSpace(l.GetTo()), "a:") {
			problems = append(problems, Problem{Field: field + ".to", Message: "The link joins a part with itself. Name two different parts."})
		}
		if strings.TrimSpace(l.GetReason()) == "" {
			problems = append(problems, Problem{Field: field + ".reason", Message: "A planned link needs a reason. Say in one sentence why the two parts will talk to each other."})
		}
	}
	flowIDs := map[string]bool{}
	for i, f := range plan.GetFlows() {
		field := fmt.Sprintf("flows[%d]", i)
		if n := len(f.GetSteps()); n < minFlowSteps || n > maxFlowSteps {
			problems = append(problems, Problem{Field: field + ".steps", Message: fmt.Sprintf("The flow has %d steps. A flow has %d to %d steps.", n, minFlowSteps, maxFlowSteps)})
		}
		if id := strings.TrimSpace(f.GetId()); id != "" {
			if flowIDs[id] {
				problems = append(problems, Problem{Field: field + ".id", Message: fmt.Sprintf("The identifier %q is used by an earlier flow. Give each flow its own identifier.", id)})
			}
			flowIDs[id] = true
		}
		if strings.TrimSpace(f.GetTitle()) == "" {
			warnings = append(warnings, field+".title is empty. Give the flow a title that says what happens.")
		}
		for j, step := range f.GetSteps() {
			if !known(step.GetItem()) {
				unknown(fmt.Sprintf("%s.steps[%d].item", field, j), step.GetItem())
			}
		}
	}
	for i, stop := range plan.GetTour() {
		if !known(stop.GetItem()) {
			unknown(fmt.Sprintf("tour[%d].item", i), stop.GetItem())
		}
	}
	if strings.TrimSpace(plan.GetSummary()) == "" {
		warnings = append(warnings, "summary is empty. Say in one or two sentences what the planned product will do.")
	}
	return problems, warnings
}
