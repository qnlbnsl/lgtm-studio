package graph

import (
	"fmt"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The shape that a derived plan aims for, after the guidance that the agent gets.
const (
	maxTopAreas      = 9
	minTopAreas      = 3
	maxChildAreas    = 12
	minChildAreas    = 3
	derivedAreaLimit = 116
	// deepSplitFiles is the number of files above which a child area gets children of its own.
	deepSplitFiles = 150
)

// draft is one area of a derived plan while it is made.
type draft struct {
	id, label, summary string
	kind               lgtmv1.ArchitectureAreaKind
	status             lgtmv1.ArchitectureStatus
	paths              []string
	dir                *folder
	// loose is true for an area of the files directly inside a folder, without its folders.
	loose bool
	// pure is true when every file of the area has the status of the area. Only then does the
	// plan state the status, because a stated status changes what the scan says about a file.
	pure     bool
	files    int
	children []*draft
	process  *linkv1.ArchitectureScanProcess
}

// genericNames are folder names that say nothing about what the folder is for.
var genericNames = map[string]string{
	"src": "Source code", "source": "Source code", "sources": "Source code", "cmd": "Commands", "pkg": "Libraries",
	"lib": "Libraries", "libs": "Libraries", "packages": "Packages", "apps": "Applications", "app": "Application",
	"internal": "Internal code", "core": "Core", "common": "Shared code", "shared": "Shared code",
	"utils": "Utilities", "util": "Utilities", "main": "Main code",
}

// kindByName guesses the role of a folder from its name.
var kindByName = map[string]lgtmv1.ArchitectureAreaKind{
	"test": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST, "tests": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST,
	"e2e": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST, "testdata": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST,
	"fixtures": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST, "__tests__": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST,
	"docs": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION, "doc": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION,
	"documentation": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION,
	"scripts":       lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING, "tools": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING,
	"bin": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING, "hack": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING,
	"deploy": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE, "deployment": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
	"infra": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE, "infrastructure": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
	"docker": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE, "k8s": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
	"terraform": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE, "helm": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
	".github": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
	"proto":   lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT, "protos": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT,
	"contracts": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT, "contract": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT,
	"schema": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT, "schemas": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT,
	"migrations": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA, "db": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA,
	"database": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA,
	"config":   lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION, "configs": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION,
	"settings": lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION,
}

// groupOf names the area that gathers several areas of one status.
var groupOf = map[lgtmv1.ArchitectureStatus]struct {
	id, label, what string
	kind            lgtmv1.ArchitectureAreaKind
}{
	statusTest:          {"tests", "Tests", "tests", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST},
	statusDocumentation: {"documents", "Written documents", "written documents", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION},
	statusTooling:       {"tooling", "Scripts and tooling", "scripts and build tooling", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING},
	statusGenerated:     {"generated", "Generated code", "files that a tool wrote", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED},
	statusVendored:      {"vendored", "Code from other projects", "code copied from other projects", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_LIBRARY},
	statusLegacy:        {"legacy", "Legacy code", "an older implementation", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED},
	statusExperiment:    {"experiments", "Experiments and examples", "experiments and examples", lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED},
}

// slug turns a name into an identifier of an area.
func slug(name string) string {
	var sb strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_':
			sb.WriteByte(c)
		default:
			sb.WriteByte('-')
		}
	}
	out := strings.Trim(sb.String(), "-")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	if out == "" {
		out = "area"
	}
	return out
}

