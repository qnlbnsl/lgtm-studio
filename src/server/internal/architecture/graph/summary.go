package graph

import (
	"fmt"
	"hash/fnv"
	pathpkg "path"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The limits of what a graph says about the whole repository.
const (
	maxRecentChanges   = 200
	maxGapPaths        = 20
	maxFindingEvidence = 8
	maxFindingItems    = 12
	maxFindingsOfKind  = 15
	// largeFileLines is the number of lines above which a file of code is called very large.
	largeFileLines = 1500
)

// Info describes the graph without its content. The caller may change the copy that it gets.
func (g *Graph) Info() *lgtmv1.ArchitectureGraphInfo {
	return proto.Clone(g.info).(*lgtmv1.ArchitectureGraphInfo)
}

// Summary holds the tour, flows, entry points, screens, findings, recent changes and corrections.
// The caller may change the copy that it gets.
func (g *Graph) Summary() *lgtmv1.ArchitectureGraph {
	return proto.Clone(g.summary).(*lgtmv1.ArchitectureGraph)
}

// findChanges compares the scan with the scan of the graph before it, and with the last commit.
func (b *builder) findChanges() {
	g := b.g
	files := b.scan.GetFiles()
	type change struct {
		path, what string
		node, area int32
		// task is the index in Input.Work of the task that explains the change, or -1.
		task int32
	}
	explains := b.explainers()
	// rank orders the tasks by their newest commit between the two scans, the newest first.
	rank := func(task int32) int { return b.workRank[task] }
	var found []change
	seen := map[string]bool{}
	add := func(path, what string) {
		if seen[path] {
			return
		}
		seen[path] = true
		c := change{path: path, what: what, node: -1, area: -1, task: -1}
		if e, ok := explains[path]; ok && e.task >= 0 && what != "uncommitted" {
			c.task = e.task
		}
		if fi, ok := g.pathFile[path]; ok && what != "deleted" && g.fileNode[fi] >= 0 {
			c.node = g.fileNode[fi]
			c.area = g.areaNodeOf(c.node)
		} else if a := assignPath(g.areas, path); a >= 0 && g.areas[a].node >= 0 {
			c.area = g.areas[a].node
		}
		found = append(found, c)
	}
	if prev := b.in.Previous; prev != nil {
		old := make(map[string]string, len(prev.GetFiles()))
		for _, f := range prev.GetFiles() {
			old[f.GetPath()] = f.GetHash()
		}
		// A file that left one path and arrived at another with the same content was renamed.
		gone := map[string]string{}
		for _, f := range prev.GetFiles() {
			if _, still := g.pathFile[f.GetPath()]; !still && f.GetHash() != "" {
				gone[f.GetHash()] = f.GetPath()
			}
		}
		renamed := map[string]bool{}
		for _, f := range files {
			hash, was := old[f.GetPath()]
			switch {
			case !was:
				if from, ok := gone[f.GetHash()]; ok && f.GetHash() != "" && !renamed[from] {
					renamed[from] = true
					add(f.GetPath(), "renamed")
				} else {
					add(f.GetPath(), "added")
				}
			case hash != f.GetHash():
				add(f.GetPath(), "changed")
			}
		}
		for _, f := range prev.GetFiles() {
			if _, still := g.pathFile[f.GetPath()]; !still && !renamed[f.GetPath()] {
				add(f.GetPath(), "deleted")
			}
		}
	}
	for _, path := range b.scan.GetDirtyPaths() {
		add(path, "uncommitted")
	}
	sort.SliceStable(found, func(x, y int) bool {
		ax, ay := int32(1<<30), int32(1<<30)
		if found[x].area >= 0 {
			ax = g.pre[found[x].area]
		}
		if found[y].area >= 0 {
			ay = g.pre[found[y].area]
		}
		if ax != ay {
			return ax < ay
		}
		return found[x].path < found[y].path
	})
	// The candidates for a note: each file of product code that changed through a task, and each
	// route of such a file whose handler the commit that decides the file's task changed by its
	// lines. A file that differs from its commit has no line evidence that fits it.
	var cards []noteCard
	routes := map[int32][]int32{}
	dirty := map[string]bool{}
	for _, path := range b.scan.GetDirtyPaths() {
		dirty[path] = true
	}
	for _, c := range found {
		if c.task < 0 || c.node < 0 || c.what == "deleted" || c.what == "uncommitted" {
			continue
		}
		category := files[g.pathFile[c.path]].GetCategory()
		if !noteCategory(category) {
			if category == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST {
				if g.noteTests == nil {
					g.noteTests = map[int32]bool{}
				}
				g.noteTests[c.node] = true
			}
			continue
		}
		cards = append(cards, noteCard{node: c.node, path: c.path, what: c.what, task: c.task})
		if dirty[c.path] {
			continue
		}
		for _, r := range b.changedRoutes(c.node, c.path, b.commitSpans(explains[c.path].commit, c.path)) {
			routes[c.node] = append(routes[c.node], r)
			cards = append(cards, noteCard{node: r, path: c.path, what: "route changed", task: c.task})
		}
	}
	counts := map[int32]uint32{}
	for _, c := range found {
		if c.node >= 0 {
			for p := c.node; p >= 0; p = g.parent[p] {
				g.nchanged[p]++
			}
		}
		if c.task >= 0 {
			counts[c.task]++
			from := c.node
			if from < 0 {
				from = c.area
			}
			for p := from; p >= 0; p = g.parent[p] {
				if g.nnote[p] < 0 || rank(c.task) < rank(g.nnote[p]) {
					g.nnote[p] = c.task
				}
			}
		}
	}
	// A changed route is marked on its own card. Its file already counts on the cards around it.
	for _, c := range cards {
		if g.n[c.node].kind == kindEndpoint {
			g.nchanged[c.node], g.nnote[c.node] = 1, c.task
		}
	}
	b.chooseNoteCards(cards, rank)
	for _, c := range found {
		if len(b.changes) >= maxRecentChanges {
			break
		}
		out := &lgtmv1.ArchitectureChange{Path: c.path, Change: c.what}
		if c.task >= 0 {
			out.TaskId = g.work[c.task].TaskID
		}
		if c.node >= 0 {
			out.ItemId = g.n[c.node].id
			out.Note = g.cardNote[c.node]
		}
		if c.area >= 0 {
			out.AreaId = g.n[c.area].id
		}
		b.changes = append(b.changes, out)
		if c.node < 0 {
			continue
		}
		for _, r := range routes[c.node] {
			if len(b.changes) >= maxRecentChanges {
				break
			}
			b.changes = append(b.changes, &lgtmv1.ArchitectureChange{ItemId: g.n[r].id, Path: c.path, Change: "changed", AreaId: out.AreaId,
				TaskId: out.TaskId, Note: g.cardNote[r], Route: g.n[r].label})
		}
	}
	tasks := make([]int32, 0, len(counts))
	for task := range counts {
		tasks = append(tasks, task)
	}
	sort.Slice(tasks, func(x, y int) bool { return rank(tasks[x]) < rank(tasks[y]) })
	for _, task := range tasks {
		if len(b.work) == MaxRecentWork {
			break
		}
		w := g.work[task]
		b.work = append(b.work, &lgtmv1.ArchitectureWork{TaskId: w.TaskID, Label: w.Label, Title: w.Title, Asked: w.Asked, Done: w.Done,
			Commits: b.workCommits[task], Changes: counts[task]})
	}
}

// explanation is the task that explains the change of one path, or -1 when the newest commit that
// touched the path belongs to no task.
type explanation struct {
	task int32
	// commit is the index in the scan's list of that newest commit.
	commit int
}

// explainers links each path that a listed commit touched to the task of the newest such commit.
// The link holds only when the scan listed its commits since the commit of the previous scan, so
// that a commit in the list lies between the two scans. A task explains a path only through a
// commit that its own record names, never through a title or a time.
func (b *builder) explainers() map[string]explanation {
	g := b.g
	g.work = b.in.Work
	b.workRank = make([]int, len(g.work))
	b.workCommits = make([][]string, len(g.work))
	prev, scan := b.in.Previous, b.scan
	if prev == nil || len(g.work) == 0 || scan.GetCommitsSince() == "" || scan.GetCommitsSince() != prev.GetRevision() {
		return nil
	}
	position := make(map[string]int, len(scan.GetCommits()))
	for i, commit := range scan.GetCommits() {
		if _, seen := position[commit.GetHash()]; !seen {
			position[commit.GetHash()] = i
		}
	}
	owner := map[string]int32{}
	b.commitOwner = make([]int32, len(scan.GetCommits()))
	for task, w := range g.work {
		b.workRank[task] = len(scan.GetCommits())
		for _, hash := range w.Commits {
			at, listed := position[hash]
			if !listed {
				continue
			}
			if _, taken := owner[hash]; !taken {
				owner[hash] = int32(task)
			}
			b.workRank[task] = min(b.workRank[task], at)
		}
	}
	explains := map[string]explanation{}
	// The commits come newest first, so the newest commit that touched a path decides. A commit
	// that no task recorded leaves the path without a task, although an older one of a task
	// touched it too.
	for at, commit := range scan.GetCommits() {
		task, owned := owner[commit.GetHash()]
		if !owned {
			task = -1
		}
		b.commitOwner[at] = task
		if owned {
			b.workCommits[task] = append(b.workCommits[task], commit.GetHash())
		}
		for _, path := range commit.GetPaths() {
			if _, done := explains[path]; !done {
				explains[path] = explanation{task: task, commit: at}
			}
		}
	}
	return explains
}

// openFindings are the findings that the person did not dismiss.
func (g *Graph) openFindings() []*lgtmv1.ArchitectureFinding {
	var open []*lgtmv1.ArchitectureFinding
	for _, f := range g.findings {
		if !f.GetDismissed() {
			open = append(open, f)
		}
	}
	return open
}

// FindingKey is what a dismissal of a finding keeps: its id, and a sign of its title. A finding
// whose title changes, such as a large file that grew, is new and returns.
func FindingKey(f *lgtmv1.ArchitectureFinding) string {
	h := fnv.New32a()
	h.Write([]byte(f.GetTitle()))
	return fmt.Sprintf("%s~%08x", f.GetId(), h.Sum32())
}

// findingID makes a stable identifier of a finding from its kind and what it is about.
func findingID(kind string, about ...string) string {
	h := fnv.New32a()
	for _, a := range about {
		h.Write([]byte(a))
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%s-%08x", kind, h.Sum32())
}

// finding appends one finding and remembers the items that it names.
func (b *builder) finding(f *lgtmv1.ArchitectureFinding, nodes []int32) {
	g := b.g
	seen := map[int32]bool{}
	var kept []int32
	for _, n := range nodes {
		if n >= 0 && !seen[n] {
			seen[n] = true
			kept = append(kept, n)
		}
	}
	for i, n := range kept {
		if i < maxFindingItems {
			f.ItemIds = append(f.ItemIds, g.n[n].id)
		}
	}
	if len(f.Evidence) > maxFindingEvidence {
		f.Evidence = f.Evidence[:maxFindingEvidence]
	}
	g.findings = append(g.findings, f)
	g.findNodes = append(g.findNodes, kept)
}

// findFindings looks for what a person can act on: circles between areas, shipped code that
// leans on legacy code or on tests, calls and imports that lead nowhere, addresses that nothing
// calls, very large files, files that nothing uses, tracked private files, and a large share of
// unmapped files.
func (b *builder) findFindings() {
	g := b.g
	files := b.scan.GetFiles()
	isCode := func(k uint8) bool { return k == linkImport || k == linkCall }

	// Dependencies between areas that share a parent, from the code that ships.
	type pair struct{ a, b int32 }
	deps := map[pair]int32{}
	type lean struct {
		from, to int32
		status   lgtmv1.ArchitectureStatus
	}
	leans := map[lean][]int32{}
	linksRead := 0
	for i := range g.fedges {
		fe := &g.fedges[i]
		// A use that was matched by the spelling of its name alone is too weak for a finding.
		if fe.flags&(edgeInferred|edgeByName) != 0 || !isCode(fe.kind) || g.n[fe.from].kind != kindFile || g.n[fe.to].kind != kindFile {
			continue
		}
		if g.n[fe.from].status != statusShipped {
			continue
		}
		linksRead++
		switch s := g.n[fe.to].status; s {
		case statusLegacy, statusExperiment, statusTest:
			// Name the two items below the nearest common holder, so that the finding says
			// which part leans on which.
			x, y := fe.from, fe.to
			for g.parent[x] != g.parent[y] {
				if g.depth[x] >= g.depth[y] {
					x = g.parent[x]
				} else {
					y = g.parent[y]
				}
			}
			key := lean{from: x, to: y, status: s}
			leans[key] = append(leans[key], int32(i))
			continue
		case statusShipped:
		default:
			continue
		}
		// Climb both ends to the items below their nearest common holder.
		x, y := fe.from, fe.to
		for g.parent[x] != g.parent[y] {
			if g.depth[x] >= g.depth[y] {
				x = g.parent[x]
			} else {
				y = g.parent[y]
			}
		}
		if x != y && g.n[x].kind == kindArea && g.n[y].kind == kindArea {
			if _, ok := deps[pair{x, y}]; !ok {
				deps[pair{x, y}] = fe.first
			}
		}
	}
	b.findCycles(func(yield func(a, b, first int32)) {
		keys := make([]pair, 0, len(deps))
		for k := range deps {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(x, y int) bool {
			if keys[x].a != keys[y].a {
				return g.pre[keys[x].a] < g.pre[keys[y].a]
			}
			return g.pre[keys[x].b] < g.pre[keys[y].b]
		})
		for _, k := range keys {
			yield(k.a, k.b, deps[k])
		}
	})

	// Shipped code that depends on legacy code, on an experiment or on a test.
	leanKeys := make([]lean, 0, len(leans))
	for k := range leans {
		leanKeys = append(leanKeys, k)
	}
	sort.Slice(leanKeys, func(x, y int) bool {
		if len(leans[leanKeys[x]]) != len(leans[leanKeys[y]]) {
			return len(leans[leanKeys[x]]) > len(leans[leanKeys[y]])
		}
		if leanKeys[x].from != leanKeys[y].from {
			return g.pre[leanKeys[x].from] < g.pre[leanKeys[y].from]
		}
		if leanKeys[x].to != leanKeys[y].to {
			return g.pre[leanKeys[x].to] < g.pre[leanKeys[y].to]
		}
		return leanKeys[x].status < leanKeys[y].status
	})
	for i, k := range leanKeys {
		if i >= maxFindingsOfKind {
			break
		}
		list := leans[k]
		kind, what, advice := "legacy_import", "legacy code", "Move what is still needed into shipped code, or mark the target as shipped when it is still part of the product."
		switch k.status {
		case statusExperiment:
			what, advice = "an experiment", "Move what is still needed into shipped code, or mark the target as shipped when the product now relies on it."
		case statusTest:
			kind, what, advice = "test_imported_by_product", "test code", "Move the shared helper out of the tests, so that the product does not ship test code. When the target is no test, correct its status to shipped."
		}
		f := &lgtmv1.ArchitectureFinding{
			Id: findingID(kind, g.n[k.from].id, g.n[k.to].id, what), Kind: kind, Severity: 2,
			Title:  "Shipped code in " + g.n[k.from].label + " depends on " + what + " in " + g.n[k.to].label,
			Detail: "Shipped code in " + g.n[k.from].label + " imports or calls " + what + " in " + g.n[k.to].label + " in " + plural(len(list), "pair") + " of files. " + advice,
		}
		nodes := []int32{k.from, k.to}
		for _, fi := range list {
			fe := &g.fedges[fi]
			nodes = append(nodes, fe.from, fe.to)
			if len(f.Evidence) < maxFindingEvidence {
				f.Evidence = append(f.Evidence, g.edgeEvidence(&g.edges[fe.first])[0])
			}
		}
		b.finding(f, nodes)
	}

	// Imports that the scan could not resolve.
	if n := len(b.unresolvedImports); n > 0 {
		f := &lgtmv1.ArchitectureFinding{
			Id: findingID("unresolved_import"), Kind: "unresolved_import", Severity: 1,
			Title:  plural(n, "import") + " could not be followed",
			Detail: "The scan found these imports of the repository and could not find the files that they name. Connections through them are missing from the map. Check for a path alias or a generated file that the scan cannot see.",
		}
		var nodes []int32
		for _, u := range b.unresolvedImports {
			nodes = append(nodes, g.fileNode[u.file])
			if len(f.Evidence) < maxFindingEvidence {
				f.Evidence = append(f.Evidence, g.evidence(files[u.file].GetPath(), u.line, u.line, "Imports "+u.note+"."))
			}
		}
		b.finding(f, nodes)
	}

	// Calls of an address that no code of the checkout answers.
	if len(b.unansweredCalls) > 0 {
		calls := b.scan.GetRemoteCalls()
		byAddress := map[string][]int32{}
		var order []string
		for _, ci := range b.unansweredCalls {
			key := strings.TrimSpace(calls[ci].GetMethod() + " " + calls[ci].GetAddress())
			if _, ok := byAddress[key]; !ok {
				order = append(order, key)
			}
			byAddress[key] = append(byAddress[key], ci)
		}
		sort.SliceStable(order, func(x, y int) bool { return len(byAddress[order[x]]) > len(byAddress[order[y]]) })
		for i, key := range order {
			if i >= maxFindingsOfKind {
				break
			}
			name := key
			if name == "" {
				name = "an address that the scan could not read"
			}
			f := &lgtmv1.ArchitectureFinding{
				Id: findingID("unanswered_call", key), Kind: "unanswered_call", Severity: 2,
				Title:  "A call of " + name + " reaches no code in this repository",
				Detail: "The code calls " + name + " in " + plural(len(byAddress[key]), "place") + ", and the scan found no code that answers it. The address may be misspelled, answered by another repository, or built in a way that the scan cannot read.",
			}
			var nodes []int32
			for _, ci := range byAddress[key] {
				rc := calls[ci]
				if fi, ok := g.pathFile[rc.GetPath()]; ok {
					nodes = append(nodes, g.fileNode[fi])
				}
				if len(f.Evidence) < maxFindingEvidence {
					f.Evidence = append(f.Evidence, g.evidence(rc.GetPath(), rc.GetLine(), rc.GetLine(), "The call."))
				}
			}
			b.finding(f, nodes)
		}
	}

	// Addresses that nothing inside the repository calls, by the file that answers them.
	type quiet struct {
		file int32
		eps  []int32
	}
	var quietFiles []quiet
	quietAt := map[int32]int{}
	endpointsRead := 0
	for i, en := range g.epNode {
		if en < 0 || g.n[en].status != statusShipped {
			continue
		}
		ep := b.scan.GetEndpoints()[i]
		switch ep.GetKind() {
		case linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP,
			linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC,
			linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE:
		default:
			continue
		}
		endpointsRead++
		if lo, hi := g.edgeRangeIn(en); hi > lo || ep.GetPath() == "" {
			continue
		}
		holder := g.parent[en]
		at, ok := quietAt[holder]
		if !ok {
			at = len(quietFiles)
			quietAt[holder] = at
			quietFiles = append(quietFiles, quiet{file: holder})
		}
		quietFiles[at].eps = append(quietFiles[at].eps, en)
	}
	sort.SliceStable(quietFiles, func(x, y int) bool {
		if len(quietFiles[x].eps) != len(quietFiles[y].eps) {
			return len(quietFiles[x].eps) > len(quietFiles[y].eps)
		}
		return g.pre[quietFiles[x].file] < g.pre[quietFiles[y].file]
	})
	for i, q := range quietFiles {
		if i >= maxFindingsOfKind {
			break
		}
		f := &lgtmv1.ArchitectureFinding{
			Id: findingID("uncalled_endpoint", g.n[q.file].id), Kind: "uncalled_endpoint", Severity: 1,
			Title:  plural(len(q.eps), "address") + " in " + g.n[q.file].label + " " + isAre(len(q.eps)) + " not called from inside the repository",
			Detail: "The scan found the code that answers these addresses and no call of them in this checkout. That is expected for an address that other programs call. Otherwise the address may be unused.",
		}
		if len(q.eps) == 1 {
			f.Title = "The address " + g.n[q.eps[0]].label + " is not called from inside the repository"
		}
		nodes := []int32{q.file}
		for _, en := range q.eps {
			nodes = append(nodes, en)
			if len(f.Evidence) < maxFindingEvidence {
				f.Evidence = append(f.Evidence, g.evidence(g.n[en].path, g.n[en].line, g.n[en].line, g.n[en].label+" is answered here."))
			}
		}
		b.finding(f, nodes)
	}

	// Very large files of code that people write.
	var large []int32
	for fi, f := range files {
		fn := g.fileNode[fi]
		if fn < 0 || f.GetLines() <= largeFileLines || f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
			continue
		}
		if s := g.n[fn].status; s == statusShipped {
			large = append(large, fn)
		}
	}
	sort.SliceStable(large, func(x, y int) bool { return g.nlines[large[x]] > g.nlines[large[y]] })
	for i, fn := range large {
		if i >= maxFindingsOfKind {
			break
		}
		b.finding(&lgtmv1.ArchitectureFinding{
			Id: findingID("large_file", g.n[fn].id), Kind: "large_file", Severity: 1,
			Title:    g.n[fn].label + " has " + plural(int(g.nlines[fn]), "line"),
			Detail:   "A file of this size is hard to read and to change safely. Look for parts with their own purpose and move each into its own file.",
			Evidence: []*lgtmv1.ArchitectureEvidence{g.evidence(g.n[fn].path, 0, 0, plural(int(g.nlines[fn]), "non-blank line")+".")},
		}, []int32{fn})
	}

	// Files of shipped code that nothing uses: no other file imports or calls them, no address and
	// no entry point lies in them, and nothing marks them as a script, an example or a fixture. Go
	// imports a whole package, so a Go file counts as used when any file of its folder is used.
	used := make([]bool, len(files))
	for i := range g.edges {
		e := &g.edges[i]
		if from, to := g.n[e.from].file, g.n[e.to].file; to >= 0 && from != to {
			used[to] = true
		}
	}
	for _, en := range g.epNode {
		if en >= 0 && g.n[en].file >= 0 {
			used[g.n[en].file] = true
		}
	}
	usedFolder := map[string]bool{}
	for fi, f := range files {
		if used[fi] && f.GetLanguage() == "go" {
			usedFolder[pathpkg.Dir(f.GetPath())] = true
		}
	}
	var unused []int32
	for fi, f := range files {
		fn := g.fileNode[fi]
		if fn < 0 || used[fi] || f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE ||
			g.n[fn].status != statusShipped || g.n[fn].flags&flagEntry != 0 || f.GetSkipped() != "" || len(f.GetHints()) > 0 ||
			(f.GetLanguage() == "go" && usedFolder[pathpkg.Dir(f.GetPath())]) || runByTools(f.GetPath()) {
			continue
		}
		unused = append(unused, fn)
	}
	sort.SliceStable(unused, func(x, y int) bool { return g.n[unused[x]].path < g.n[unused[y]].path })
	for i, fn := range unused {
		if i >= maxFindingsOfKind {
			break
		}
		b.finding(&lgtmv1.ArchitectureFinding{
			Id: findingID("unused_file", g.n[fn].id), Kind: "unused_file", Severity: 1,
			Title: g.n[fn].label + " is used by nothing",
			Detail: "No other file imports or calls this file, and no address or entry point lies in it. Remove it when it is dead code, " +
				"or correct its status when something outside the code runs it, such as a script or an example.",
			Evidence: []*lgtmv1.ArchitectureEvidence{g.evidence(g.n[fn].path, 0, 0, "No file of the scan uses it.")},
		}, []int32{fn})
	}

	// Private files that Git tracks.
	var private []string
	for _, f := range files {
		if f.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE {
			private = append(private, f.GetPath())
		}
	}
	if len(private) > 0 {
		f := &lgtmv1.ArchitectureFinding{
			Id: findingID("private_file"), Kind: "private_file", Severity: 3,
			Title:  plural(len(private), "file") + " that may hold secrets " + isAre(len(private)) + " tracked by Git",
			Detail: "The names of these files suggest keys, passwords or private settings. The scan never opened them. Check that they hold no secret, and remove them from the repository and from its history when they do.",
		}
		for _, path := range private {
			if len(f.Evidence) < maxFindingEvidence {
				f.Evidence = append(f.Evidence, g.evidence(path, 0, 0, "Tracked and never opened by the scan."))
			}
		}
		b.finding(f, nil)
	}

	// A large share of code that no area claims.
	if um := g.byID["a:"+unmappedID]; um > 0 {
		code, unmapped := 0, 0
		for fi, f := range files {
			if g.fileNode[fi] < 0 || f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
				continue
			}
			code++
			if g.inside(um, g.fileNode[fi]) {
				unmapped++
			}
		}
		if code > 0 && unmapped*100 >= MaxUnassignedPercent*code {
			b.finding(&lgtmv1.ArchitectureFinding{
				Id: findingID("unmapped_share"), Kind: "unmapped_share", Severity: 2,
				Title:  plural(unmapped, "file") + " of code " + verb(unmapped, "belong") + " to no area",
				Detail: fmt.Sprintf("%d of %d files of code are not claimed by any area of the plan, so the map does not explain them. Run the analysis with the agent again, or move the files into areas.", unmapped, code),
			}, []int32{um})
		}
	}

	// What each check read. Shipped code is the code that the product runs, without tests,
	// experiments and legacy code.
	codeFiles := 0
	for fi, f := range files {
		if g.fileNode[fi] >= 0 && f.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
			codeFiles++
		}
	}
	read := []struct {
		kind, unit string
		checked    int
	}{
		{"cycle", "connections", linksRead},
		{"legacy_import", "connections", linksRead},
		{"test_imported_by_product", "connections", linksRead},
		{"unresolved_import", "imports", b.importsRead},
		{"unanswered_call", "calls", len(b.scan.GetRemoteCalls())},
		{"uncalled_endpoint", "endpoints", endpointsRead},
		{"large_file", "files", codeFiles},
		{"unused_file", "files", codeFiles},
		{"private_file", "files", len(files)},
		{"unmapped_share", "files", codeFiles},
	}

	// The findings that the person marked as not a problem stay apart while they say the same.
	dismissals := map[string]*lgtmv1.ArchitectureCorrection{}
	for _, c := range g.corrections {
		if c.GetKind() == correctDismiss {
			dismissals[c.GetText()] = c
		}
	}
	found := map[string]uint32{}
	for _, f := range g.findings {
		if c := dismissals[FindingKey(f)]; c != nil {
			f.Dismissed, f.DismissalId, c.Applied = true, c.GetId(), true
		} else {
			found[f.GetKind()]++
		}
	}
	for _, r := range read {
		g.checks = append(g.checks, &lgtmv1.ArchitectureHealthCheck{Kind: r.kind, Unit: r.unit, Checked: uint32(r.checked), Found: found[r.kind]})
	}

	// Count the findings on every item that holds a named item.
	for fi, nodes := range g.findNodes {
		if g.findings[fi].GetDismissed() {
			continue
		}
		seen := map[int32]bool{}
		for _, n := range nodes {
			for p := n; p >= 0 && !seen[p]; p = g.parent[p] {
				seen[p] = true
				g.nfindings[p]++
			}
		}
	}
}

