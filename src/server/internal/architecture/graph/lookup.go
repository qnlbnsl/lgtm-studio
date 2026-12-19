package graph

import (
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The limits of the text of one lookup.
const (
	lookupFooterBytes = 320
	lookupLineBytes   = 1200
	lookupSymbols     = 40
	lookupNeighbors   = 40
)

// pager cuts a long answer into pages of at most MaxLookupBytes at the ends of lines. It writes
// every line to learn the number of pages, and it keeps only the lines of the page that was asked for.
type pager struct {
	want  uint32
	limit int
	page  uint32
	size  int
	out   strings.Builder
}

func (p *pager) line(parts ...string) {
	n := 1
	for _, s := range parts {
		n += len(s)
	}
	if n > lookupLineBytes {
		joined := strings.Join(parts, "")
		cut := lookupLineBytes - 8
		for cut > 0 && joined[cut]&0xC0 == 0x80 {
			cut--
		}
		parts = []string{joined[:cut], " ..."}
		n = cut + 5
	}
	if p.size+n > p.limit && p.size > 0 {
		p.page++
		p.size = 0
	}
	if p.page == p.want {
		for _, s := range parts {
			p.out.WriteString(s)
		}
		p.out.WriteByte('\n')
	}
	p.size += n
}

func (p *pager) finish() string {
	pages := p.page + 1
	if p.want >= pages {
		return "Page " + itoa(int(p.want)) + " does not exist. This answer has " + plural(int(pages), "page") + ", and the first page is page 0.\n"
	}
	if pages > 1 {
		p.out.WriteString("\n[Page " + itoa(int(p.want)) + " of pages 0 to " + itoa(int(pages-1)) + ".")
		if p.want+1 < pages {
			p.out.WriteString(" Ask for page " + itoa(int(p.want+1)) + " to read on.")
		}
		p.out.WriteString("]\n")
	}
	return p.out.String()
}

// Lookup answers one lookup of the agent as text of at most MaxLookupBytes. A long answer has
// pages. Every fact in it comes from the scan unless its line says that it is inferred.
func (g *Graph) Lookup(lookup *linkv1.ArchitectureLookup) string {
	p := &pager{want: lookup.GetPage(), limit: MaxLookupBytes - lookupFooterBytes}
	switch lookup.GetKind() {
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW:
		g.lookupOverview(p, lookup.GetQuery())
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND:
		g.lookupFind(p, lookup.GetQuery())
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW:
		g.lookupShow(p, firstOf(lookup.GetItem(), lookup.GetQuery()))
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH:
		g.lookupPath(p, lookup.GetItem(), lookup.GetTo())
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES:
		g.lookupFiles(p, firstOf(lookup.GetItem(), lookup.GetQuery()))
	default:
		p.line("The lookup names no kind. Use overview, find, show, path or files.")
	}
	return p.finish()
}

func firstOf(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// place writes a path with its line.
func place(path string, line uint32) string {
	if path == "" {
		return "(no file)"
	}
	if line == 0 {
		return path
	}
	return path + ":" + itoa(int(line))
}

// kindWord is the kind of an item in lower case.
func kindWord(kind lgtmv1.ArchitectureItemKind) string {
	return strings.ToLower(strings.TrimPrefix(kind.String(), "ARCHITECTURE_ITEM_KIND_"))
}

// basisWord is how a connection is known, in lower case.
func basisWord(basis lgtmv1.ArchitectureBasis) string {
	return strings.ToLower(strings.TrimPrefix(basis.String(), "ARCHITECTURE_BASIS_"))
}

// linkWord is the kind of a connection in lower case.
func linkWord(kind lgtmv1.ArchitectureLinkKind) string {
	return strings.ToLower(strings.TrimPrefix(kind.String(), "ARCHITECTURE_LINK_KIND_"))
}

// partsText writes the parts of a bundle, such as "3 remote calls, 12 imports".
func partsText(bd *bundle) string {
	var out []string
	for _, k := range kindByRank {
		if c := bd.observed[k] + bd.inferred[k]; c > 0 {
			out = append(out, kindCount(k, c))
		}
	}
	return strings.Join(out, ", ")
}

// overviewSections are the parts of the overview, in order.
var overviewSections = []string{"summary", "processes", "tree", "entries", "connections", "endpoints", "stores", "externals", "gaps"}

func (g *Graph) lookupOverview(p *pager, section string) {
	section = strings.ToLower(strings.TrimSpace(section))
	known := false
	for _, s := range overviewSections {
		if s == section {
			known = true
		}
	}
	rev := g.revision
	if len(rev) > 12 {
		rev = rev[:12]
	}
	p.line("ARCHITECTURE OVERVIEW of revision ", rev, ", branch ", firstOf(g.scan.GetBranch(), "(detached)"), ".")
	p.line("Every line is a fact that the scan observed in the source, unless the line says inferred.")
	if g.derived {
		p.line("The areas (a:...) below were derived from the folders. No plan of an agent exists yet.")
	}
	p.line("Sections: ", strings.Join(overviewSections, ", "), ". Ask for one section with its name as the query.")
	if section != "" && section != "all" && !known {
		p.line("The section \"", section, "\" does not exist. Here is the whole overview.")
	}
	for _, s := range overviewSections {
		if known && s != section {
			continue
		}
		p.line("")
		switch s {
		case "summary":
			g.overviewSummary(p)
		case "processes":
			g.overviewProcesses(p)
		case "tree":
			g.overviewTree(p, !known)
		case "entries":
			g.overviewEntries(p, !known)
		case "connections":
			g.overviewConnections(p, !known)
		case "endpoints":
			g.overviewEndpoints(p, !known)
		case "stores":
			g.overviewStores(p, !known)
		case "externals":
			g.overviewExternals(p, !known)
		case "gaps":
			g.overviewGaps(p)
		}
	}
}

func (g *Graph) overviewSummary(p *pager) {
	c := g.info.GetCounts()
	cov := g.info.GetCoverage()
	p.line("== summary ==")
	p.line("name: ", g.n[0].label)
	if g.n[0].summary != "" {
		p.line("summary: ", g.n[0].summary)
	}
	p.line("files: ", itoa(int(cov.GetFilesTracked())), " tracked, ", itoa(int(c.GetFiles())), " drawn, ", itoa(int(cov.GetFilesUnassigned())), " in no area. lines: ", itoa(int(c.GetLines())), ".")
	var cats []string
	for _, cc := range cov.GetCategories() {
		cats = append(cats, cc.GetCategory()+" "+itoa(int(cc.GetFiles())))
	}
	p.line("files by category: ", strings.Join(cats, ", "), ".")
	p.line("definitions: ", itoa(int(c.GetSymbols())), ". endpoints: ", itoa(int(c.GetEndpoints())), ". stores: ", itoa(int(c.GetStores())),
		". externals: ", itoa(int(c.GetExternals())), ". screens: ", itoa(int(c.GetScreens())), ".")
	p.line("connections: ", itoa(int(c.GetObservedConnections())), " observed, ", itoa(int(c.GetInferredConnections())), " inferred, ",
		itoa(int(c.GetProcessConnections())), " between processes.")
	if g.scan.GetPartial() {
		p.line("The scan stopped at a limit, so it is partial. See the section gaps.")
	}
	if g.scan.GetDirty() {
		p.line("The checkout held ", plural(len(g.scan.GetDirtyPaths()), "uncommitted file"), " when it was scanned.")
	}
}

func (g *Graph) overviewProcesses(p *pager) {
	p.line("== processes (", itoa(len(g.scan.GetProcesses())), ") ==")
	if len(g.scan.GetProcesses()) == 0 {
		p.line("The scan found no program that runs on its own.")
	}
	for _, pr := range g.scan.GetProcesses() {
		p.line(pr.GetId(), "  kind ", firstOf(pr.GetKind(), "unknown"), "  name ", pr.GetName(), "  folder ", firstOf(pr.GetFolder(), "(root)"),
			"  starts at ", place(pr.GetEntryPath(), pr.GetEntryLine()))
	}
}

func (g *Graph) overviewTree(p *pager, brief bool) {
	p.line("== tree: folders with their files, lines, languages and what does not ship ==")
	root := folderTree(g.scan, nil)
	langs := map[*folder]map[string]int{}
	last, lastDir := root, ""
	for _, f := range g.scan.GetFiles() {
		if f.GetLanguage() == "" {
			continue
		}
		dir := dirOf(f.GetPath())
		if dir != lastDir {
			last, lastDir = root.find(dir), dir
		}
		for up := last; up != nil; up = up.parent {
			m := langs[up]
			if m == nil {
				m = map[string]int{}
				langs[up] = m
			}
			m[f.GetLanguage()]++
		}
	}
	maxDepth, minFiles := 5, 8
	if brief {
		maxDepth, minFiles = 3, 20
	}
	// listed says whether a folder at a depth gets its own line. The first two levels always do.
	listed := func(s *folder, depth int) bool { return depth <= maxDepth && (depth <= 2 || s.files >= minFiles) }
	p.line("A folder that is not listed is small or deep. Use files with its parent to see it.")
	var walk func(d *folder, depth int)
	walk = func(d *folder, depth int) {
		if depth > 0 {
			var parts []string
			m := langs[d]
			names := make([]string, 0, len(m))
			for name := range m {
				names = append(names, name)
			}
			sort.Slice(names, func(x, y int) bool {
				if m[names[x]] != m[names[y]] {
					return m[names[x]] > m[names[y]]
				}
				return names[x] < names[y]
			})
			for i, name := range names {
				if i >= 3 {
					break
				}
				parts = append(parts, name+" "+itoa(m[name]))
			}
			var other []string
			for s := 2; s < statusCount; s++ {
				if d.status[s] > 0 {
					other = append(other, statusWords[s]+" "+itoa(d.status[s]))
				}
			}
			text := strings.Repeat("  ", depth-1) + d.path + "/  " + plural(d.files, "file") + ", " + plural(d.lines, "line")
			if len(parts) > 0 {
				text += "  [" + strings.Join(parts, ", ") + "]"
			}
			if len(other) > 0 {
				text += "  {" + strings.Join(other, ", ") + "}"
			}
			hidden := 0
			for _, s := range d.sub {
				if listed(s, depth+1) {
					continue
				}
				hidden++
			}
			if hidden > 0 {
				text += "  (+" + plural(hidden, "folder") + " not listed)"
			}
			p.line(text)
		} else if d.direct > 0 {
			p.line("(root)  ", plural(d.direct, "file"), " directly in the root")
		}
		for _, s := range d.sub {
			if listed(s, depth+1) {
				walk(s, depth+1)
			}
		}
	}
	walk(root, 0)
}

func (g *Graph) overviewEntries(p *pager, brief bool) {
	entries, screens := g.scan.GetEntryPoints(), g.scan.GetScreens()
	p.line("== entries: where processes start and work enters (", itoa(len(entries)), ") ==")
	limit := len(entries)
	if brief && limit > 60 {
		limit = 60
	}
	for _, e := range entries[:limit] {
		p.line(firstOf(e.GetKind(), "entry"), "  ", firstOf(e.GetLabel(), e.GetSymbol()), "  ", place(e.GetPath(), e.GetLine()), "  ", e.GetSymbol())
	}
	if limit < len(entries) {
		p.line("(", itoa(len(entries)-limit), " more. Ask for the section entries.)")
	}
	p.line("== screens (", itoa(len(screens)), ") ==")
	limit = len(screens)
	if brief && limit > 60 {
		limit = 60
	}
	for _, s := range screens[:limit] {
		p.line(firstOf(s.GetRoute(), "(no route)"), "  ", firstOf(s.GetLabel(), s.GetSymbol()), "  ", place(s.GetPath(), s.GetLine()))
	}
	if limit < len(screens) {
		p.line("(", itoa(len(screens)-limit), " more. Ask for the section entries.)")
	}
}

// topFolderOf returns the function that names the top folder of a path: its first folder, or
// its first two folders when the first one holds much of the repository.
func (g *Graph) topFolderOf() func(path string) string {
	first := map[string]int{}
	total := 0
	for _, f := range g.scan.GetFiles() {
		path := f.GetPath()
		if i := strings.IndexByte(path, '/'); i > 0 {
			first[path[:i]]++
		}
		total++
	}
	return func(path string) string {
		i := strings.IndexByte(path, '/')
		if i < 0 {
			return "(root)"
		}
		if first[path[:i]]*10 >= total*3 {
			if j := strings.IndexByte(path[i+1:], '/'); j > 0 {
				return path[:i+1+j]
			}
		}
		return path[:i]
	}
}

func (g *Graph) overviewConnections(p *pager, brief bool) {
	p.line("== connections between top folders (observed) ==")
	top := g.topFolderOf()
	keyOf := map[int32]string{}
	name := func(n int32) string {
		if k, ok := keyOf[n]; ok {
			return k
		}
		k := top(g.n[n].path)
		keyOf[n] = k
		return k
	}
	type pair struct{ a, b string }
	sums := map[pair]*bundle{}
	for i := range g.fedges {
		fe := &g.fedges[i]
		if fe.flags&edgeInferred != 0 || g.n[fe.from].kind != kindFile || g.n[fe.to].kind != kindFile {
			continue
		}
		key := pair{name(fe.from), name(fe.to)}
		if key.a == key.b {
			continue
		}
		bd := sums[key]
		if bd == nil {
			bd = &bundle{}
			sums[key] = bd
		}
		bd.observed[fe.kind] += fe.count
		bd.total += fe.count
		bd.crossing += fe.crossing
	}
	keys := make([]pair, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(x, y int) bool {
		if sums[keys[x]].total != sums[keys[y]].total {
			return sums[keys[x]].total > sums[keys[y]].total
		}
		if keys[x].a != keys[y].a {
			return keys[x].a < keys[y].a
		}
		return keys[x].b < keys[y].b
	})
	limit := len(keys)
	if brief && limit > 60 {
		limit = 60
	}
	for _, k := range keys[:limit] {
		text := k.a + " -> " + k.b + "  " + itoa(int(sums[k].total)) + "  (" + partsText(sums[k]) + ")"
		if bd := sums[k]; bd.crossing > 0 && bd.crossing*5 >= bd.total {
			text += "  crosses process"
		}
		p.line(text)
	}
	if limit < len(keys) {
		p.line("(", itoa(len(keys)-limit), " more pairs. Ask for the section connections.)")
	}
	if len(keys) == 0 {
		p.line("The scan found no connection between two top folders.")
	}
	stated := 0
	for i := range g.edges {
		if g.edges[i].flags&edgeInferred != 0 {
			stated++
		}
	}
	if stated > 0 {
		p.line("== stated connections (inferred, not observed) ==")
		for i := range g.edges {
			e := &g.edges[i]
			if e.flags&edgeInferred == 0 {
				continue
			}
			st := g.stated[e.aux]
			who := "agent"
			if st.person {
				who = "person"
			}
			p.line("inferred by ", who, ": ", g.n[e.from].id, " -> ", g.n[e.to].id, "  ", linkWord(lgtmv1.ArchitectureLinkKind(e.kind)), "  ", st.label, "  reason: ", st.reason)
		}
	}
}

func (g *Graph) overviewEndpoints(p *pager, brief bool) {
	eps := g.scan.GetEndpoints()
	p.line("== endpoints: addresses that the code answers, with their callers (", itoa(len(eps)), ") ==")
	limit := len(eps)
	if brief && limit > 80 {
		limit = 80
	}
	for i, ep := range eps[:limit] {
		en := g.epNode[i]
		text := "e:" + ep.GetId()
		if ep.GetPath() != "" {
			text += "  answered at " + place(ep.GetPath(), ep.GetLine())
			if ep.GetSymbol() != "" {
				text += " by " + ep.GetSymbol()
			}
		} else {
			text += "  declared at " + place(ep.GetDeclaredPath(), ep.GetDeclaredLine()) + ", no code that answers found"
		}
		if ep.GetProcess() != "" {
			text += "  process " + ep.GetProcess()
		}
		if en >= 0 {
			lo, hi := g.edgeRangeIn(en)
			text += "  callers " + itoa(hi-lo)
			for j := lo; j < hi && j < lo+3; j++ {
				e := &g.edges[g.ein[j]]
				text += "  " + place(g.n[e.from].path, e.line)
			}
		}
		p.line(text)
	}
	if limit < len(eps) {
		p.line("(", itoa(len(eps)-limit), " more. Ask for the section endpoints.)")
	}
	if n := len(g.scan.GetRemoteCalls()); n > 0 {
		unanswered := 0
		for _, rc := range g.scan.GetRemoteCalls() {
			if rc.GetEndpointId() == "" && rc.GetHost() == "" {
				unanswered++
			}
		}
		p.line("remote calls in the source: ", itoa(n), ", of which ", itoa(unanswered), " reach no endpoint of this checkout.")
		most, shown := 40, 0
		if brief {
			most = 10
		}
		for _, rc := range g.scan.GetRemoteCalls() {
			if rc.GetEndpointId() != "" || rc.GetHost() != "" {
				continue
			}
			if shown++; shown > most {
				p.line("(", itoa(unanswered-most), " more calls without an answer. Ask for the section endpoints.)")
				break
			}
			p.line("no answer found: ", strings.TrimSpace(rc.GetMethod()+" "+rc.GetAddress()), "  called at ", place(rc.GetPath(), rc.GetLine()))
		}
	}
}

func (g *Graph) overviewStores(p *pager, brief bool) {
	stores := g.scan.GetStores()
	p.line("== stores: places that keep state (", itoa(len(stores)), ") ==")
	limit := len(stores)
	if brief && limit > 80 {
		limit = 80
	}
	for _, st := range stores[:limit] {
		reads, writes := 0, 0
		seen := map[string]bool{}
		var users []string
		for _, a := range st.GetAccesses() {
			if a.GetWrite() {
				writes++
			} else {
				reads++
			}
			if !seen[a.GetPath()] && len(users) < 3 {
				seen[a.GetPath()] = true
				users = append(users, place(a.GetPath(), a.GetLine()))
			}
		}
		text := "t:" + st.GetId() + "  " + st.GetKind()
		if st.GetDefinedPath() != "" {
			text += "  defined at " + place(st.GetDefinedPath(), st.GetDefinedLine())
		}
		text += "  reads " + itoa(reads) + ", writes " + itoa(writes)
		if len(users) > 0 {
			text += "  used at " + strings.Join(users, ", ")
		}
		p.line(text)
	}
	if limit < len(stores) {
		p.line("(", itoa(len(stores)-limit), " more. Ask for the section stores.)")
	}
}

func (g *Graph) overviewExternals(p *pager, brief bool) {
	externals := g.scan.GetExternals()
	list := make([]int, 0, len(externals))
	for i := range externals {
		list = append(list, i)
	}
	p.line("== externals: services and packages outside the repository (", itoa(len(list)), ") ==")
	p.line("Hosts come first, then programs, then packages that shipped code uses. What only tests and tooling use, and what comes with a language, is last.")
	uses := func(i int) int { return max(int(externals[i].GetUseCount()), len(externals[i].GetUses())) }
	sort.SliceStable(list, func(x, y int) bool {
		if cx, cy := g.extClass[list[x]], g.extClass[list[y]]; cx != cy {
			return cx < cy
		}
		return uses(list[x]) > uses(list[y])
	})
	shown, development, builtin := 0, 0, 0
	var builtins []string
	for _, i := range list {
		x := externals[i]
		class := g.extClass[i]
		if brief {
			// The whole overview names what the product depends on, and only counts the rest.
			switch class {
			case outDevelopment:
				development++
				continue
			case outBuiltin:
				builtin++
				if len(builtins) < 6 {
					builtins = append(builtins, x.GetId())
				}
				continue
			}
			if shown >= 50 {
				continue
			}
		}
		shown++
		text := "x:" + x.GetId() + "  " + x.GetKind() + "  uses " + itoa(uses(i))
		switch class {
		case outDevelopment:
			text += "  only tests and tooling"
		case outBuiltin:
			text += "  comes with the language"
		}
		p.line(text)
	}
	if !brief {
		return
	}
	if development > 0 {
		p.line("(", plural(development, "external"), " that only tests and tooling use.)")
	}
	if builtin > 0 {
		p.line("(", plural(builtin, "module"), " that ", verb(builtin, "come"), " with a language, such as ", strings.Join(builtins, ", "), ".)")
	}
	if rest := len(list) - shown - development - builtin; rest > 0 {
		p.line("(", itoa(rest), " more. Ask for the section externals.)")
	}
}

func (g *Graph) overviewGaps(p *pager) {
	gaps := g.info.GetCoverage().GetGaps()
	p.line("== gaps: what the map does not cover (", itoa(len(gaps)), ") ==")
	if len(gaps) == 0 {
		p.line("The scan and the plan report no gap.")
	}
	for _, gap := range gaps {
		p.line(gap.GetKind(), "  ", itoa(int(gap.GetCount())), "  ", gap.GetSentence())
		for i, path := range gap.GetPaths() {
			if i >= 6 {
				break
			}
			p.line("    ", path)
		}
	}
	if open := g.openFindings(); len(open) > 0 {
		p.line("== findings (", itoa(len(open)), ") ==")
		for _, f := range open {
			p.line(f.GetKind(), "  severity ", itoa(int(f.GetSeverity())), "  ", f.GetTitle())
		}
	}
}

// cardLine writes one item on one line.
func (g *Graph) cardLine(at int32) string {
	n := &g.n[at]
	text := n.id + "  [" + kindWord(n.kind)
	switch n.kind {
	case kindSymbol:
		text += " " + g.scan.GetFiles()[n.file].GetSymbols()[n.ref].GetKind()
	case kindStore:
		text += " " + g.scan.GetStores()[n.ref].GetKind()
	case kindExternal:
		text += " " + g.scan.GetExternals()[n.ref].GetKind()
	case kindArea, kindFolder:
		text += ", " + plural(int(g.nfiles[at]), "file")
	}
	if n.status != statusShipped && n.status != statusNone {
		text += ", " + statusWords[n.status]
	}
	text += "]  " + n.label
	if n.kind == kindSymbol || n.kind == kindEndpoint {
		text += "  " + place(n.path, n.line)
	}
	if n.summary != "" {
		text += " — " + n.summary
	}
	return text
}

func (g *Graph) lookupFind(p *pager, query string) {
	if strings.TrimSpace(query) == "" {
		p.line("Give the words to find as the query.")
		return
	}
	all := g.find(query, nil)
	p.line("FIND \"", strings.TrimSpace(query), "\": ", plural(len(all), "item"), ". The best matches come first.")
	for i, f := range all {
		if i >= MaxHits {
			p.line("(", itoa(len(all)-MaxHits), " more. Use more exact words.)")
			break
		}
		p.line(g.cardLine(f.node))
	}
	if len(all) == 0 {
		p.line("Nothing matches. Try a part of a path, a name of a definition, an address or a table.")
	}
}

// edgesBetween returns up to limit single connections from inside one item to inside another.
func (g *Graph) edgesBetween(a, b int32, limit int) []int32 {
	var out []int32
	lo, hi := g.edgeRange(a)
	inLo, inHi := g.edgeRangeIn(b)
	if hi-lo <= inHi-inLo {
		for i := lo; i < hi && len(out) < limit; i++ {
			if g.inside(b, g.edges[i].to) {
				out = append(out, int32(i))
			}
		}
		return out
	}
	for i := inLo; i < inHi && len(out) < limit; i++ {
		if g.inside(a, g.edges[g.ein[i]].from) {
			out = append(out, g.ein[i])
		}
	}
	return out
}

// suggest writes what a reference that names nothing may have meant.
func (g *Graph) suggest(p *pager, reference string) {
	written := strings.Trim(strings.TrimSpace(reference), "`\"'")
	if written == "" {
		return
	}
	if near := nearestPath(folderTree(g.scan, nil), written); near != "" && near != written {
		p.line("The nearest existing path is \"", near, "\".")
	}
	for i, f := range g.find(written, nil) {
		if i == 0 {
			p.line("Items with a similar name:")
		}
		if i >= 8 {
			break
		}
		p.line("  ", g.cardLine(f.node))
	}
}

func (g *Graph) lookupShow(p *pager, reference string) {
	at := g.resolve(reference)
	if at < 0 {
		p.line("No item matches \"", strings.TrimSpace(reference), "\". Give an item identifier, an area identifier, a path, a path with a line, an address or a store.")
		g.suggest(p, reference)
		return
	}
	n := &g.n[at]
	p.line("SHOW ", g.cardLine(at))
	var chain []string
	for _, c := range g.crumbs(at) {
		chain = append(chain, c.GetId())
	}
	p.line("inside: ", strings.Join(chain, " > "))
	text := "status: " + statusWords[n.status]
	if proc := g.processLabel(at); proc != "" {
		text += "  process: " + proc
	}
	if n.path != "" {
		text += "  at: " + place(n.path, n.line)
	}
	text += "  described by: " + [...]string{"scan", "agent", "person"}[n.by]
	p.line(text)
	if details := g.detailsOf(at); details != "" {
		for _, para := range strings.Split(details, "\n\n") {
			p.line("details: ", para)
		}
	}
	for _, note := range g.notes[at] {
		p.line("note of a person: ", note)
	}
	if kids := g.kids[at]; len(kids) > 0 {
		what := "cards inside"
		if n.kind == kindFile {
			what = "definitions and endpoints"
		}
		p.line("== ", what, " (", itoa(len(kids)), ") ==")
		for i, k := range kids {
			if i >= 80 {
				p.line("  (", itoa(len(kids)-80), " more. Use files with this item.)")
				break
			}
			line := "  " + g.cardLine(k)
			if g.n[k].kind == kindSymbol {
				s := g.scan.GetFiles()[g.n[k].file].GetSymbols()[g.n[k].ref]
				line = "  L" + itoa(int(s.GetLine())) + "-" + itoa(int(g.n[k].endLine)) + "  " + s.GetKind() + " " + g.n[k].label
				if s.GetExported() {
					line += "  exported"
				}
				if s.GetDoc() != "" {
					line += " — " + s.GetDoc()
				}
			}
			p.line(line)
		}
	}
	if n.kind != kindFile && n.kind != kindSymbol && n.kind != kindEndpoint {
		eps := g.endpointsIn(at, 0)
		if len(eps) > 0 {
			p.line("== endpoints answered inside (", itoa(len(eps)), ") ==")
			for i, en := range eps {
				if i >= 40 {
					p.line("  (", itoa(len(eps)-40), " more.)")
					break
				}
				p.line("  ", g.cardLine(en))
			}
		}
	}
	usedBy, uses := g.neighbors(at)
	side := func(title string, list []*bundle, incoming bool) {
		if len(list) == 0 {
			return
		}
		p.line("== ", title, " (", itoa(len(list)), ") ==")
		for i, bd := range list {
			if i >= lookupNeighbors {
				p.line("  (", itoa(len(list)-lookupNeighbors), " more.)")
				break
			}
			line := "  " + g.n[bd.a].id + "  " + g.n[bd.a].label + "  " + partsText(bd) + "  " + basisWord(bd.basis())
			if g.crosses(at, bd.a, bd.crossing, bd.total) {
				line += "  crosses process"
			}
			p.line(line)
			var between []int32
			if incoming {
				between = g.edgesBetween(bd.a, at, 2)
			} else {
				between = g.edgesBetween(at, bd.a, 2)
			}
			for _, ei := range between {
				e := &g.edges[ei]
				if e.flags&edgeInferred != 0 {
					st := g.stated[e.aux]
					p.line("      inferred, not observed: ", firstOf(st.reason, st.label))
					continue
				}
				p.line("      ", place(g.n[e.from].path, e.line), "  ", linkWord(lgtmv1.ArchitectureLinkKind(e.kind)), " ", g.edgeLabel(e))
			}
		}
	}
	side("used by", usedBy, true)
	side("uses", uses, false)
	shown := 0
	for i, nodes := range g.findNodes {
		for _, fn := range nodes {
			if g.inside(at, fn) {
				if shown == 0 {
					p.line("== findings ==")
				}
				shown++
				if shown <= 10 {
					p.line("  ", g.findings[i].GetKind(), "  ", g.findings[i].GetTitle())
				}
				break
			}
		}
	}
}

func (g *Graph) lookupPath(p *pager, from, to string) {
	a, b := g.resolve(from), g.resolve(to)
	if a < 0 || b < 0 {
		if a < 0 {
			p.line("No item matches the start \"", strings.TrimSpace(from), "\".")
			g.suggest(p, from)
		}
		if b < 0 {
			p.line("No item matches the end \"", strings.TrimSpace(to), "\".")
			g.suggest(p, to)
		}
		p.line("Give an item identifier, an area identifier, a path, an address or a store in item and in to.")
		return
	}
	flow := g.Path(from, to)
	if flow == nil {
		p.line("PATH: no path of connections joins ", g.n[a].id, " and ", g.n[b].id, " in either direction.")
		p.line("The scan may miss a connection that is made at run time. Read the source of both ends to check.")
		return
	}
	p.line("PATH ", flow.GetTitle())
	p.line(flow.GetDescription())
	for i, s := range flow.GetSteps() {
		line := itoa(i+1) + ". " + s.GetItemId() + "  " + s.GetLabel()
		if s.GetProcess() != "" {
			line += "  (process " + s.GetProcess() + ")"
		}
		p.line(line)
		if i == 0 {
			if s.GetNote() != "" {
				p.line("     ", s.GetNote())
			}
			continue
		}
		how := "     reached by " + linkWord(s.GetLinkKind()) + ", " + basisWord(s.GetBasis())
		if s.GetCrossesProcess() {
			how += ", crosses process"
		}
		p.line(how, ": ", s.GetNote())
		for _, ev := range s.GetEvidence() {
			p.line("       ", place(ev.GetPath(), ev.GetLine()), "  ", ev.GetNote())
		}
	}
}

func (g *Graph) lookupFiles(p *pager, reference string) {
	files := g.scan.GetFiles()
	var list []int32
	title := strings.Trim(strings.TrimSpace(reference), "`\"'")
	dir := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(title, "d:"), "./"), "/")
	at, exact := g.byID[title]
	if !exact {
		at, exact = g.byID["a:"+title]
	}
	inFolder := func() {
		// A folder of the checkout: every tracked file below it, drawn or not.
		for fi, f := range files {
			if under(f.GetPath(), dir) && f.GetPath() != dir {
				list = append(list, int32(fi))
			}
		}
	}
	ofItem := func(at int32) {
		title = g.n[at].id
		if g.n[at].file >= 0 {
			list = append(list, g.n[at].file)
			return
		}
		// An item: its drawn files, in the order of the tree.
		for i := g.pre[at]; i < g.end[at]; i++ {
			if n := &g.n[g.byPre[i]]; n.kind == kindFile {
				list = append(list, n.ref)
			}
		}
	}
	switch {
	case title == "" || title == "." || title == "/" || title == "sys":
		title = "the whole checkout"
		for fi := range files {
			list = append(list, int32(fi))
		}
	case exact && g.n[at].kind != kindFolder:
		ofItem(at)
	default:
		if inFolder(); len(list) > 0 {
			title = dir
		} else if at = g.resolve(reference); at >= 0 {
			ofItem(at)
		}
	}
	if len(list) == 0 {
		p.line("FILES: no tracked file lies below \"", title, "\". Give a folder of the checkout, an area identifier or an item identifier.")
		g.suggest(p, title)
		return
	}
	detail := len(list) <= 400
	p.line("FILES of ", title, ": ", plural(len(list), "file"), ".")
	if !detail {
		p.line("The list is long, so it names the files without their definitions. Ask for a smaller folder to see definitions.")
	}
	for _, fi := range list {
		f := files[fi]
		text := f.GetPath() + "  [" + firstOf(f.GetLanguage(), "no language") + ", " + plural(int(f.GetLines()), "line")
		if fn := g.fileNode[fi]; fn >= 0 {
			if s := g.n[fn].status; s != statusShipped {
				text += ", " + statusWords[s]
			}
			if proc := g.processLabel(fn); proc != "" {
				text += ", process " + proc
			}
			text += ", in " + g.n[g.areaNodeOf(fn)].id
		} else {
			text += ", " + strings.ToLower(strings.TrimPrefix(f.GetCategory().String(), "ARCHITECTURE_FILE_CATEGORY_")) + ", not drawn"
		}
		if f.GetSkipped() != "" {
			text += ", not read: " + f.GetSkipped()
		}
		text += "]"
		if f.GetDoc() != "" {
			text += " — " + f.GetDoc()
		}
		p.line(text)
		if !detail {
			continue
		}
		symbols := f.GetSymbols()
		shown := 0
		for pass := 0; pass < 2; pass++ {
			for _, s := range symbols {
				if s.GetExported() != (pass == 0) || shown >= lookupSymbols {
					continue
				}
				shown++
				line := "    L" + itoa(int(s.GetLine())) + "-" + itoa(int(max(s.GetEndLine(), s.GetLine()))) + "  " + s.GetKind() + " "
				if s.GetReceiver() != "" {
					line += s.GetReceiver() + "."
				}
				line += s.GetName()
				if s.GetExported() {
					line += "  exported"
				}
				if s.GetDoc() != "" {
					line += " — " + s.GetDoc()
				}
				p.line(line)
			}
		}
		if len(symbols) > shown {
			p.line("    (", itoa(len(symbols)-shown), " more definitions.)")
		}
	}
}
