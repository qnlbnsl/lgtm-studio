package graph

import (
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// describe gives every item its status, its process and the name and the sentence that the scan
// or the plan has for it.
func (b *builder) describe() {
	g := b.g
	files := b.scan.GetFiles()

	title := strings.TrimSpace(g.plan.GetName())
	if title == "" {
		title = rootPackageName(b.scan)
	}
	if title == "" {
		title = "Repository"
	}
	g.n[0].label = title
	g.n[0].summary = strings.TrimSpace(g.plan.GetSummary())
	if b.in.AgentReviewed && !g.derived {
		g.n[0].by = byAgent
	}

	// The plan may state the status of an area. A stated status also holds for the areas inside
	// it that state none. Only a stated status can change what the scan says about a file: the
	// kind of an area, and the look of its folder, are too weak for that.
	stated := make([]lgtmv1.ArchitectureStatus, len(g.areas))
	for depth := 1; depth <= maxAreaDepth; depth++ {
		for i := range g.areas {
			a := &g.areas[i]
			if a.depth != depth || a.node < 0 {
				continue
			}
			stated[i] = a.status
			if stated[i] == statusNone && a.parent >= 0 {
				stated[i] = stated[a.parent]
			}
		}
	}

	g.proc = make([]int16, len(g.n))
	for i := range g.proc {
		g.proc[i] = -1
	}
	folderStatus := map[int32]*[statusCount]int{}
	for fi, fn := range g.fileNode {
		if fn < 0 {
			continue
		}
		f := files[fi]
		s := scanStatus(f)
		if s == statusShipped {
			if an := g.areaNodeOf(fn); an > 0 && g.n[an].ref >= 0 && int(g.n[an].ref) < len(stated) && stated[g.n[an].ref] != statusNone {
				s = stated[g.n[an].ref]
			}
		}
		g.n[fn].status = s
		g.n[fn].summary = fileSummary(f)
		proc := b.process(f.GetProcess())
		g.proc[fn] = proc
		for p := g.parent[fn]; p > 0; p = g.parent[p] {
			counts := folderStatus[p]
			if counts == nil {
				counts = &[statusCount]int{}
				folderStatus[p] = counts
			}
			counts[s]++
		}
		for si := range f.GetSymbols() {
			sn := g.symStart[fi] + int32(si)
			g.n[sn].status = s
			g.proc[sn] = proc
		}
	}
	// fromFiles is the status that the files below a holder give it: the one that all of them
	// share, or the most common one when none of them ships. A holder with a file that ships and
	// a file that does not has no status of its own.
	fromFiles := func(i int32) lgtmv1.ArchitectureStatus {
		counts := folderStatus[i]
		if counts == nil || counts[statusShipped] > 0 {
			if counts != nil {
				others := 0
				for s := 2; s < statusCount; s++ {
					others += counts[s]
				}
				if others == 0 {
					return statusShipped
				}
			}
			return statusNone
		}
		best := statusNone
		for s := 2; s < statusCount; s++ {
			if counts[s] > 0 && (best == statusNone || counts[s] > counts[best]) {
				best = lgtmv1.ArchitectureStatus(s)
			}
		}
		return best
	}
	// The status of an area is the one that the plan states, or the one that its kind implies, or
	// the firm status of the area around it, or the one that its files give it. An area with
	// none of these ships.
	firm := make([]bool, len(g.areas))
	for depth := 1; depth <= maxAreaDepth; depth++ {
		for i := range g.areas {
			a := &g.areas[i]
			if a.depth != depth || a.node < 0 {
				continue
			}
			s := a.status
			if s == statusNone {
				switch a.kind {
				case lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST:
					s = statusTest
				case lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING:
					s = statusTooling
				case lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION:
					s = statusDocumentation
				}
			}
			if s == statusNone && a.parent >= 0 && firm[a.parent] {
				s = g.n[g.areas[a.parent].node].status
			}
			firm[i] = s != statusNone
			if s == statusNone {
				s = fromFiles(a.node)
			}
			if s == statusNone {
				s = statusShipped
			}
			g.n[a.node].status = s
		}
	}
	// A folder has the status that its files give it, or the status of its area.
	for i := range g.n {
		if g.n[i].kind != kindFolder {
			continue
		}
		if s := fromFiles(int32(i)); s != statusNone {
			g.n[i].status = s
		} else {
			g.n[i].status = g.n[g.areaNodeOf(int32(i))].status
		}
	}
	for i, en := range g.epNode {
		if en < 0 {
			continue
		}
		ep := b.scan.GetEndpoints()[i]
		if p := g.parent[en]; g.n[p].kind == kindFile {
			g.n[en].status = g.n[p].status
			g.proc[en] = g.proc[p]
		}
		if ep.GetProcess() != "" {
			g.proc[en] = b.process(ep.GetProcess())
		}
		if g.n[en].summary == "" && ep.GetSymbol() != "" && ep.GetPath() != "" {
			g.n[en].summary = "Answered by " + ep.GetSymbol() + " in " + baseOf(ep.GetPath()) + "."
		}
	}
	for i, sn := range g.storeNode {
		if sn >= 0 {
			g.n[sn].summary = storeSummary(b.scan.GetStores()[i])
		}
	}
	for i, xn := range g.extNode {
		if xn >= 0 {
			g.n[xn].summary = externalSummary(b.scan.GetExternals()[i])
		}
	}

	// The names and the sentences that the plan gives single items.
	for i, d := range g.plan.GetDescriptions() {
		if i >= maxPlanDescriptions {
			break
		}
		at := g.resolve(d.GetItem())
		if at < 0 {
			b.invalid = append(b.invalid, invalidReference{field: "descriptions[" + itoa(i) + "].item", value: d.GetItem()})
			continue
		}
		if label := strings.TrimSpace(d.GetLabel()); label != "" {
			g.n[at].label = label
		}
		if summary := strings.TrimSpace(d.GetSummary()); summary != "" {
			g.n[at].summary = summary
		}
		if b.planned == nil {
			b.planned = map[int32]int{}
		}
		b.planned[at] = i
		if b.in.AgentReviewed && !g.derived {
			g.n[at].by = byAgent
		}
	}
	b.applyDescriptions()
}

// rootPackageName returns the name of the package that the root of the checkout declares.
func rootPackageName(scan *linkv1.ArchitectureScan) string {
	for _, p := range scan.GetPackages() {
		if (p.GetId() == "" || p.GetId() == ".") && p.GetName() != "" {
			return humanize(p.GetName())
		}
	}
	return ""
}

// fileSummary is the sentence of a file: the first sentence of its leading comment, or the
// names that it defines.
func fileSummary(f *linkv1.ArchitectureScanFile) string {
	if doc := strings.TrimSpace(f.GetDoc()); doc != "" {
		return doc
	}
	var names []string
	more := 0
	for pass := 0; pass < 2 && len(names) == 0; pass++ {
		more = 0
		for _, s := range f.GetSymbols() {
			if pass == 0 && !s.GetExported() || s.GetReceiver() != "" || s.GetName() == "" {
				continue
			}
			if len(names) < 3 {
				names = append(names, s.GetName())
			} else {
				more++
			}
		}
	}
	switch {
	case len(names) == 0:
		return ""
	case more > 0:
		return "Defines " + strings.Join(names, ", ") + " and " + itoa(more) + " more."
	case len(names) == 1:
		return "Defines " + names[0] + "."
	default:
		return "Defines " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + "."
	}
}

// storeSummary is the sentence of a store, from the uses that the scan found.
func storeSummary(st *linkv1.ArchitectureScanStore) string {
	kind := st.GetKind()
	if kind == "" {
		kind = "store"
	}
	kind = strings.ToUpper(kind[:1]) + kind[1:]
	reads, writes := 0, 0
	for _, a := range st.GetAccesses() {
		if a.GetWrite() {
			writes++
		} else {
			reads++
		}
	}
	if int(st.GetAccessCount()) > len(st.GetAccesses()) {
		return kind + " that the code uses in " + plural(int(st.GetAccessCount()), "place") + "."
	}
	switch {
	case reads == 0 && writes == 0:
		return kind + " that no code of the scan uses."
	case writes == 0:
		return kind + " that the code reads in " + plural(reads, "place") + " and never writes."
	case reads == 0:
		return kind + " that the code writes in " + plural(writes, "place") + " and never reads."
	}
	return kind + " that the code reads in " + plural(reads, "place") + " and writes in " + plural(writes, "place") + "."
}

// externalSummary is the sentence of something outside the repository.
func externalSummary(x *linkv1.ArchitectureScanExternal) string {
	what := "Service"
	switch x.GetKind() {
	case "package":
		what = "Package"
	case "host":
		what = "Host"
	case "program":
		what = "Program"
	}
	count := int(x.GetUseCount())
	if count < len(x.GetUses()) {
		count = len(x.GetUses())
	}
	out := what + " outside the repository, used in " + plural(count, "place") + "."
	if x.GetDevelopmentOnly() {
		out += " Only tests and tooling use it."
	}
	return out
}

// order finishes the tree: it marks the entries, counts files and lines, gives folders and areas
// their process, sorts the cards of every item so that entry points come first, and numbers the items.
func (b *builder) order() {
	g := b.g
	files := b.scan.GetFiles()
	count := len(g.n)
	g.level = make([]int32, count)
	for i := range g.n {
		g.level[i] = int32(i)
		if p := g.parent[i]; p > 0 && g.n[p].kind == kindFile {
			g.level[i] = p
		}
	}
	if len(g.proc) < count {
		grown := make([]int16, count)
		copy(grown, g.proc)
		for i := len(g.proc); i < count; i++ {
			grown[i] = -1
		}
		g.proc = grown
	}

	// Entries.
	g.ent = make([]uint8, count)
	mark := func(path, symbol string, bit uint8) {
		fi, ok := g.pathFile[path]
		if !ok || g.fileNode[fi] < 0 {
			return
		}
		fn := g.fileNode[fi]
		g.ent[fn] |= bit
		g.n[fn].flags |= flagEntry
		if si := b.symbol(fi, symbol); si >= 0 {
			g.n[g.symStart[fi]+si].flags |= flagEntry
			g.ent[g.symStart[fi]+si] |= bit
		}
	}
	for _, e := range b.scan.GetEntryPoints() {
		bit := uint8(entOther)
		switch e.GetKind() {
		case "screen":
			bit = entScreen
		case "server":
			bit = entServer
		case "program":
			bit = entProgram
		}
		mark(e.GetPath(), e.GetSymbol(), bit)
	}
	for _, s := range b.scan.GetScreens() {
		mark(s.GetPath(), s.GetSymbol(), entScreen)
	}
	for _, p := range b.scan.GetProcesses() {
		bit := uint8(entProgram)
		if p.GetKind() == "server" {
			bit = entServer
		}
		mark(p.GetEntryPath(), "", bit)
	}
	for _, en := range g.epNode {
		if en >= 0 {
			g.ent[en] |= entEndpoint
			if p := g.parent[en]; p > 0 {
				g.ent[p] |= entEndpoint
			}
		}
	}

	// Counts, entries and processes of everything that holds files.
	g.nfiles = make([]uint32, count)
	g.nlines = make([]uint32, count)
	g.nchanged = make([]uint32, count)
	g.nnote = make([]int32, count)
	for i := range g.nnote {
		g.nnote[i] = -1
	}
	g.nfindings = make([]uint32, count)
	seen := make([]int16, count)
	for i := range seen {
		seen[i] = -3
	}
	// known counts, for each holder, the files whose process the scan knows.
	known := make([]int32, count)
	for fi, fn := range g.fileNode {
		if fn < 0 {
			continue
		}
		lines := files[fi].GetLines()
		proc := g.proc[fn]
		g.nfiles[fn], g.nlines[fn] = 1, lines
		for p := g.parent[fn]; p >= 0; p = g.parent[p] {
			g.nfiles[p]++
			g.nlines[p] += lines
			g.ent[p] |= g.ent[fn]
			if proc >= 0 {
				known[p]++
				switch seen[p] {
				case -3:
					seen[p] = proc
				case proc:
				default:
					seen[p] = -2
				}
			}
		}
	}
	for i := range g.n {
		switch g.n[i].kind {
		case kindArea, kindFolder:
			// A holder runs in a process when most of its files do and none runs in another.
			if seen[i] >= 0 && uint32(known[i])*2 > g.nfiles[i] {
				g.proc[i] = seen[i]
			}
			if g.ent[i]&(entScreen|entServer|entProgram|entOther) != 0 {
				g.n[i].flags |= flagEntry
			}
			if g.n[i].kind == kindFolder && g.n[i].summary == "" {
				g.n[i].summary = "Folder with " + plural(int(g.nfiles[i]), "file") + "."
			}
		case kindSymbol:
			if g.n[i].endLine >= g.n[i].line {
				g.nlines[i] = g.n[i].endLine - g.n[i].line + 1
			}
		}
	}

	// How connected each file is.
	g.degree = make([]uint32, count)
	for i := range g.edges {
		from, to := g.level[g.edges[i].from], g.level[g.edges[i].to]
		if from != to {
			g.degree[from]++
			g.degree[to]++
		}
	}

	// A file that shares its name with another card of the same board is named with its folder.
	for i := range g.kids {
		if g.n[i].kind == kindFile || len(g.kids[i]) < 2 {
			continue
		}
		names := map[string]int{}
		for _, k := range g.kids[i] {
			names[g.n[k].label]++
		}
		for _, k := range g.kids[i] {
			n := &g.n[k]
			if n.kind == kindFile && n.by == byScan && names[n.label] > 1 && n.flags&flagCorrected == 0 {
				if dir := dirOf(n.path); dir != "" && !strings.Contains(n.label, "/") {
					n.label = baseOf(dir) + "/" + n.label
				}
			}
		}
	}

	for i := range g.kids {
		kids := g.kids[i]
		if len(kids) < 2 {
			continue
		}
		keys := make(map[int32][4]int64, len(kids))
		for _, k := range kids {
			keys[k] = b.rank(k)
		}
		sort.Slice(kids, func(x, y int) bool {
			kx, ky := keys[kids[x]], keys[kids[y]]
			for j := range kx {
				if kx[j] != ky[j] {
					return kx[j] < ky[j]
				}
			}
			return g.n[kids[x]].id < g.n[kids[y]].id
		})
	}
	sort.Slice(g.sats, func(x, y int) bool {
		a, c := g.sats[x], g.sats[y]
		if g.n[a].kind != g.n[c].kind {
			return g.n[a].kind < g.n[c].kind
		}
		if g.degree[a] != g.degree[c] {
			return g.degree[a] > g.degree[c]
		}
		return g.n[a].id < g.n[c].id
	})

	// Number the items in the order of the tree.
	g.pre = make([]int32, count)
	g.end = make([]int32, count)
	g.byPre = make([]int32, 0, count)
	var walk func(i int32)
	walk = func(i int32) {
		g.pre[i] = int32(len(g.byPre))
		g.byPre = append(g.byPre, i)
		for _, k := range g.kids[i] {
			walk(k)
		}
		if i == 0 {
			for _, k := range g.sats {
				walk(k)
			}
		}
		g.end[i] = int32(len(g.byPre))
	}
	walk(0)
}

// areaKindOrder is the order of the kinds of area on a board: what a person meets first comes first.
var areaKindOrder = map[lgtmv1.ArchitectureAreaKind]int64{
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE:      0,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE:        1,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER:         2,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_FEATURE:        3,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA:           4,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONTRACT:       5,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_LIBRARY:        6,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED:    7,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_CONFIGURATION:  8,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE: 9,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING:        10,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TEST:           11,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION:  12,
}

// rank is the place of a card on the board of its parent. A smaller rank comes first: shipped
// code before the rest, then screens, servers, programs and other entries, then the kind of card.
func (b *builder) rank(i int32) [4]int64 {
	g := b.g
	n := &g.n[i]
	var key [4]int64
	switch {
	case n.kind == kindArea && g.areas[n.ref].id == unmappedID:
		key[0] = 3
	case n.status != statusShipped:
		key[0] = 1
	}
	ent := g.ent[i]
	switch {
	case ent&entScreen != 0:
		key[1] = 0
	case ent&entServer != 0:
		key[1] = 1
	case ent&entProgram != 0:
		key[1] = 2
	case ent&entOther != 0:
		key[1] = 3
	case ent&entEndpoint != 0:
		key[1] = 4
	default:
		key[1] = 6
	}
	switch n.kind {
	case kindArea:
		key[2] = 0
		key[3] = areaKindOrder[g.areas[n.ref].kind]*1000 + int64(g.areas[n.ref].index)
	case kindFolder:
		key[2] = 1
		key[3] = -int64(g.nfiles[i])
	case kindFile:
		key[2] = 2
		key[3] = -int64(g.degree[i])
	case kindEndpoint:
		key[1], key[2], key[3] = 0, 0, int64(n.line)
	case kindSymbol:
		key[2], key[3] = 1, int64(n.line)
		switch {
		case n.flags&flagEntry != 0:
			key[1] = 0
		case n.flags&flagExported != 0:
			key[1] = 1
		default:
			key[1] = 2
		}
	}
	return key
}
