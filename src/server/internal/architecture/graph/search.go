package graph

import (
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// maxAnswerItems is the most items that one answer of the agent shows.
const maxAnswerItems = 24

// Resolve turns what an agent or a person wrote into the identifier of an item of the graph. It
// accepts an item identifier, an area identifier of the plan, the path of a file or a folder, a
// path with a line or with a definition, the address of an endpoint, and the name of a store or
// of an external.
func (g *Graph) Resolve(reference string) (string, bool) {
	if at := g.resolve(reference); at >= 0 {
		return g.n[at].id, true
	}
	return "", false
}

// resolve returns the item that a reference names, or -1. It does not need the tree numbers, so
// the build can use it.
func (g *Graph) resolve(reference string) int32 {
	ref := strings.Trim(strings.TrimSpace(reference), "`\"'")
	if ref == "" {
		return -1
	}
	if at, ok := g.byID[ref]; ok {
		return at
	}
	if at, ok := g.byID["a:"+ref]; ok {
		return at
	}
	if ref == "system" {
		return 0
	}
	path := strings.ReplaceAll(ref, "\\", "/")
	for strings.HasPrefix(path, "./") {
		path = path[2:]
	}
	path = strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/")
	for _, prefix := range []string{"f:", "s:", "d:"} {
		if strings.HasPrefix(path, prefix) {
			path = path[2:]
			break
		}
	}
	if fi, ok := g.pathFile[path]; ok && g.fileNode[fi] >= 0 {
		return g.fileNode[fi]
	}
	// A path with a definition, such as `src/orders.go#PlaceOrder`.
	if hash := strings.LastIndexByte(path, '#'); hash > 0 {
		if fi, ok := g.pathFile[path[:hash]]; ok && g.fileNode[fi] >= 0 {
			name := path[hash+1:]
			if at, ok := g.byID["s:"+path]; ok {
				return at
			}
			for si, s := range g.scan.GetFiles()[fi].GetSymbols() {
				if s.GetName() == name || s.GetReceiver()+"."+s.GetName() == name {
					return g.symStart[fi] + int32(si)
				}
			}
			return g.fileNode[fi]
		}
	}
	// A path with a line, such as `src/orders.go:42` or `src/orders.go:42-60`.
	if colon := strings.LastIndexByte(path, ':'); colon > 0 {
		if fi, ok := g.pathFile[path[:colon]]; ok && g.fileNode[fi] >= 0 {
			line := uint32(0)
			for _, c := range []byte(path[colon+1:]) {
				if c < '0' || c > '9' {
					break
				}
				line = line*10 + uint32(c-'0')
			}
			best, span := int32(-1), ^uint32(0)
			for si, s := range g.scan.GetFiles()[fi].GetSymbols() {
				if line >= s.GetLine() && line <= s.GetEndLine() && s.GetEndLine()-s.GetLine() < span {
					best, span = int32(si), s.GetEndLine()-s.GetLine()
				}
			}
			if line > 0 && best >= 0 {
				return g.symStart[fi] + best
			}
			return g.fileNode[fi]
		}
	}
	if at, ok := g.byID["d:"+path]; ok {
		return at
	}
	if at := g.folderItem(path); at >= 0 {
		return at
	}
	lower := strings.ToLower(ref)
	for i, ep := range g.scan.GetEndpoints() {
		if g.epNode[i] < 0 {
			continue
		}
		if ref == ep.GetId() || ref == ep.GetAddress() || (ep.GetMethod() != "" && lower == strings.ToLower(ep.GetMethod())+" "+strings.ToLower(ep.GetAddress())) {
			return g.epNode[i]
		}
	}
	for i, st := range g.scan.GetStores() {
		if g.storeNode[i] >= 0 && (ref == st.GetId() || lower == strings.ToLower(st.GetName()) || lower == strings.ToLower(st.GetKind()+" "+st.GetName())) {
			return g.storeNode[i]
		}
	}
	for i, x := range g.scan.GetExternals() {
		if g.extNode[i] >= 0 && (ref == x.GetId() || lower == strings.ToLower(x.GetName())) {
			return g.extNode[i]
		}
	}
	for i := range g.areas {
		if g.areas[i].node >= 0 && strings.ToLower(g.n[g.areas[i].node].label) == lower {
			return g.areas[i].node
		}
	}
	return -1
}

// folderItem returns the deepest item that holds every drawn file below a folder of the
// checkout, or -1 when the folder holds no drawn file.
func (g *Graph) folderItem(folder string) int32 {
	if folder == "" || strings.ContainsAny(folder, "*?#") {
		return -1
	}
	at := int32(-1)
	for fi, f := range g.scan.GetFiles() {
		fn := g.fileNode[fi]
		if fn < 0 || !under(f.GetPath(), folder) || f.GetPath() == folder {
			continue
		}
		if at < 0 {
			at = g.parent[fn]
			continue
		}
		// Walk both up to their nearest common holder.
		x, y := at, g.parent[fn]
		for x != y {
			if g.depth[x] >= g.depth[y] {
				x = g.parent[x]
			} else {
				y = g.parent[y]
			}
		}
		at = x
		if at == 0 {
			break
		}
	}
	return at
}

// SourceAllowed reports whether the agent may read the file: the scan lists it, it is neither
// private nor an asset, and the scan did not skip it as binary or as private.
func (g *Graph) SourceAllowed(path string) bool {
	fi, ok := g.pathFile[path]
	if !ok {
		return false
	}
	f := g.scan.GetFiles()[fi]
	switch f.GetCategory() {
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_ASSET:
		return false
	}
	return f.GetSkipped() != "binary" && f.GetSkipped() != "private"
}

// Answer checks the items of an agent's answer against the graph. It returns the items that the
// graph holds, with their identifiers resolved, and the references that it does not hold.
func (g *Graph) Answer(draft *linkv1.ArchitectureAnswerDraft) ([]*lgtmv1.ArchitectureAnswerItem, []string) {
	var items []*lgtmv1.ArchitectureAnswerItem
	var unknown []string
	seen := map[int32]bool{}
	for _, item := range draft.GetItems() {
		at := g.resolve(item.GetItemId())
		if at < 0 {
			if ref := strings.TrimSpace(item.GetItemId()); ref != "" {
				unknown = append(unknown, ref)
			}
			continue
		}
		// A step of a walkthrough may come back to an item. A highlight is shown once.
		if seen[at] && !draft.GetWalkthrough() {
			continue
		}
		seen[at] = true
		if len(items) < maxAnswerItems {
			items = append(items, &lgtmv1.ArchitectureAnswerItem{ItemId: g.n[at].id, Note: strings.TrimSpace(item.GetNote())})
		}
	}
	return items, unknown
}

// lowerByte returns an ASCII letter in lower case.
func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// indexFold finds a query that is already in lower case inside a text, without regard to the
// case of ASCII letters. It returns the position, or -1.
func indexFold(text, query string) int {
	if len(query) == 0 {
		return 0
	}
	first := query[0]
	for i := 0; i+len(query) <= len(text); i++ {
		if lowerByte(text[i]) != first {
			continue
		}
		j := 1
		for j < len(query) && lowerByte(text[i+j]) == query[j] {
			j++
		}
		if j == len(query) {
			return i
		}
	}
	return -1
}

// isWordByte reports whether a byte is part of a word.
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// textScore ranks how well a query matches one text: the whole text, its start, the start of
// one of its words, or anywhere inside it. The scores are parts of the full score.
func textScore(text, query string, exact, prefix, word, inside int) int {
	at := indexFold(text, query)
	if at < 0 {
		return 0
	}
	if at == 0 {
		if len(text) == len(query) {
			return exact
		}
		return prefix
	}
	for at >= 0 {
		before := text[at-1]
		if !isWordByte(before) || (before >= 'a' && before <= 'z' && text[at] >= 'A' && text[at] <= 'Z') {
			return word
		}
		next := indexFold(text[at+1:], query)
		if next < 0 {
			break
		}
		at += 1 + next
	}
	return inside
}

// score ranks one item for a query in lower case. Zero means no match.
func (g *Graph) score(i int32, query string) int {
	n := &g.n[i]
	best := textScore(n.label, query, 100, 80, 60, 40)
	if n.kind != kindSymbol && n.path != "" {
		if s := textScore(n.path, query, 95, 50, 45, 30); s > best {
			best = s
		}
		if best < 90 {
			if s := textScore(baseOf(n.path), query, 90, 70, 55, 35); s > best {
				best = s
			}
		}
	}
	switch n.kind {
	case kindFile:
		// The name of a file without its ending is a whole name too.
		if base := baseOf(n.path); best < 90 && len(base) > len(query) && base[len(query)] == '.' && indexFold(base, query) == 0 {
			best = 90
		}
	case kindEndpoint:
		ep := g.scan.GetEndpoints()[n.ref]
		if s := textScore(ep.GetAddress(), query, 95, 65, 55, 45); s > best {
			best = s
		}
	case kindStore:
		if s := textScore(g.scan.GetStores()[n.ref].GetName(), query, 96, 75, 55, 35); s > best {
			best = s
		}
		if s := textScore(n.id[2:], query, 95, 75, 55, 35); s > best {
			best = s
		}
	case kindExternal:
		if s := textScore(g.scan.GetExternals()[n.ref].GetName(), query, 96, 75, 55, 35); s > best {
			best = s
		}
		if s := textScore(n.id[2:], query, 95, 75, 55, 35); s > best {
			best = s
		}
	case kindArea:
		if s := textScore(n.id[2:], query, 95, 75, 55, 35); s > best {
			best = s
		}
	}
	if best == 0 && len(query) >= 3 && n.summary != "" && indexFold(n.summary, query) >= 0 {
		best = 10
	}
	return best
}

// searchKindOrder puts the kinds that a person most often looks for first among equal matches.
var searchKindOrder = [...]int{kindSystem: 0, kindArea: 1, kindFile: 2, kindEndpoint: 3, kindStore: 4, kindSymbol: 5, kindFolder: 6, kindExternal: 7}

// found is one result of a search before it becomes a hit.
type found struct {
	node  int32
	score int
}

// find returns every item that matches a query, best first.
func (g *Graph) find(query string, kinds []lgtmv1.ArchitectureItemKind) []found {
	query = strings.ToLower(strings.TrimSpace(query))
	if len(query) > 200 {
		query = query[:200]
	}
	if query == "" {
		return nil
	}
	mask := uint32(0)
	for _, k := range kinds {
		mask |= 1 << uint(k)
	}
	words := strings.Fields(query)
	var out []found
	for i := range g.n {
		if mask != 0 && mask&(1<<uint(g.n[i].kind)) == 0 {
			continue
		}
		s := g.score(int32(i), query)
		if s == 0 && len(words) > 1 {
			// Several words match when each of them matches. The weakest word decides.
			s = 1000
			for _, w := range words {
				ws := g.score(int32(i), w)
				if ws < s {
					s = ws
				}
			}
			if s > 0 {
				s = s/2 + 1
			}
		}
		if s > 0 {
			out = append(out, found{node: int32(i), score: s})
		}
	}
	sort.Slice(out, func(x, y int) bool {
		a, b := out[x], out[y]
		if a.score != b.score {
			return a.score > b.score
		}
		na, nb := &g.n[a.node], &g.n[b.node]
		if na.kind != nb.kind {
			return searchKindOrder[na.kind] < searchKindOrder[nb.kind]
		}
		if ea, eb := na.flags&flagEntry, nb.flags&flagEntry; ea != eb {
			return ea > eb
		}
		if g.depth[a.node] != g.depth[b.node] {
			return g.depth[a.node] < g.depth[b.node]
		}
		if len(na.label) != len(nb.label) {
			return len(na.label) < len(nb.label)
		}
		return na.id < nb.id
	})
	return out
}

// Search finds items by name, path, address or description. The best matches come first: a
// whole name, then the start of a name, then the start of a word, then any part.
func (g *Graph) Search(query string, kinds []lgtmv1.ArchitectureItemKind) *lgtmv1.SearchArchitectureResponse {
	all := g.find(query, kinds)
	out := &lgtmv1.SearchArchitectureResponse{Total: uint32(len(all))}
	for i, f := range all {
		if i >= MaxHits {
			break
		}
		board := g.parent[f.node]
		if board < 0 {
			board = 0
		}
		out.Hits = append(out.Hits, &lgtmv1.ArchitectureHit{Card: g.card(f.node), BoardId: g.n[board].id, Breadcrumbs: g.crumbs(f.node)})
	}
	return out
}
