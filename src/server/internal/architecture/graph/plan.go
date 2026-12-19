package graph

import (
	"fmt"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The limits of a plan, as the contract states them.
const (
	maxPlanAreas        = 120
	maxPlanLinks        = 80
	maxPlanFlows        = 12
	maxFlowSteps        = 16
	minFlowSteps        = 2
	maxTourStops        = 10
	maxPlanDescriptions = 400
	maxAreaDepth        = 3
	maxAreaIDBytes      = 64
)

// unmappedID is the plan identifier of the area that holds the files that no area claims. It
// holds a character that a plan identifier may not hold, so no plan can name it.
const unmappedID = "~unmapped"

// area is one area of a plan after it was read.
type area struct {
	id      string
	parent  int32 // The index of the enclosing area, or -1 for an area of the system view.
	depth   int   // 1 for an area of the system view.
	label   string
	summary string
	details string
	// technical is the area's sentence in developer terms, when the plan gives one.
	technical string
	kind      lgtmv1.ArchitectureAreaKind
	status    lgtmv1.ArchitectureStatus // As the plan states it. It may be unspecified.
	paths     []pattern
	exclude   []pattern
	// index is the position in the plan, or -1 for the area of unclaimed files.
	index int
	node  int32
}

// validAreaID reports whether an identifier holds only letters, digits, dots, dashes and underscores.
func validAreaID(id string) bool {
	if id == "" || len(id) > maxAreaIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// readAreas reads the areas of a plan. It reports every fault as a problem, and it still returns
// areas that a graph can be built from: an area with a broken identifier is left out, an unknown
// parent makes an area of the system view, and an area that is nested too deep moves up.
func readAreas(plan *lgtmv1.ArchitecturePlan) (areas []area, byID map[string]int32, problems []Problem) {
	byID = map[string]int32{}
	parents := []string{}
	for i, pa := range plan.GetAreas() {
		field := fmt.Sprintf("areas[%d]", i)
		id := strings.TrimSpace(pa.GetId())
		if !validAreaID(id) {
			problems = append(problems, Problem{Field: field + ".id", Message: fmt.Sprintf(
				"The identifier %q is not valid. Use 1 to %d letters, digits, dots, dashes and underscores.", pa.GetId(), maxAreaIDBytes)})
			continue
		}
		if _, dup := byID[id]; dup {
			problems = append(problems, Problem{Field: field + ".id", Message: fmt.Sprintf(
				"The identifier %q is used by an earlier area. Give each area its own identifier.", id)})
			continue
		}
		a := area{
			id: id, parent: -1, depth: 1, index: i, node: -1,
			label: strings.TrimSpace(pa.GetLabel()), summary: strings.TrimSpace(pa.GetSummary()),
			details: strings.TrimSpace(pa.GetDetails()), technical: strings.TrimSpace(pa.GetTechnical()), kind: pa.GetKind(), status: pa.GetStatus(),
		}
		if a.label == "" {
			a.label = humanize(id)
		}
		for j, raw := range pa.GetPaths() {
			p, ok := compilePattern(raw)
			if !ok {
				problems = append(problems, Problem{Field: fmt.Sprintf("%s.paths[%d]", field, j), Message: fmt.Sprintf(
					"The pattern %q is not a path of the checkout. Write a path relative to the root, such as `src/server/**`.", raw)})
				continue
			}
			a.paths = append(a.paths, p)
		}
		for j, raw := range pa.GetExclude() {
			p, ok := compilePattern(raw)
			if !ok {
				problems = append(problems, Problem{Field: fmt.Sprintf("%s.exclude[%d]", field, j), Message: fmt.Sprintf(
					"The pattern %q is not a path of the checkout. Write a path relative to the root.", raw)})
				continue
			}
			a.exclude = append(a.exclude, p)
		}
		byID[id] = int32(len(areas))
		areas = append(areas, a)
		parents = append(parents, strings.TrimSpace(pa.GetParent()))
	}
	for i := range areas {
		parent := parents[i]
		if parent == "" {
			continue
		}
		field := fmt.Sprintf("areas[%d].parent", areas[i].index)
		p, ok := byID[strings.TrimPrefix(parent, "a:")]
		switch {
		case !ok:
			problems = append(problems, Problem{Field: field, Message: fmt.Sprintf(
				"The parent %q is not the identifier of an area of this plan. Name an existing area, or leave the parent empty for an area of the system view.", parent)})
		case int(p) == i:
			problems = append(problems, Problem{Field: field, Message: fmt.Sprintf(
				"The area %q names itself as its parent. Leave the parent empty for an area of the system view.", areas[i].id)})
		default:
			areas[i].parent = p
		}
	}
	// Break every circle of parents at the area that closes it.
	for i := range areas {
		seen := 0
		for p := areas[i].parent; p >= 0; p = areas[p].parent {
			seen++
			if int(p) == i || seen > len(areas) {
				problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].parent", areas[i].index), Message: fmt.Sprintf(
					"The parents of the area %q form a circle. An area cannot be inside itself.", areas[i].id)})
				areas[i].parent = -1
				break
			}
		}
	}
	setAreaDepths(areas)
	for i := range areas {
		if areas[i].depth > maxAreaDepth {
			problems = append(problems, Problem{Field: fmt.Sprintf("areas[%d].parent", areas[i].index), Message: fmt.Sprintf(
				"The area %q is nested %d levels deep. Areas nest at most %d levels: move it up, or merge it into its parent.",
				areas[i].id, areas[i].depth, maxAreaDepth)})
		}
	}
	// Move an area that is too deep up until it fits.
	for changed := true; changed; {
		changed = false
		for i := range areas {
			if areas[i].depth > maxAreaDepth && areas[i].parent >= 0 {
				areas[i].parent = areas[areas[i].parent].parent
				changed = true
			}
		}
		if changed {
			setAreaDepths(areas)
		}
	}
	return areas, byID, problems
}