// DefaultPlan derives boundaries from the scan alone: one area for each process and each large
// top-level folder, with children by folder. It is the plan of a scan without an agent, and the
// starting point that the agent improves.
func DefaultPlan(scan *linkv1.ArchitectureScan) *lgtmv1.ArchitecturePlan {
	plan := &lgtmv1.ArchitecturePlan{}
	if scan == nil {
		return plan
	}
	plan.Name = rootPackageName(scan)
	root := folderTree(scan, func(f *linkv1.ArchitectureScanFile) bool { return drawnCategory(f.GetCategory()) })
	if root.files == 0 {
		plan.Summary = "The scan lists no file that can be drawn."
		return plan
	}
	d := &deriver{scan: scan, root: root, processAt: map[string]*linkv1.ArchitectureScanProcess{}, ids: map[string]bool{}, budget: derivedAreaLimit}
	for _, p := range scan.GetProcesses() {
		dir := strings.Trim(p.GetFolder(), "/")
		if dir == "" || dir == "." || root.find(dir) == nil {
			continue
		}
		if _, taken := d.processAt[dir]; !taken {
			d.processAt[dir] = p
		}
	}
	for _, p := range scan.GetPackages() {
		if d.packages == nil {
			d.packages = map[string]string{}
		}
		d.packages[strings.Trim(p.GetId(), "/")] = p.GetName()
	}

	// Choose the folders of the system view. A folder that holds most of the repository, or
	// several processes, is opened into its folders.
	type candidate struct {
		dir   *folder
		loose bool
		// depth is how many folders were opened to reach the candidate.
		depth int
	}
	// inner follows a chain of folders that each hold one folder and no file, such as
	// `src/main/java`, down to the first folder that holds a choice.
	inner := func(dir *folder) *folder {
		for dir.direct == 0 && len(dir.sub) == 1 && d.processAt[dir.path] == nil {
			dir = dir.sub[0]
		}
		return dir
	}
	open := func(dir *folder, depth int) []candidate {
		var out []candidate
		for _, s := range dir.sub {
			out = append(out, candidate{dir: s, depth: depth})
		}
		if dir.direct > 0 {
			out = append(out, candidate{dir: dir, loose: true, depth: depth})
		}
		return out
	}
	cands := open(inner(root), 0)
	for round := 0; round < 12; round++ {
		folders := 0
		for _, c := range cands {
			if !c.loose {
				folders++
			}
		}
		pick := -1
		for i, c := range cands {
			if c.loose || c.depth >= 2 || d.processAt[c.dir.path] != nil {
				continue
			}
			in := inner(c.dir)
			if len(in.sub) < 2 || d.processAt[in.path] != nil {
				continue
			}
			big := c.dir.files*100 > root.files*45
			few := folders < minTopAreas
			several := 0
			for _, s := range in.sub {
				if d.processBelow(s) != nil {
					several++
				}
			}
			if (big || few || several >= 2) && (pick < 0 || c.dir.files > cands[pick].dir.files) {
				pick = i
			}
		}
		if pick < 0 || len(cands)+len(inner(cands[pick].dir).sub) > 40 {
			break
		}
		next := append([]candidate{}, cands[:pick]...)
		next = append(next, open(inner(cands[pick].dir), cands[pick].depth+1)...)
		cands = append(next, cands[pick+1:]...)
	}

	var top []*draft
	for _, c := range cands {
		top = append(top, d.area(c.dir, c.loose, nil))
	}

	// Too many areas for one view. First gather the folders that play the same part: written
	// documents, tests, build and deployment, and what does not ship. A folder with a program
	// stays on its own.
	const (
		documentation  = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION
		tests          = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST
		tooling        = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING
		infrastructure = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE
	)
	gather := func(id, label, what string, kind lgtmv1.ArchitectureAreaKind, status lgtmv1.ArchitectureStatus, match func(a *draft) bool) {
		if len(top) <= maxTopAreas {
			return
		}
		var members, rest []*draft
		for _, a := range top {
			if a.process == nil && !a.loose && len(a.children) == 0 && match(a) {
				members = append(members, a)
			} else {
				rest = append(rest, a)
			}
		}
		if len(members) < 2 {
			return
		}
		sort.SliceStable(members, func(x, y int) bool { return members[x].files > members[y].files })
		top = append(rest, d.group(id, label, "Gathers "+plural(len(members), "folder")+" that hold "+what+": "+memberNames(members)+".", kind, status, members))
	}
	gather("documents", "Written documents", "written documents", documentation, statusDocumentation, func(a *draft) bool { return a.kind == documentation })
	gather("tests", "Tests", "tests", tests, statusTest, func(a *draft) bool { return a.kind == tests })
	if len(top) > maxTopAreas {
		build, deploy := 0, 0
		for _, a := range top {
			if a.process == nil && !a.loose {
				switch a.kind {
				case tooling:
					build++
				case infrastructure:
					deploy++
				}
			}
		}
		both := func(a *draft) bool { return a.kind == tooling || a.kind == infrastructure }
		switch {
		case build > 0 && deploy > 0:
			gather("build", "Build and deployment", "scripts, build tooling and deployment", infrastructure, statusNone, both)
		case deploy > 0:
			gather("deployment", "Deployment", "what deploys and runs the product", infrastructure, statusNone, both)
		default:
			gather("tooling", "Scripts and tooling", "scripts and build tooling", tooling, statusTooling, both)
		}
	}
	for _, status := range []lgtmv1.ArchitectureStatus{statusGenerated, statusVendored, statusLegacy, statusExperiment} {
		group := groupOf[status]
		gather(group.id, group.label, group.what, group.kind, status, func(a *draft) bool { return a.status == status })
	}

	// Still too many: the view keeps the eight heaviest areas, and one area holds the rest. The
	// folder of a program weighs twice its files, because a newcomer looks for the programs first. The area of the rest must stay small, about a tenth of the files at most,
	// or its card hides what the repository is made of: a large folder inside it changes places
	// with the smallest area of the view until it is.
	if len(top) > maxTopAreas {
		weight := func(a *draft) int {
			if a.process != nil && a.dir != nil && d.processAt[a.dir.path] == a.process {
				return a.files * 2
			}
			return a.files
		}
		order := append([]*draft{}, top...)
		sort.SliceStable(order, func(x, y int) bool {
			if wx, wy := weight(order[x]), weight(order[y]); wx != wy {
				return wx > wy
			}
			return order[x].files > order[y].files
		})
		keep := append([]*draft{}, order[:maxTopAreas-1]...)
		rest := append([]*draft{}, order[maxTopAreas-1:]...)
		for {
			held, largest, smallest := 0, 0, 0
			for i, a := range rest {
				held += a.files
				if a.files > rest[largest].files {
					largest = i
				}
			}
			for i, a := range keep {
				if a.files < keep[smallest].files {
					smallest = i
				}
			}
			if held*10 <= root.files || keep[smallest].files >= rest[largest].files {
				break
			}
			keep[smallest], rest[largest] = rest[largest], keep[smallest]
		}
		sort.SliceStable(rest, func(x, y int) bool { return rest[x].files > rest[y].files })
		top = append(keep, d.group("other", "Other folders", "Gathers "+plural(len(rest), "smaller part")+" of the repository that the view has no room for: "+memberNames(rest)+".",
			lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED, statusNone, rest))
	}
	sort.SliceStable(top, func(x, y int) bool { return top[x].files > top[y].files })

	// Children by folder, level by level, so that every area of the system view gets its children
	// before any child gets its own.
	type queued struct {
		area  *draft
		level int
	}
	var queue []queued
	var seed func(a *draft, level int)
	seed = func(a *draft, level int) {
		d.budget--
		if len(a.children) == 0 {
			queue = append(queue, queued{a, level})
			return
		}
		for _, c := range a.children {
			seed(c, level+1)
		}
	}
	for _, a := range top {
		seed(a, 1)
	}
	for at := 0; at < len(queue); at++ {
		q := queue[at]
		if q.level >= maxAreaDepth || (q.level > 1 && q.area.files <= deepSplitFiles) {
			continue
		}
		for _, c := range d.split(q.area) {
			queue = append(queue, queued{c, q.level + 1})
		}
	}

	var write func(a *draft, parent *draft)
	write = func(a *draft, parent *draft) {
		base := a.id
		if parent != nil {
			base = parent.id + "." + a.id
		}
		if len(base) > maxAreaIDBytes-4 {
			base = base[:maxAreaIDBytes-4]
		}
		a.id = base
		for k := 2; d.ids[a.id]; k++ {
			a.id = base + "-" + itoa(k)
		}
		d.ids[a.id] = true
		pa := &lgtmv1.ArchitecturePlanArea{Id: a.id, Label: a.label, Kind: a.kind, Summary: a.summary, Paths: a.paths}
		if a.pure {
			pa.Status = a.status
		}
		if parent != nil {
			pa.Parent = parent.id
		}
		plan.Areas = append(plan.Areas, pa)
		labels := map[string]int{}
		for _, c := range a.children {
			labels[c.label]++
		}
		for _, c := range a.children {
			if labels[c.label] > 1 && c.dir != nil {
				c.label += " (" + c.dir.path + ")"
			}
			write(c, a)
		}
	}
	labels := map[string]int{}
	for _, a := range top {
		labels[a.label]++
	}
	for _, a := range top {
		if labels[a.label] > 1 && a.dir != nil && a.dir.path != "" {
			a.label += " (" + a.dir.path + ")"
		}
		write(a, nil)
	}

	plan.Summary = fmt.Sprintf("%s in %s. The boundaries follow the folders of the repository, and no agent has reviewed them.",
		plural(root.files, "file"), plural(len(top), "top-level area"))
	return plan
}

