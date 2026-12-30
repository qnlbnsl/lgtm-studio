package graph

import (
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// The limits of the details of one item.
const (
	maxNeighbors       = 30
	maxItemCards       = 60
	maxItemFindings    = 20
	maxItemEvidence    = 8
	connectionsPerPage = 50
)

// neighbors sums the bundles around a focus by the card on the other end.
func (g *Graph) neighbors(focus int32) (usedBy, uses []*bundle) {
	got := g.gather(focus, 0, 0)
	in, out := map[int32]*bundle{}, map[int32]*bundle{}
	for i := range got.list {
		bd := &got.list[i]
		aIn, bIn := g.isCard(focus, bd.a), g.isCard(focus, bd.b)
		var into map[int32]*bundle
		var other int32
		switch {
		case aIn && !bIn:
			into, other = out, bd.b
		case bIn && !aIn:
			into, other = in, bd.a
		default:
			continue
		}
		sum := into[other]
		if sum == nil {
			sum = &bundle{a: other, b: other, first: bd.first}
			into[other] = sum
		}
		sum.merge(bd)
	}
	list := func(m map[int32]*bundle) []*bundle {
		out := make([]*bundle, 0, len(m))
		for _, bd := range m {
			out = append(out, bd)
		}
		sort.Slice(out, func(x, y int) bool {
			if out[x].total != out[y].total {
				return out[x].total > out[y].total
			}
			return g.pre[out[x].a] < g.pre[out[y].a]
		})
		return out
	}
	return list(in), list(out)
}

// Item returns the details of one item.
func (g *Graph) Item(itemID string) (*lgtmv1.ArchitectureItem, error) {
	at := g.resolve(itemID)
	if at < 0 {
		return nil, ErrNoItem
	}
	n := &g.n[at]
	item := &lgtmv1.ArchitectureItem{
		Card: g.card(at), Details: g.detailsOf(at), Breadcrumbs: g.crumbs(at), Evidence: g.itemEvidence(at),
		Notes: append([]string(nil), g.notes[at]...), DescribedBy: [...]string{"scan", "agent", "person"}[n.by],
	}
	usedBy, uses := g.neighbors(at)
	item.UsedByTotal, item.UsesTotal = uint32(len(usedBy)), uint32(len(uses))
	for i, bd := range usedBy {
		if i >= maxNeighbors {
			break
		}
		item.UsedBy = append(item.UsedBy, &lgtmv1.ArchitectureNeighbor{Card: g.card(bd.a), Parts: bd.parts(), Basis: bd.basis(), CrossesProcess: g.crosses(at, bd.a, bd.crossing, bd.total)})
	}
	for i, bd := range uses {
		if i >= maxNeighbors {
			break
		}
		item.Uses = append(item.Uses, &lgtmv1.ArchitectureNeighbor{Card: g.card(bd.a), Parts: bd.parts(), Basis: bd.basis(), CrossesProcess: g.crosses(at, bd.a, bd.crossing, bd.total)})
	}
	switch n.kind {
	case kindSystem, kindArea, kindFolder, kindFile:
		for _, en := range g.endpointsIn(at, maxItemCards) {
			item.Endpoints = append(item.Endpoints, g.card(en))
		}
	}
	if n.kind == kindFile {
		for _, k := range g.kids[at] {
			if g.n[k].kind == kindSymbol && len(item.Symbols) < maxItemCards {
				item.Symbols = append(item.Symbols, g.card(k))
			}
		}
	}
	for i, nodes := range g.findNodes {
		if len(item.Findings) >= maxItemFindings {
			break
		}
		for _, fn := range nodes {
			if g.inside(at, fn) {
				item.Findings = append(item.Findings, proto.Clone(g.findings[i]).(*lgtmv1.ArchitectureFinding))
				break
			}
		}
	}
	for i, c := range g.corrections {
		if g.corrNodes[i][0] == at || g.corrNodes[i][1] == at {
			item.Corrections = append(item.Corrections, proto.Clone(c).(*lgtmv1.ArchitectureCorrection))
		}
	}
	for i, nodes := range g.flowNodes {
		for _, fn := range nodes {
			if fn >= 0 && g.inside(at, fn) {
				item.FlowIds = append(item.FlowIds, g.flows[i].GetId())
				break
			}
		}
	}
	item.OpenPath, item.OpenLine = g.openAt(at)
	// A person's own words never go out of date. Those of the agent do when the item changed what it offers.
	item.DescriptionOutdated = g.described[at] == describedReview && g.n[at].by == byAgent
	return item, nil
}

// openAt returns the file to open for an item, and its line.
func (g *Graph) openAt(at int32) (string, uint32) {
	n := &g.n[at]
	switch n.kind {
	case kindFile:
		return n.path, 0
	case kindSymbol, kindEndpoint, kindStore:
		if _, tracked := g.pathFile[n.path]; tracked {
			return n.path, n.line
		}
	}
	return "", 0
}

// endpointsIn lists the endpoints that the code inside an item answers, in the order of the tree.
func (g *Graph) endpointsIn(at int32, limit int) []int32 {
	var out []int32
	for _, en := range g.epNode {
		if en >= 0 && g.inside(at, en) && g.n[en].flags&flagSatellite == 0 {
			out = append(out, en)
		}
	}
	sort.Slice(out, func(x, y int) bool { return g.pre[out[x]] < g.pre[out[y]] })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// itemEvidence points at where an item is defined and at what supports its description.
func (g *Graph) itemEvidence(at int32) []*lgtmv1.ArchitectureEvidence {
	n := &g.n[at]
	var out []*lgtmv1.ArchitectureEvidence
	switch n.kind {
	case kindSystem:
		for _, p := range g.procs {
			if p.GetEntryPath() != "" && len(out) < maxItemEvidence {
				out = append(out, g.evidence(p.GetEntryPath(), 0, 0, "The "+p.GetLabel()+" process starts here."))
			}
		}
	case kindArea:
		a := &g.areas[n.ref]
		for _, p := range a.paths {
			if len(out) >= 4 {
				break
			}
			out = append(out, g.evidence(strings.TrimSuffix(p.raw, "/**"), 0, 0, "The plan gives this path to the area."))
		}
		out = append(out, g.entryEvidence(at, maxItemEvidence-len(out))...)
	case kindFolder:
		out = append(out, g.evidence(n.path, 0, 0, "The folder."))
		out = append(out, g.entryEvidence(at, maxItemEvidence-len(out))...)
	case kindFile:
		out = append(out, g.evidence(n.path, 0, 0, "The file."))
		out = append(out, g.entryEvidence(at, maxItemEvidence-len(out))...)
	case kindSymbol:
		out = append(out, g.evidence(n.path, n.line, n.endLine, n.label+" is defined here."))
	case kindEndpoint:
		ep := g.scan.GetEndpoints()[n.ref]
		if ep.GetPath() != "" {
			note := "The code that answers."
			if ep.GetSymbol() != "" {
				note = ep.GetSymbol() + " answers here."
			}
			out = append(out, g.evidence(ep.GetPath(), ep.GetLine(), ep.GetLine(), note))
		}
		if ep.GetDeclaredPath() != "" && (ep.GetDeclaredPath() != ep.GetPath() || ep.GetDeclaredLine() != ep.GetLine()) {
			out = append(out, g.evidence(ep.GetDeclaredPath(), ep.GetDeclaredLine(), ep.GetDeclaredLine(), "The contract declares the address here."))
		}
	case kindStore:
		st := g.scan.GetStores()[n.ref]
		if st.GetDefinedPath() != "" {
			out = append(out, g.evidence(st.GetDefinedPath(), st.GetDefinedLine(), st.GetDefinedLine(), n.label+" is defined here."))
		}
		for _, a := range st.GetAccesses() {
			if len(out) >= maxItemEvidence {
				break
			}
			note := "Reads " + n.label + "."
			if a.GetWrite() {
				note = "Writes " + n.label + "."
			}
			out = append(out, g.evidence(a.GetPath(), a.GetLine(), a.GetLine(), note))
		}
	case kindExternal:
		for _, u := range g.scan.GetExternals()[n.ref].GetUses() {
			if len(out) >= maxItemEvidence {
				break
			}
			out = append(out, g.evidence(u.GetPath(), u.GetLine(), u.GetLine(), "Uses "+n.label+"."))
		}
	}
	return out
}

// entryEvidence points at the entry points and the screens inside an item.
func (g *Graph) entryEvidence(at int32, limit int) []*lgtmv1.ArchitectureEvidence {
	var out []*lgtmv1.ArchitectureEvidence
	for _, e := range g.scan.GetEntryPoints() {
		if len(out) >= limit {
			return out
		}
		if fi, ok := g.pathFile[e.GetPath()]; ok && g.fileNode[fi] >= 0 && g.inside(at, g.fileNode[fi]) {
			label := e.GetLabel()
			if label == "" {
				label = e.GetSymbol()
			}
			out = append(out, g.evidence(e.GetPath(), e.GetLine(), e.GetLine(), strings.TrimSpace("Entry of kind "+e.GetKind()+": "+label)+"."))
		}
	}
	for _, s := range g.scan.GetScreens() {
		if len(out) >= limit {
			return out
		}
		if fi, ok := g.pathFile[s.GetPath()]; ok && g.fileNode[fi] >= 0 && g.inside(at, g.fileNode[fi]) {
			label := s.GetLabel()
			if label == "" {
				label = s.GetSymbol()
			}
			out = append(out, g.evidence(s.GetPath(), s.GetLine(), s.GetLine(), "The screen "+label+" is drawn here."))
		}
	}
	return out
}

// statusWords names each status in plain words.
var statusWords = [statusCount]string{
	statusShipped: "shipped", statusTest: "test", statusGenerated: "generated", statusVendored: "vendored",
	statusLegacy: "legacy", statusExperiment: "experiment", statusDocumentation: "documentation", statusTooling: "tooling",
}

// languagesIn names the most used languages of the files inside an item, at most three.
func (g *Graph) languagesIn(at int32) []string {
	lines := map[string]uint32{}
	for p := g.pre[at]; p < g.end[at]; p++ {
		n := &g.n[g.byPre[p]]
		if n.kind == kindFile {
			f := g.scan.GetFiles()[n.ref]
			if f.GetLanguage() != "" {
				lines[f.GetLanguage()] += f.GetLines() + 1
			}
		}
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
	if len(names) > 3 {
		names = names[:3]
	}
	return names
}

// detailsOf writes the longer notes of an item in plain language. Blank lines separate paragraphs.
func (g *Graph) detailsOf(at int32) string {
	n := &g.n[at]
	var parts []string
	if planned := g.details[at]; planned != "" {
		parts = append(parts, planned)
	}
	process := g.processLabel(at)
	switch n.kind {
	case kindSystem, kindArea, kindFolder:
		if n.kind == kindArea && g.areas[n.ref].id == unmappedID {
			parts = append(parts, "Git tracks these files, and no area of the plan claims them. Move a file into an area to place it, or ask the Architecture agent to place them.")
		}
		text := "It holds " + plural(int(g.nfiles[at]), "file") + " with " + plural(int(g.nlines[at]), "non-blank line")
		if langs := g.languagesIn(at); len(langs) > 0 {
			text += ", mostly " + strings.Join(langs, ", ")
		}
		text += "."
		if process != "" {
			text += " The " + process + " process runs this code."
		}
		parts = append(parts, text)
		var counts [statusCount]int
		for p := g.pre[at]; p < g.end[at]; p++ {
			if c := &g.n[g.byPre[p]]; c.kind == kindFile {
				counts[c.status]++
			}
		}
		var other []string
		for s := 2; s < statusCount; s++ {
			if counts[s] > 0 {
				other = append(other, plural(counts[s], statusWords[s]+" file"))
			}
		}
		if len(other) > 0 && counts[statusShipped] > 0 {
			parts = append(parts, "Not all of it ships: "+strings.Join(other, ", ")+".")
		}
		if n.kind == kindSystem && g.derived {
			parts = append(parts, "The boundaries follow the folders of the repository. No agent has reviewed them.")
		}
	case kindFile:
		f := g.scan.GetFiles()[n.ref]
		lang := f.GetLanguage()
		if lang == "" {
			lang = "plain"
		}
		text := "A " + lang + " file with " + plural(int(f.GetLines()), "non-blank line") + "."
		if len(f.GetSymbols()) > 0 {
			text += " It defines " + plural(len(f.GetSymbols()), "name") + "."
		}
		if eps := len(g.endpointsIn(at, 0)); eps > 0 {
			text += " It answers " + plural(eps, "address") + "."
		}
		if process != "" {
			text += " It belongs to the " + process + " process."
		}
		parts = append(parts, text)
		if f.GetSkipped() != "" {
			parts = append(parts, "The scan did not read inside this file. The reason is: "+strings.ReplaceAll(f.GetSkipped(), "_", " ")+".")
		}
		var hints []string
		for _, hint := range f.GetHints() {
			if hint != importpaths.ContractSource {
				hints = append(hints, hint)
			}
		}
		if len(hints) > 0 {
			parts = append(parts, "The scan marks it as: "+strings.Join(hints, ", ")+".")
		}
	case kindSymbol:
		s := g.scan.GetFiles()[n.file].GetSymbols()[n.ref]
		kind := s.GetKind()
		if kind == "" {
			kind = "definition"
		}
		text := "A " + kind + " on lines " + itoa(int(n.line)) + " to " + itoa(int(n.endLine)) + " of " + n.path + "."
		if s.GetExported() {
			text += " Other files can use it."
		} else {
			text += " Only its own file or package can use it."
		}
		parts = append(parts, text)
	case kindEndpoint:
		ep := g.scan.GetEndpoints()[n.ref]
		text := "An address of the kind " + endpointKindWord(ep.GetKind()) + "."
		if ep.GetPath() != "" {
			if ep.GetSymbol() != "" {
				text += " " + ep.GetSymbol() + " in " + ep.GetPath() + " answers it."
			} else {
				text += " Code in " + ep.GetPath() + " answers it."
			}
		} else {
			text += " The scan found its declaration and no code that answers it."
		}
		if process != "" {
			text += " The " + process + " process answers."
		}
		lo, hi := g.edgeRangeIn(at)
		if hi > lo {
			text += " " + plural(hi-lo, "place") + " in the repository " + verb(hi-lo, "call") + " it."
		} else {
			text += " Nothing inside the repository calls it."
		}
		parts = append(parts, text)
	case kindStore:
		st := g.scan.GetStores()[n.ref]
		if st.GetDefinedPath() != "" {
			parts = append(parts, "It is defined in "+st.GetDefinedPath()+".")
		} else {
			parts = append(parts, "The scan did not find where it is defined.")
		}
	case kindExternal:
		parts = append(parts, "It is not part of this repository. The identifier of the scan is "+g.scan.GetExternals()[n.ref].GetId()+".")
	}
	return strings.Join(parts, "\n\n")
}

// Connection returns the single connections behind one link of a board: every connection from
// something inside the first item to something inside the second.
func (g *Graph) Connection(from, to string, page uint32) (*lgtmv1.GetArchitectureConnectionResponse, error) {
	a, b := g.resolve(from), g.resolve(to)
	if a < 0 || b < 0 {
		return nil, ErrNoItem
	}
	var found []int32
	lo, hi := g.edgeRange(a)
	inLo, inHi := g.edgeRangeIn(b)
	if hi-lo <= inHi-inLo {
		for i := lo; i < hi; i++ {
			if g.inside(b, g.edges[i].to) {
				found = append(found, int32(i))
			}
		}
	} else {
		for i := inLo; i < inHi; i++ {
			if g.inside(a, g.edges[g.ein[i]].from) {
				found = append(found, g.ein[i])
			}
		}
		sort.Slice(found, func(x, y int) bool { return found[x] < found[y] })
	}
	out := &lgtmv1.GetArchitectureConnectionResponse{Total: uint32(len(found)), From: g.card(a), To: g.card(b)}
	start := int(page) * connectionsPerPage
	for i := start; i < len(found) && i < start+connectionsPerPage; i++ {
		out.Connections = append(out.Connections, g.connection(&g.edges[found[i]]))
	}
	return out, nil
}

// connection describes one single connection.
func (g *Graph) connection(e *edge) *lgtmv1.ArchitectureConnection {
	c := &lgtmv1.ArchitectureConnection{
		From: g.card(e.from), To: g.card(e.to), Kind: lgtmv1.ArchitectureLinkKind(e.kind), Basis: basisOf(e.flags),
		Label: g.edgeLabel(e), Evidence: g.edgeEvidence(e), CrossesProcess: e.flags&edgeCross != 0,
	}
	if e.flags&edgeInferred != 0 {
		st := g.stated[e.aux]
		c.StatedBy, c.Reason = "agent", st.reason
		if st.person {
			c.StatedBy = "person"
		}
	}
	return c
}
