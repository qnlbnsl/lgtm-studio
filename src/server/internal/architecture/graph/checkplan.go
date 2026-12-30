package graph

import (
	"fmt"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// CheckPlan checks a plan against a scan. Problems make the plan unusable. Warnings are advice
// for the agent, such as a large share of files that no area claims.
func CheckPlan(scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) (problems []Problem, warnings []string) {
	if plan == nil {
		return []Problem{{Field: "plan", Message: "The plan is missing. Submit a plan with at least one area."}}, nil
	}
	if scan == nil {
		return []Problem{{Field: "plan", Message: "No scan exists to check the plan against. Start an analysis first."}}, nil
	}
	if len(plan.GetAreas()) == 0 {
		problems = append(problems, Problem{Field: "areas", Message: "The plan has no area. Give it 3 to 9 areas for the system view."})
	}
	limit := func(field string, have, most int, what string) {
		if have > most {
			problems = append(problems, Problem{Field: field, Message: fmt.Sprintf("The plan has %d %s. The limit is %d: merge or remove some.", have, what, most)})
		}
	}
	limit("areas", len(plan.GetAreas()), maxPlanAreas, "areas")
	limit("links", len(plan.GetLinks()), maxPlanLinks, "links")
	limit("flows", len(plan.GetFlows()), maxPlanFlows, "flows")
	limit("tour", len(plan.GetTour()), maxTourStops, "tour stops")
	limit("descriptions", len(plan.GetDescriptions()), maxPlanDescriptions, "descriptions")

	areas, _, structural := readAreas(plan)
	problems = append(problems, structural...)

	scan = sourceContracts(scan)
	all := folderTree(scan, nil)
	files := scan.GetFiles()

	// Every pattern must claim at least one file of the scan.
	for i := range areas {
		a := &areas[i]
		for j := range a.paths {
			p := &a.paths[j]
			matched := false
			for _, f := range files {
				if p.match(f.GetPath()) {
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			message := fmt.Sprintf("The pattern %q matches no file of the scan.", p.raw)
			if near := nearestPath(all, p.raw); near != "" {
				message += fmt.Sprintf(" The nearest existing path is %q.", near)
			} else {
				message += " Look up the folders with the overview, and write the path from the root of the checkout."
			}
			problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].paths[%d]", a.index, indexOfPattern(plan.GetAreas()[a.index].GetPaths(), p.raw, j)), Message: message})
		}
	}

	// References need the items of a graph, so build one from the plan as it stands. The build
	// reports every reference that names nothing.
	for i, l := range plan.GetLinks() {
		if strings.TrimSpace(l.GetReason()) == "" {
			problems = append(problems, Problem{Field: fmt.Sprintf("links[%d].reason", i), Message: "A stated link needs a reason. Say in one sentence why the connection exists although the scan did not find it."})
		}
		if strings.TrimSpace(l.GetFrom()) != "" && strings.TrimSpace(l.GetFrom()) == strings.TrimSpace(l.GetTo()) {
			problems = append(problems, Problem{Field: fmt.Sprintf("links[%d].to", i), Message: "The link joins an item with itself. Name two different items."})
		}
	}
	flowIDs := map[string]bool{}
	for i, f := range plan.GetFlows() {
		if n := len(f.GetSteps()); n < minFlowSteps || n > maxFlowSteps {
			problems = append(problems, Problem{Field: fmt.Sprintf("flows[%d].steps", i), Message: fmt.Sprintf(
				"The flow has %d steps. A flow has %d to %d steps.", n, minFlowSteps, maxFlowSteps)})
		}
		if id := strings.TrimSpace(f.GetId()); id != "" {
			if flowIDs[id] {
				problems = append(problems, Problem{Field: fmt.Sprintf("flows[%d].id", i), Message: fmt.Sprintf("The identifier %q is used by an earlier flow. Give each flow its own identifier.", id)})
			}
			flowIDs[id] = true
		}
		if strings.TrimSpace(f.GetTitle()) == "" {
			warnings = append(warnings, fmt.Sprintf("flows[%d].title is empty. Give the flow a title that says what happens.", i))
		}
	}
	if len(structural) == 0 {
		g, err := Build(Input{Scan: scan, Plan: plan, AgentReviewed: true})
		if err == nil {
			// The plan's descriptions pass the same checks as those of architecture_describe. One that
			// fails does not count, and the item stays among those that still need a description.
			refused := make([]int, 0, len(g.planRefused))
			for index := range g.planRefused {
				refused = append(refused, index)
			}
			sort.Ints(refused)
			for _, index := range refused {
				warnings = append(warnings, fmt.Sprintf("descriptions[%d] (%s) does not count: %s", index,
					plan.GetDescriptions()[index].GetItem(), g.planRefused[index]))
			}
			for _, inv := range g.invalidReferences {
				switch {
				case strings.HasPrefix(inv.field, "descriptions["):
					warnings = append(warnings, fmt.Sprintf("%s names %q, which is not in the scan. The description is ignored.", inv.field, inv.value))
				case strings.HasSuffix(inv.field, ".item") || strings.HasSuffix(inv.field, ".from") || strings.HasSuffix(inv.field, ".to"):
					message := fmt.Sprintf("%q names nothing in the scan or in the plan. Use an area identifier of this plan, a path of the checkout, or an item identifier from a lookup.", inv.value)
					if near := nearestPath(all, inv.value); near != "" && near != inv.value {
						message += fmt.Sprintf(" The nearest existing path is %q.", near)
					}
					problems = append(problems, Problem{Field: inv.field, Message: message})
				}
			}
		}
	}

	// Advice.
	if strings.TrimSpace(plan.GetName()) == "" {
		warnings = append(warnings, "name is empty. Give the product a name.")
	}
	if strings.TrimSpace(plan.GetSummary()) == "" {
		warnings = append(warnings, "summary is empty. Say in one or two sentences what the product does.")
	}
	top, children := 0, map[int32]int{}
	for i := range areas {
		if areas[i].parent < 0 {
			top++
		} else {
			children[areas[i].parent]++
		}
		// Every area states its responsibility in a name and a sentence, as Floorplan requires a label.
		if areas[i].summary == "" {
			problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].summary", areas[i].index), Message: fmt.Sprintf("The summary is empty. Say in one sentence what the area %q is responsible for.", areas[i].id)})
		}
		if reason := CheckTechnical(areas[i].summary, areas[i].technical); reason != "" {
			problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].technical", areas[i].index), Message: reason})
		}
		if strings.TrimSpace(plan.GetAreas()[areas[i].index].GetLabel()) == "" {
			problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].label", areas[i].index), Message: fmt.Sprintf("The label is empty. Give the area %q a plain name of two to five words.", areas[i].id)})
		}
	}
	for i := range areas {
		if n := children[int32(i)]; n > maxChildAreas {
			warnings = append(warnings, fmt.Sprintf("areas[%d] (%s) has %d children. A board reads best with %d to %d cards: group some of them.", areas[i].index, areas[i].id, n, minChildAreas, maxChildAreas))
		}
		if len(areas[i].paths) == 0 && children[int32(i)] == 0 {
			warnings = append(warnings, fmt.Sprintf("areas[%d] (%s) has no path and no child, so it will be empty. Give it paths, or remove it.", areas[i].index, areas[i].id))
		}
	}
	assigned := assignFiles(scan, areas, compilePatterns(plan.GetIgnore()))
	code, unclaimed, drawn := 0, 0, 0
	perTop := map[int32]int{}
	var examples []string
	for i, a := range assigned {
		if a < 0 {
			continue
		}
		drawn++
		isCode := files[i].GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
		if isCode {
			code++
		}
		if int(a) == len(areas) {
			if isCode {
				unclaimed++
				if len(examples) < 5 {
					examples = append(examples, files[i].GetPath())
				}
			}
			continue
		}
		t := a
		for areas[t].parent >= 0 {
			t = areas[t].parent
		}
		perTop[t]++
	}
	_ = examples
	// Coverage is a condition of the plan, as in Floorplan: less than a tenth of the product code may
	// stay outside every area. The refusal names the folders, so the next attempt can place them.
	coverage := tallyCode(files, func(i int) (bool, bool) {
		return assigned[i] >= 0, int(assigned[i]) == len(areas)
	})
	if !coverage.CoverageOK() {
		problems = append(problems, Problem{Field: CoverageField, Message: fmt.Sprintf(
			"%s At most %d%% may stay outside every area. Unassigned code by folder: %s. Add these folders to the paths of an area, or add an area for them. An ignore pattern leaves off only examples, fixtures, mocks, scripts and migrations.",
			coverage.CoverageSentence(), MaxUnassignedPercent-1, coverage.FolderList(10))})
	} else if coverage.Unassigned > 0 {
		warnings = append(warnings, coverage.CoverageSentence()+" They will be drawn as Not mapped. By folder: "+coverage.FolderList(5)+".")
	}
	if drawn >= 20 {
		if top > maxTopAreas {
			warnings = append(warnings, fmt.Sprintf("The system view has %d areas. It reads best with %d to %d: nest some areas inside others.", top, minTopAreas, maxTopAreas))
		}
		if top > 0 && top < minTopAreas {
			warnings = append(warnings, fmt.Sprintf("The system view has %d areas. It reads best with %d to %d: split the largest area.", top, minTopAreas, maxTopAreas))
		}
		for t := range areas {
			n := perTop[int32(t)]
			if top > 1 && n*10 > drawn*7 {
				warnings = append(warnings, fmt.Sprintf("areas[%d] (%s) holds %d of %d files, which is most of the repository. Split it into areas with their own responsibility.", areas[t].index, areas[t].id, n, drawn))
			}
		}
	}
	for i, raw := range plan.GetIgnore() {
		p, ok := compilePattern(raw)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("ignore[%d] (%q) is not a path pattern and is ignored.", i, raw))
			continue
		}
		matched := false
		for _, f := range files {
			if p.match(f.GetPath()) {
				matched = true
				break
			}
		}
		if !matched {
			warnings = append(warnings, fmt.Sprintf("ignore[%d] (%q) matches no file of the scan.", i, raw))
			continue
		}
		kept := 0
		for _, f := range files {
			if p.match(f.GetPath()) && !excludable(f) {
				kept++
			}
		}
		if kept > 0 {
			warnings = append(warnings, fmt.Sprintf("ignore[%d] (%q) matches %d files of product code. An ignore pattern cannot hide product code, so they stay on the map and need an area.", i, raw, kept))
		}
	}
	return problems, warnings
}