// deriver holds what the making of a derived plan needs.
type deriver struct {
	scan      *linkv1.ArchitectureScan
	root      *folder
	processAt map[string]*linkv1.ArchitectureScanProcess
	packages  map[string]string
	ids       map[string]bool
	budget    int
}

// processBelow returns the first process of the scan whose folder is the folder or lies below it.
func (d *deriver) processBelow(dir *folder) *linkv1.ArchitectureScanProcess {
	if p := d.processAt[dir.path]; p != nil {
		return p
	}
	for _, p := range d.scan.GetProcesses() {
		at := strings.Trim(p.GetFolder(), "/")
		if d.processAt[at] == p && under(at, dir.path) {
			return p
		}
	}
	return nil
}

// plainNames are the plain names of folders that many repositories have.
var plainNames = map[string]string{
	"docs": "Documents", "doc": "Documents", "documentation": "Documents", "deploy": "Deployment", "deployment": "Deployment",
	"third_party": "Third-party code", "third-party": "Third-party code", "vendor": "Third-party code", "vendored": "Third-party code",
	"e2e": "End-to-end tests", "testdata": "Test data", ".github": "GitHub settings", "infra": "Infrastructure",
	"proto": "Protocol Buffers files", "protos": "Protocol Buffers files", "db": "Database", "k8s": "Kubernetes settings",
	"gen": "Generated code", "generated": "Generated code", "scripts": "Scripts", "bin": "Programs to run",
}