// findCycles reports the groups of areas that depend on each other in a circle.
func (b *builder) findCycles(each func(yield func(a, b, first int32))) {
	g := b.g
	next := map[int32][]int32{}
	first := map[[2]int32]int32{}
	var order []int32
	seen := map[int32]bool{}
	each(func(a, c, edge int32) {
		next[a] = append(next[a], c)
		first[[2]int32{a, c}] = edge
		for _, n := range []int32{a, c} {
			if !seen[n] {
				seen[n] = true
				order = append(order, n)
			}
		}
	})
	sort.Slice(order, func(x, y int) bool { return g.pre[order[x]] < g.pre[order[y]] })
	// The strongly connected groups, by the method of Tarjan.
	index, low, onStack := map[int32]int{}, map[int32]int{}, map[int32]bool{}
	var stack []int32
	var groups [][]int32
	counter := 0
	var visit func(v int32)
	visit = func(v int32) {
		counter++
		index[v], low[v] = counter, counter
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range next[v] {
			if index[w] == 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var group []int32
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				group = append(group, w)
				if w == v {
					break
				}
			}
			if len(group) > 1 {
				sort.Slice(group, func(x, y int) bool { return g.pre[group[x]] < g.pre[group[y]] })
				groups = append(groups, group)
			}
		}
	}
	for _, v := range order {
		if index[v] == 0 {
			visit(v)
		}
	}
	sort.SliceStable(groups, func(x, y int) bool { return g.pre[groups[x][0]] < g.pre[groups[y][0]] })
	for i, group := range groups {
		if i >= maxFindingsOfKind {
			break
		}
		member := map[int32]bool{}
		var ids, labels []string
		for _, n := range group {
			member[n] = true
			ids = append(ids, g.n[n].id)
			labels = append(labels, g.n[n].label)
		}
		f := &lgtmv1.ArchitectureFinding{Id: findingID("cycle", ids...), Kind: "cycle", Severity: 2}
		if len(group) == 2 {
			f.Title = labels[0] + " and " + labels[1] + " depend on each other"
			f.Detail = "Code in " + labels[0] + " uses code in " + labels[1] + ", and code in " + labels[1] + " uses code in " + labels[0] + ". A change in one can break the other, and neither can be understood alone. Move the shared part into a third place that both use."
		} else {
			f.Title = plural(len(group), "area") + " depend on each other in a circle"
			f.Detail = "These areas use each other in a circle: " + strings.Join(labels, ", ") + ". A change in one can break all of them. Find the connection that points against the intended direction and turn it around, or move the shared part out."
		}
		for _, a := range group {
			for _, c := range next[a] {
				if member[c] && len(f.Evidence) < maxFindingEvidence {
					ev := g.edgeEvidence(&g.edges[first[[2]int32{a, c}]])[0]
					ev.Note = g.n[a].label + " uses " + g.n[c].label + " here."
					f.Evidence = append(f.Evidence, ev)
				}
			}
		}
		b.finding(f, group)
	}
}