// setAreaDepths writes the depth of every area from its parents.
func setAreaDepths(areas []area) {
	for i := range areas {
		depth := 1
		for p := areas[i].parent; p >= 0 && depth <= len(areas); p = areas[p].parent {
			depth++
		}
		areas[i].depth = depth
	}
}

// drawnCategory reports whether files of a category become cards. Assets, lock files and private
// files are counted in the coverage and never drawn.
func drawnCategory(category linkv1.ArchitectureFileCategory) bool {
	switch category {
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_ASSET,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_LOCK,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE:
		return false
	}
	return true
}

// The marks of a file that belongs to no area of the plan.
const (
	// notDrawn marks a file whose category is never drawn.
	notDrawn = int32(-1)
	// ignored marks a file that the plan leaves off the graph.
	ignored = int32(-2)
)

// assignPath returns the area that claims a path: the deepest area with a matching pattern, then
// the heaviest pattern, then the earliest area. It returns -1 when no area claims the path.
func assignPath(areas []area, path string) int32 {
	best, bestDepth, bestWeight := int32(-1), 0, -1
	for i := range areas {
		a := &areas[i]
		if a.depth < bestDepth || len(a.paths) == 0 {
			continue
		}
		weight := matchAny(a.paths, path)
		if weight < 0 {
			continue
		}
		if a.depth == bestDepth && weight <= bestWeight {
			continue
		}
		if matchAny(a.exclude, path) >= 0 {
			continue
		}
		best, bestDepth, bestWeight = int32(i), a.depth, weight
	}
	return best
}

// assignFiles gives every file of the scan its area. The result holds, for each file, the index
// of its area, len(areas) for a drawn file that no area claims, or one of the marks above.
func assignFiles(scan *linkv1.ArchitectureScan, areas []area, ignore []pattern) []int32 {
	out := make([]int32, len(scan.GetFiles()))
	for i, f := range scan.GetFiles() {
		switch {
		case !drawnCategory(f.GetCategory()):
			out[i] = notDrawn
		case excludable(f) && matchAny(ignore, f.GetPath()) >= 0:
			// An ignore pattern leaves only what the scan marks as not product code off the map.
			out[i] = ignored
		default:
			a := assignPath(areas, f.GetPath())
			if a < 0 {
				a = int32(len(areas))
			}
			out[i] = a
		}
	}
	return out
}

// compilePatterns compiles the patterns that are valid and drops the others.
func compilePatterns(raw []string) []pattern {
	var out []pattern
	for _, r := range raw {
		if p, ok := compilePattern(r); ok {
			out = append(out, p)
		}
	}
	return out
}

// folder is one folder of the checkout with what lies below it.
type folder struct {
	path   string
	name   string
	parent *folder
	sub    []*folder
	subBy  map[string]*folder
	// names are the files directly inside the folder.
	names []string
	// files and lines count every file below the folder, and direct counts the files directly inside.
	files, lines, direct int
	// status counts the files below the folder by their status.
	status [statusCount]int
	// category counts the files below the folder by their category.
	category [categoryCount]int
	// shippedCode counts the files of code below the folder that ship.
	shippedCode int
	sql         int
	proto       int
}

const (
	statusCount   = 9
	categoryCount = 12
)