// memberNames lists the folders of the members of a gathered area, at most five.
func memberNames(members []*draft) string {
	var names []string
	for i, m := range members {
		if i >= 5 {
			names = append(names, itoa(len(members)-5)+" more")
			break
		}
		switch {
		case m.dir != nil && m.loose:
			names = append(names, "the files of `"+firstOf(m.dir.path, "the root")+"`")
		case m.dir != nil:
			names = append(names, "`"+m.dir.path+"`")
		default:
			names = append(names, m.label)
		}
	}
	if len(names) > 1 {
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	return strings.Join(names, "")
}

// label names a folder in plain words.
func (d *deriver) label(dir *folder) string {
	if plain, ok := plainNames[strings.ToLower(dir.name)]; ok {
		return plain
	}
	if generic, ok := genericNames[strings.ToLower(dir.name)]; ok {
		if name := d.packages[dir.path]; name != "" {
			return humanize(name)
		}
		if dir.parent != nil && dir.parent.name != "" {
			if _, also := genericNames[strings.ToLower(dir.parent.name)]; !also {
				return humanize(dir.parent.name) + " " + strings.ToLower(generic)
			}
		}
		return generic
	}
	return humanize(dir.name)
}

// languages names the most used languages of the files below a folder, at most two.
func (d *deriver) languages(dir *folder, loose bool) string {
	lines := map[string]uint32{}
	for _, f := range d.scan.GetFiles() {
		if f.GetLanguage() == "" || !drawnCategory(f.GetCategory()) || !under(f.GetPath(), dir.path) {
			continue
		}
		if loose && dirOf(f.GetPath()) != dir.path {
			continue
		}
		lines[f.GetLanguage()] += f.GetLines() + 1
	}
	names := make([]string, 0, len(lines))
	for name := range lines {
		names = append(names, name)
	}
	sort.Slice(names, func(x, y int) bool {
		if lines[names[x]] != lines[names[y]] {
			return lines[names[x]] > lines[names[y]]
		}
		return names[x] < names[y]
	})
	if len(names) > 2 {
		names = names[:2]
	}
	return strings.Join(names, " and ")
}

// area drafts the area of one folder, or of the files directly inside it.
func (d *deriver) area(dir *folder, loose bool, parent *draft) *draft {
	if loose {
		a := &draft{dir: dir, loose: true, files: dir.direct, kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION}
		if dir.path == "" {
			a.id, a.label, a.paths = "root-files", "Root files", []string{"*"}
			a.summary = "The " + plural(dir.direct, "file") + " at the root of the repository, such as manifests and settings."
		} else {
			a.id, a.label, a.paths = slug(dir.name)+"-files", d.label(dir)+" top-level files", []string{dir.path + "/*"}
			a.summary = "The " + plural(dir.direct, "file") + " directly in `" + dir.path + "`, outside its folders."
			a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED
		}
		return a
	}
	a := &draft{dir: dir, files: dir.files, paths: []string{dir.path + "/**"}, id: slug(dir.name), label: d.label(dir)}
	if parent != nil && parent.dir != nil && under(dir.path, parent.dir.path) && parent.dir.path != "" {
		a.id = slug(dir.path[len(parent.dir.path)+1:])
	}
	a.process = d.processBelow(dir)
	a.status = dir.dominant(0.7)
	a.pure = a.status != statusNone && int(a.status) < statusCount && dir.status[a.status] == dir.files
	name := strings.ToLower(dir.name)
	// lean is true when almost nothing in the folder ships, so that its kind may follow the
	// status of most of its files. The kind of an area becomes the status of its card, and hiding
	// the tests must not hide code that ships, so a folder keeps no such kind when more than one
	// file in fifty is code that ships.
	lean := dir.shippedCode*50 <= dir.files && dir.status[statusShipped]*20 <= dir.files
	// A program gives the folder its kind when the folder is the program's own, or when the
	// program's folder is most of it. A folder of many packages with one website is no website.
	own := a.process != nil && d.processAt[dir.path] == a.process
	if a.process != nil && !own {
		if at := d.root.find(strings.Trim(a.process.GetFolder(), "/")); at != nil && at.files*2 >= dir.files {
			own = true
		}
	}
	switch {
	case own:
		switch a.process.GetKind() {
		case "website", "desktop":
			a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE
		case "worker":
			a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER
		case "library":
			a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_LIBRARY
		default:
			a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE
		}
		if d.processAt[dir.path] == a.process {
			title := a.process.GetName()
			if title == "" {
				title = dir.name
			}
			a.label = humanize(title)
			if kind := a.process.GetKind(); kind != "" && kind != "library" && !strings.Contains(strings.ToLower(a.label), kind) {
				a.label += " " + kind
			}
		}
		if a.status != statusNone && dir.dominant(0.9) == statusNone {
			a.status, a.pure = statusNone, false
		}
	case lean && a.status == statusTest:
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST
	case lean && a.status == statusDocumentation:
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION
	case lean && a.status == statusTooling:
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING
	case kindByName[name] != 0:
		a.kind = kindByName[name]
	case dir.proto > 0 && (dir.proto+dir.status[statusGenerated])*2 > dir.files:
		// Contract files with the code that a tool wrote from them.
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT
	case dir.sql*2 > dir.files:
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA
	case dir.category[linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CONFIGURATION]*10 > dir.files*6:
		a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION
	default:
		for _, s := range d.scan.GetScreens() {
			if under(s.GetPath(), dir.path) {
				a.kind = lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE
				break
			}
		}
	}
	a.summary = "The folder `" + dir.path + "` with " + plural(dir.files, "file")
	if langs := d.languages(dir, false); langs != "" {
		a.summary += ", mostly " + langs
	}
	a.summary += "."
	if a.process != nil && a.process.GetEntryPath() != "" {
		a.summary += " The " + a.process.GetKind() + " process " + a.process.GetName() + " starts in `" + a.process.GetEntryPath() + "`."
	}
	if a.status != statusNone && int(a.status) < statusCount {
		a.summary += " Most of it is marked " + statusWords[a.status] + "."
	}
	return a
}

// group drafts an area that only gathers other areas.
func (d *deriver) group(id, label, summary string, kind lgtmv1.ArchitectureAreaKind, status lgtmv1.ArchitectureStatus, members []*draft) *draft {
	if len(members) > maxChildAreas {
		// More members than one board shows well: the largest keep their own area, and one
		// area holds the rest.
		members = append([]*draft{}, members...)
		sort.SliceStable(members, func(x, y int) bool { return members[x].files > members[y].files })
		rest := members[maxChildAreas-1:]
		more := &draft{id: "more", label: "Smaller folders", kind: kind}
		var names []string
		var gather func(m *draft)
		gather = func(m *draft) {
			more.paths = append(more.paths, m.paths...)
			for _, c := range m.children {
				gather(c)
			}
		}
		for _, m := range rest {
			gather(m)
			more.files += m.files
			if m.dir != nil && len(names) < 3 {
				names = append(names, "`"+firstOf(m.dir.path, ".")+"`")
			}
		}
		more.summary = "The " + plural(len(rest), "smaller folder") + " of this group, such as " + strings.Join(names, ", ") + ", with " + plural(more.files, "file") + "."
		members = append(members[:maxChildAreas-1:maxChildAreas-1], more)
	}
	g := &draft{id: id, label: label, summary: summary, kind: kind, status: status, children: members, pure: status != statusNone}
	for _, m := range members {
		g.files += m.files
		g.pure = g.pure && m.pure && m.status == status
	}
	return g
}

// split gives an area its children: the folders directly inside it. It returns the children.
func (d *deriver) split(a *draft) []*draft {
	if a.loose || a.dir == nil || a.files <= FolderThreshold || d.budget <= 0 {
		return nil
	}
	dir := a.dir
	for dir.direct == 0 && len(dir.sub) == 1 {
		dir = dir.sub[0]
	}
	// A folder whose files do not ship, inside an area that ships, is worth a child of its own.
	apart := false
	for _, s := range dir.sub {
		if st := s.dominant(0.8); st != statusNone && st != a.status {
			apart = true
		}
	}
	if len(dir.sub) < 2 || (len(dir.sub) < minChildAreas && !apart) {
		return nil
	}
	subs := append([]*folder{}, dir.sub...)
	sort.SliceStable(subs, func(x, y int) bool { return subs[x].files > subs[y].files })
	if len(subs) > maxChildAreas {
		subs = subs[:maxChildAreas]
	}
	// An area gets all of its children or none, so that no board shows one lonely child.
	if d.budget < len(subs) {
		return nil
	}
	for _, s := range subs {
		if d.budget <= 0 {
			break
		}
		c := d.area(s, false, a)
		if c.status == a.status {
			c.status = statusNone
		}
		a.children = append(a.children, c)
		d.budget--
	}
	return a.children
}