// finish writes what the graph says about the whole repository.
func (b *builder) finish() {
	g := b.g
	files := b.scan.GetFiles()
	sum := &lgtmv1.ArchitectureGraph{Flows: g.flows, Findings: g.findings, RecentChanges: b.changes, RecentWork: b.work, Corrections: g.corrections, Processes: g.procs, Checks: g.checks}

	// The tour of the plan, or a tour of the most important areas.
	for i, stop := range g.plan.GetTour() {
		if i >= maxTourStops {
			break
		}
		at := g.resolve(stop.GetItem())
		if at < 0 {
			b.invalid = append(b.invalid, invalidReference{field: "tour[" + itoa(i) + "].item", value: stop.GetItem()})
			continue
		}
		title := strings.TrimSpace(stop.GetTitle())
		if title == "" {
			title = g.n[at].label
		}
		sum.Tour = append(sum.Tour, &lgtmv1.ArchitectureTourStop{ItemId: g.n[at].id, Title: title, Note: strings.TrimSpace(stop.GetNote())})
	}
	if len(g.plan.GetTour()) == 0 {
		note := g.n[0].summary
		if note == "" {
			note = "The whole repository. Each card is one area of it."
		}
		sum.Tour = append(sum.Tour, &lgtmv1.ArchitectureTourStop{ItemId: "sys", Title: g.n[0].label, Note: note})
		for _, k := range g.kids[0] {
			if len(sum.Tour) >= 6 || g.n[k].status != statusShipped {
				break
			}
			sum.Tour = append(sum.Tour, &lgtmv1.ArchitectureTourStop{ItemId: g.n[k].id, Title: g.n[k].label, Note: g.n[k].summary})
		}
	}
	b.editTour(sum.Tour)

	itemAt := func(path, symbol string) (string, bool) {
		fi, ok := g.pathFile[path]
		if !ok || g.fileNode[fi] < 0 {
			return "", false
		}
		if si := b.symbol(fi, symbol); si >= 0 {
			return g.n[g.symStart[fi]+si].id, true
		}
		return g.n[g.fileNode[fi]].id, true
	}
	for _, e := range b.scan.GetEntryPoints() {
		id, ok := itemAt(e.GetPath(), e.GetSymbol())
		if !ok {
			continue
		}
		label := e.GetLabel()
		if label == "" {
			label = e.GetSymbol()
		}
		if label == "" {
			label = baseOf(e.GetPath())
		}
		sum.EntryPoints = append(sum.EntryPoints, &lgtmv1.ArchitectureEntryPoint{ItemId: id, Kind: e.GetKind(), Label: label, Path: e.GetPath(), Line: e.GetLine()})
	}
	var screenRouter *router
	var requests screenRequests
	for _, s := range b.scan.GetScreens() {
		fi, ok := g.pathFile[s.GetPath()]
		if !ok || g.fileNode[fi] < 0 {
			continue
		}
		label := s.GetLabel()
		if label == "" {
			label = s.GetSymbol()
		}
		if label == "" {
			label = baseOf(s.GetPath())
		}
		if screenRouter == nil {
			screenRouter, requests = g.newRouter(), g.requestsByFiles()
		}
		at := g.fileNode[fi]
		walk := g.screenWalk(screenRouter, at, label)
		if walk != nil {
			nodes := make([]int32, len(walk.GetSteps()))
			for i, step := range walk.GetSteps() {
				nodes[i] = g.resolve(step.GetItemId())
			}
			b.editFlow(screenRouter, walk, nodes)
		}
		sum.Screens = append(sum.Screens, &lgtmv1.ArchitectureScreen{ItemId: g.n[at].id, Route: s.GetRoute(), Label: label, Path: s.GetPath(),
			Walkthrough: walk, Behind: g.screenBehindOf(at, requests)})
	}

	// Coverage.
	cov := &lgtmv1.ArchitectureCoverage{FilesTracked: uint32(len(files)), Partial: b.scan.GetPartial()}
	type tally struct{ files, lines uint32 }
	var byCategory [categoryCount]tally
	var unmapped []string
	um, hasUnmapped := g.byID["a:"+unmappedID]
	for fi, f := range files {
		c := int(f.GetCategory())
		if c < 0 || c >= categoryCount {
			c = 0
		}
		byCategory[c].files++
		byCategory[c].lines += f.GetLines()
		fn := g.fileNode[fi]
		if fn < 0 {
			continue
		}
		if hasUnmapped && g.inside(um, fn) {
			cov.FilesUnassigned++
			unmapped = append(unmapped, f.GetPath())
		} else {
			cov.FilesMapped++
		}
	}
	// The coverage rule's own counts, with the folders that hold unassigned product code.
	code := tallyCode(files, func(i int) (bool, bool) {
		fn := g.fileNode[i]
		return fn >= 0, fn >= 0 && hasUnmapped && g.inside(um, fn)
	})
	cov.CodeFiles, cov.CodeMapped, cov.CodeUnassigned, cov.CodeExcluded = uint32(code.CodeFiles), uint32(code.Mapped), uint32(code.Unassigned), uint32(code.Excluded)
	for _, f := range code.Folders {
		cov.UnassignedFolders = append(cov.UnassignedFolders, &lgtmv1.ArchitectureFolderCount{Folder: f.Folder, Files: uint32(f.Files)})
	}
	for c, t := range byCategory {
		if t.files == 0 {
			continue
		}
		name := "other"
		if c > 0 {
			name = strings.ToLower(strings.TrimPrefix(linkv1.ArchitectureFileCategory(c).String(), "ARCHITECTURE_FILE_CATEGORY_"))
		}
		cov.Categories = append(cov.Categories, &lgtmv1.ArchitectureCategoryCount{
			Category: name, Files: t.files, Lines: t.lines, Mapped: drawnCategory(linkv1.ArchitectureFileCategory(c)),
		})
	}
	gap := func(kind, sentence string, count int, paths []string) {
		if count == 0 {
			return
		}
		if len(paths) > maxGapPaths {
			paths = paths[:maxGapPaths]
		}
		cov.Gaps = append(cov.Gaps, &lgtmv1.ArchitectureGap{Kind: kind, Sentence: sentence, Count: uint32(count), Paths: paths})
	}
	gap("unmapped", plural(len(unmapped), "file")+" "+verb(len(unmapped), "belong")+" to no area of the plan. The area Not mapped holds them.", len(unmapped), unmapped)
	gap("ignored", "The plan leaves "+plural(len(b.ignoredFiles), "file")+" off the map.", len(b.ignoredFiles), b.ignoredFiles)
	scanHas := map[string]bool{}
	for _, sg := range b.scan.GetGaps() {
		scanHas[sg.GetKind()] = true
	}
	if !scanHas["unresolved_import"] {
		var paths []string
		seen := map[int32]bool{}
		for _, u := range b.unresolvedImports {
			if !seen[u.file] {
				seen[u.file] = true
				paths = append(paths, files[u.file].GetPath())
			}
		}
		gap("unresolved_import", plural(len(b.unresolvedImports), "import")+" of the repository could not be followed to a file.", len(b.unresolvedImports), paths)
	}
	{
		var paths []string
		seen := map[string]bool{}
		for _, ci := range b.unansweredCalls {
			if p := b.scan.GetRemoteCalls()[ci].GetPath(); !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
		gap("unresolved_call", plural(len(b.unansweredCalls), "call")+" of an address "+verb(len(b.unansweredCalls), "reach")+" no code of the checkout.", len(b.unansweredCalls), paths)
	}
	gap("unresolved_reference", plural(b.lostReferences, "use")+" of a definition "+verb(b.lostReferences, "name")+" a file that the scan does not list.", b.lostReferences, nil)
	if len(b.invalid) > 0 {
		var what []string
		for _, inv := range b.invalid {
			what = append(what, inv.field+": "+inv.value)
		}
		gap("invalid_reference", plural(len(b.invalid), "reference")+" of the plan "+verb(len(b.invalid), "name")+" nothing in the scan. The map leaves them out.", len(b.invalid), what)
	}
	for _, sg := range b.scan.GetGaps() {
		gap(sg.GetKind(), sg.GetSentence(), max(int(sg.GetCount()), 1), sg.GetPaths())
	}
	// The files and routes that still need a description, and those whose description needs a new
	// look because they changed what they offer.
	if !g.derived {
		var missing, review []string
		pending, _ := g.PendingDescriptions(maxGapPaths*50, nil)
		for _, p := range pending {
			name := p.Path
			if p.Kind == "route" {
				name = p.Item
			}
			if p.Review {
				review = append(review, name)
			} else {
				missing = append(missing, name)
			}
		}
		_, required, reviewCount := g.DescriptionProgress()
		missingCount := 0
		for _, state := range g.described {
			if state == describedNone {
				missingCount++
			}
		}
		gap("undescribed", fmt.Sprintf("%d of %d important files and routes have no plain name and description yet.",
			missingCount, required), missingCount, missing)
		if left := g.Completion().LeftOut; left > 0 {
			var paths []string
			for at, state := range g.described {
				if state == describedLeft {
					paths = append(paths, g.n[at].path)
				}
			}
			sort.Strings(paths)
			gap("description_left", fmt.Sprintf("The agent left %d of %d important files and routes without a description. They show the comment of their code.",
				left, required+left), left, paths)
		}
		gap("description_review", fmt.Sprintf("%d files and routes changed what they offer since their description was written, so it needs a new look.",
			reviewCount), reviewCount, review)
	}

	// Counts.
	counts := &lgtmv1.ArchitectureCounts{Screens: uint32(len(sum.Screens)), Flows: uint32(len(g.flows)), Findings: uint32(len(g.openFindings()))}
	for i := range g.n {
		switch g.n[i].kind {
		case kindArea:
			counts.Areas++
		case kindFile:
			counts.Files++
			counts.Lines += g.nlines[i]
		case kindSymbol:
			counts.Symbols++
		case kindEndpoint:
			counts.Endpoints++
		case kindStore:
			counts.Stores++
		case kindExternal:
			counts.Externals++
		}
	}
	for i := range g.edges {
		if g.edges[i].flags&edgeInferred != 0 {
			counts.InferredConnections++
		} else {
			counts.ObservedConnections++
		}
		if g.edges[i].flags&edgeCross != 0 {
			counts.ProcessConnections++
		}
	}
	applied := uint32(0)
	for _, ok := range b.applied {
		if ok {
			applied++
		}
	}
	g.info = &lgtmv1.ArchitectureGraphInfo{
		Id: g.id, RepositoryId: g.repositoryID, Revision: b.scan.GetRevision(), Branch: b.scan.GetBranch(),
		Dirty: b.scan.GetDirty(), DirtyFiles: uint32(len(b.scan.GetDirtyPaths())), JobId: g.jobID,
		AgentReviewed: b.in.AgentReviewed && !g.derived, Title: g.n[0].label, Summary: g.n[0].summary,
		Counts: counts, Coverage: cov, RunnerId: b.in.RunnerID, RunnerName: b.in.RunnerName, RootId: "sys", Corrections: applied,
		Blueprint: b.in.Blueprint,
	}
	if !g.derived {
		done, required, _ := g.DescriptionProgress()
		g.info.DescriptionsDone, g.info.DescriptionsRequired = uint32(done), uint32(required)
	}
	if !b.in.CreatedAt.IsZero() {
		g.info.CreatedAt = timestamppb.New(b.in.CreatedAt)
	}
	if b.in.Checkout != nil {
		g.info.Checkout = proto.Clone(b.in.Checkout).(*lgtmv1.CheckoutRef)
	}
	sum.Info = g.info
	g.summary = sum
	g.invalidReferences = b.invalid
}

// runByTools reports a file that something outside the code loads by its name, so that no import
// of the code reaches it: declarations of types, the settings of a tool, the entry file of a
// package, and pages, styles and definitions that a browser or a generator reads.
func runByTools(path string) bool {
	base := pathpkg.Base(path)
	ext := pathpkg.Ext(base)
	switch ext {
	case ".html", ".htm", ".css", ".scss", ".sass", ".less", ".proto", ".sql", ".graphql", ".gql":
		return true
	}
	switch strings.TrimSuffix(base, ext) {
	case "index", "main", "bin", "cli", "lib", "mod", "__init__", "__main__":
		return true
	}
	return strings.HasSuffix(base, ".d.ts") || strings.Contains(base, ".config.") || strings.HasPrefix(base, "setup")
}