// indexOfPattern returns the position, in the raw patterns of an area, of a compiled pattern.
func indexOfPattern(raw []string, cleaned string, fallback int) int {
	for i, r := range raw {
		if cleanPattern(r) == cleaned {
			return i
		}
	}
	return fallback
}

// editDistance counts the single-character edits that turn one name into another, without
// regard to case. It stops counting above the limit.
func editDistance(a, b string, limit int) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if d := len(a) - len(b); d > limit || -d > limit {
		return limit + 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// nearestPath offers the existing path that is nearest to a pattern or a reference that matched
// nothing. It follows the written folders as far as they exist, then looks for a name that is
// spelled almost the same, then for a folder of the same name elsewhere in the checkout.
func nearestPath(root *folder, written string) string {
	p := cleanPattern(written)
	for _, prefix := range []string{"f:", "d:", "s:"} {
		p = strings.TrimPrefix(p, prefix)
	}
	if i := strings.IndexAny(p, "#:"); i > 0 {
		p = p[:i]
	}
	var segs []string
	for _, seg := range strings.Split(p, "/") {
		if strings.ContainsAny(seg, "*?") {
			break
		}
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) == 0 {
		return ""
	}
	at := root
	for i, seg := range segs {
		last := i == len(segs)-1
		if next := at.subBy[seg]; next != nil {
			at = next
			continue
		}
		if last {
			for _, name := range at.names {
				if name == seg {
					return strings.TrimPrefix(at.path+"/"+name, "/")
				}
			}
		}
		// The name does not exist here. Look for one that is spelled almost the same.
		limit := max(1, len(seg)/3)
		best, bestDistance := "", limit+1
		var bestFolder *folder
		for _, s := range at.sub {
			if d := editDistance(s.name, seg, limit); d < bestDistance {
				best, bestDistance, bestFolder = s.name, d, s
			}
		}
		if last {
			for _, name := range at.names {
				if d := editDistance(name, seg, limit); d < bestDistance {
					best, bestDistance, bestFolder = name, d, nil
				}
			}
		}
		if best != "" {
			if bestFolder == nil {
				return strings.TrimPrefix(at.path+"/"+best, "/")
			}
			// Go on below the corrected folder with the rest of what was written.
			at = bestFolder
			continue
		}
		// Look for a folder of this name anywhere, and take the shallowest. The last name may
		// also be a file.
		var found *folder
		file := ""
		var walk func(d *folder)
		walk = func(d *folder) {
			if last && file == "" {
				for _, name := range d.names {
					if strings.EqualFold(name, seg) {
						file = strings.TrimPrefix(d.path+"/"+name, "/")
					}
				}
			}
			for _, s := range d.sub {
				if strings.EqualFold(s.name, seg) && (found == nil || strings.Count(s.path, "/") < strings.Count(found.path, "/")) {
					found = s
				}
				walk(s)
			}
		}
		walk(root)
		if found != nil {
			at = found
			continue
		}
		if file != "" {
			return file
		}
		break
	}
	return at.path
}