// folderTree builds the tree of folders from the files of a scan. A file is left out when keep
// returns false for it.
func folderTree(scan *linkv1.ArchitectureScan, keep func(*linkv1.ArchitectureScanFile) bool) *folder {
	root := &folder{subBy: map[string]*folder{}}
	last, lastDir := root, ""
	for _, f := range scan.GetFiles() {
		if keep != nil && !keep(f) {
			continue
		}
		path := f.GetPath()
		dir := dirOf(path)
		node := last
		if dir != lastDir {
			node = root
			rest := dir
			for rest != "" {
				seg := rest
				if i := strings.IndexByte(rest, '/'); i >= 0 {
					seg, rest = rest[:i], rest[i+1:]
				} else {
					rest = ""
				}
				next := node.subBy[seg]
				if next == nil {
					next = &folder{name: seg, parent: node, subBy: map[string]*folder{}}
					if node.path == "" {
						next.path = seg
					} else {
						next.path = node.path + "/" + seg
					}
					node.subBy[seg] = next
					node.sub = append(node.sub, next)
				}
				node = next
			}
			last, lastDir = node, dir
		}
		node.names = append(node.names, baseOf(path))
		node.direct++
		status := scanStatus(f)
		category := int(f.GetCategory())
		if category < 0 || category >= categoryCount {
			category = 0
		}
		for up := node; up != nil; up = up.parent {
			up.files++
			up.lines += int(f.GetLines())
			up.status[status]++
			up.category[category]++
			if status == statusShipped && f.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
				up.shippedCode++
			}
			switch f.GetLanguage() {
			case "sql":
				up.sql++
			case "proto":
				up.proto++
			}
		}
	}
	var order func(*folder)
	order = func(d *folder) {
		sort.Slice(d.sub, func(i, j int) bool { return d.sub[i].name < d.sub[j].name })
		sort.Strings(d.names)
		for _, s := range d.sub {
			order(s)
		}
	}
	order(root)
	return root
}

// find returns the folder of a path, or nil.
func (d *folder) find(path string) *folder {
	node := d
	for path != "" && node != nil {
		seg := path
		if i := strings.IndexByte(path, '/'); i >= 0 {
			seg, path = path[:i], path[i+1:]
		} else {
			path = ""
		}
		node = node.subBy[seg]
	}
	return node
}

// dominant returns the status that most files below the folder share, when at least the given
// share of them has it and it is not the shipped status. It returns the unspecified status otherwise.
func (d *folder) dominant(share float64) lgtmv1.ArchitectureStatus {
	if d.files == 0 {
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_UNSPECIFIED
	}
	for s := 2; s < statusCount; s++ {
		if float64(d.status[s]) >= share*float64(d.files) {
			return lgtmv1.ArchitectureStatus(s)
		}
	}
	return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_UNSPECIFIED
}

// scanStatus is the status that the scan alone gives a file: from its category first, then from
// the hints that its path or its content shows.
func scanStatus(f *linkv1.ArchitectureScanFile) lgtmv1.ArchitectureStatus {
	switch f.GetCategory() {
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST:
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TEST
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_GENERATED:
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_GENERATED
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_VENDORED:
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_VENDORED
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION:
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_DOCUMENTATION
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TOOLING:
		return lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TOOLING
	}
	found := lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_SHIPPED
	rank := 0
	for _, hint := range f.GetHints() {
		var s lgtmv1.ArchitectureStatus
		r := 0
		switch hint {
		case "generated":
			s, r = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_GENERATED, 5
		case "deprecated":
			s, r = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY, 4
		case "experiment", "example":
			s, r = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_EXPERIMENT, 3
		case "fixture", "mock":
			s, r = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TEST, 2
		case "script":
			s, r = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TOOLING, 1
		}
		if r > rank {
			found, rank = s, r
		}
	}
	return found
}

// humanize turns the name of a folder, a package or an identifier into a plain name: its words
// in lower case with a capital first letter.
func humanize(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimLeft(name, "@._-")
	var words []string
	start := 0
	flush := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(name[start:end]))
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '-' || c == '_' || c == '.' || c == ' ':
			flush(i)
			start = i + 1
		case c >= 'A' && c <= 'Z' && i > start && name[i-1] >= 'a' && name[i-1] <= 'z':
			flush(i)
			start = i
		}
	}
	flush(len(name))
	if len(words) == 0 {
		return name
	}
	out := strings.Join(words, " ")
	return strings.ToUpper(out[:1]) + out[1:]
}

// plural writes a count with its noun, such as "1 file" and "3 files".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	if strings.HasSuffix(noun, "y") && !strings.HasSuffix(noun, "ay") && !strings.HasSuffix(noun, "ey") {
		return fmt.Sprintf("%d %sies", n, noun[:len(noun)-1])
	}
	if strings.HasSuffix(noun, "s") || strings.HasSuffix(noun, "ch") {
		return fmt.Sprintf("%d %ses", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// isAre returns the form of "to be" that fits a count.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// verb returns a regular verb in the form that fits a count: "1 call reaches", "2 calls reach".
func verb(n int, base string) string {
	if n != 1 {
		return base
	}
	if strings.HasSuffix(base, "ch") || strings.HasSuffix(base, "s") {
		return base + "es"
	}
	return base + "s"
}
