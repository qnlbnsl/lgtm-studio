package graph

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The descriptions of single files and routes. The dedicated agent writes them in bounded batches
// with architecture_describe after its boundaries were accepted, and the server saves each one
// apart from the plan, with the fingerprint of what it describes. A graph applies them like the
// corrections of the person: over the plan, under the corrections. So a new plan keeps them, a
// refresh keeps them for files that did not change, and an interrupted job resumes with the items
// that are still missing.
//
// Only the important files and routes need a description (importance.go), and only they show one.
// Every other file or route shows the leading comment of its code, or nothing beyond its real name.
// A description that is filler (wording.go) neither shows nor counts. An agent that cannot
// describe an item leaves it out: the server saves an empty description for the item's content, the
// map shows the comment of the code, and nobody asks for the item again until it changes.
//
// The server keeps a few descriptions of one item, one for each content that was described. A
// graph takes the one of its own content, so an earlier graph keeps its descriptions after a later
// graph described the changed file, and a checkout that returns to earlier content needs no new
// description.

// SharedSummaryLimit is how many other items may carry the same sentence as one description. It
// applies to the descriptions of a plan and of architecture_describe alike.
const SharedSummaryLimit = 2

// Description is one saved description of a file or a route.
type Description struct {
	// Item is the identifier of the item when it was described, such as `f:web/app.ts` or `e:...`.
	Item string
	// Fingerprint is the hash of the file's content when it was described. Signature is the hash of
	// what the description depends on: the file's exported names, its routes and its leading
	// comment, or the method, address and handler of a route.
	Fingerprint, Signature string
	Label, Summary         string
	// Technical is the sentence in developer terms. May be empty.
	Technical string
	// Review says that the description came from a gone item that a refresh paired with this one,
	// and that this item differs from what was described, so the description needs a new look.
	Review bool
	// Refused says why the saved text does not count (wording.go). It is empty for an accepted one.
	Refused string
}

// leftOut says that the agent left the item without a description.
func (d *Description) leftOut() bool {
	return strings.TrimSpace(d.Label) == "" && strings.TrimSpace(d.Summary) == ""
}

// The state of a required item's description.
const (
	describedNone = iota
	// describedYes is a description that matches the item as it is.
	describedYes
	// describedReview is a description whose item changed what it offers: it is shown, and it
	// needs a new look before the item counts as described.
	describedReview
	// describedLeft is an item that the agent left without a description.
	describedLeft
)

// fingerprintOf returns the fingerprint and the signature of a file or a route as it is now.
func (g *Graph) fingerprintOf(i int32) (fingerprint, signature string) {
	n := &g.n[i]
	if n.file < 0 {
		return "", ""
	}
	f := g.scan.GetFiles()[n.file]
	if n.kind == kindEndpoint {
		ep := g.scan.GetEndpoints()[n.ref]
		return f.GetHash(), ep.GetMethod() + " " + ep.GetAddress() + " " + ep.GetSymbol()
	}
	signature = f.GetSignature()
	if signature == "" {
		// A scan without signatures falls back to the content, so any change asks for a new look.
		signature = f.GetHash()
	}
	return f.GetHash(), signature
}

// applyDescriptions gives the required items their saved descriptions. An item without a
// description of its own may take the description of an item that the graph no longer holds, when
// a rule of followMoves pairs the two without doubt.
//
// Input.Descriptions may hold several descriptions of one item, the newest first. The item takes
// the one of its content, else the one of its signature, else the newest, which then needs a new look.
func (b *builder) applyDescriptions() {
	g := b.g
	g.described = map[int32]uint8{}
	byItem := make(map[string][]*Description, len(b.in.Descriptions))
	for i := range b.in.Descriptions {
		d := &b.in.Descriptions[i]
		byItem[d.Item] = append(byItem[d.Item], d)
	}
	// The sentences that items carry, for the rule that few items share one: the newest saved
	// description of each item, and the plan's description of an item without a saved one.
	b.sentences = map[string]map[string]bool{}
	carry := func(item, summary string) {
		key := strings.ToLower(strings.TrimSpace(summary))
		if key == "" {
			return
		}
		if b.sentences[key] == nil {
			b.sentences[key] = map[string]bool{}
		}
		b.sentences[key][item] = true
	}
	for item, versions := range byItem {
		carry(item, versions[0].Summary)
	}
	for at, index := range b.planned {
		if id := g.n[at].id; byItem[id] == nil {
			carry(id, g.plan.GetDescriptions()[index].GetSummary())
		}
	}
	moved := b.followMoves(byItem)

	// What each item would show, and which of these texts are filler.
	type choice struct {
		d *Description
		// plan is the index of the plan's description, or -1 for a saved one.
		plan           int
		moved, changed bool
	}
	chosen := map[int32]choice{}
	wording := NewWording()
	for i := range g.n {
		at := int32(i)
		if kind := g.n[at].kind; kind != kindFile && kind != kindEndpoint {
			continue
		}
		fingerprint, signature := g.fingerprintOf(at)
		c := choice{d: pickDescription(byItem[g.n[at].id], fingerprint, signature), plan: -1}
		if m, ok := moved[at]; c.d == nil && ok {
			c.d, c.moved, c.changed = m.d, true, m.changed
		}
		if index, ok := b.planned[at]; c.d == nil && ok {
			p := g.plan.GetDescriptions()[index]
			c.plan = index
			c.d = &Description{Item: g.n[at].id, Fingerprint: fingerprint, Signature: signature, Label: strings.TrimSpace(p.GetLabel()),
				Summary: strings.TrimSpace(p.GetSummary()), Technical: strings.TrimSpace(p.GetTechnical())}
		}
		if c.d == nil {
			continue
		}
		chosen[at] = c
		if !c.d.leftOut() {
			if target, ok := g.DescriptionTarget(g.n[at].id); ok {
				g.worded = append(g.worded, wordedItem{target, c.d})
				wording.Put(target, c.d.Label, c.d.Summary, c.d.Technical)
			}
		}
	}
	accepted := map[string]bool{}
	g.filler = map[int32]string{}
	for at, c := range chosen {
		if c.d.leftOut() {
			continue
		}
		// A refusal stays with the text, also when the other items that made it filler change.
		reason := c.d.Refused
		if reason == "" && c.plan >= 0 {
			reason = b.checkPlanned(at, c.d)
		}
		if reason == "" {
			if reason = wording.Refuse(g.n[at].id); reason != "" {
				d := *c.d
				d.Refused = reason
				g.refused = append(g.refused, d)
			}
		}
		if reason != "" {
			g.filler[at] = reason
			continue
		}
		accepted[g.n[at].id] = true
	}
	b.chooseRequired(accepted)

	for i := range g.n {
		at := int32(i)
		c, ok := chosen[at]
		if !g.required[at] {
			if ok && c.plan >= 0 {
				b.refusePlanned(c.plan, "The map needs no description of this item and shows the comment of its code.")
			}
			continue
		}
		state := uint8(describedNone)
		fingerprint, signature := g.fingerprintOf(at)
		shows := false
		switch {
		case !ok:
		case c.d.leftOut():
			// Any change of the content asks for the item again.
			if c.d.Fingerprint == fingerprint {
				state = describedLeft
			}
		case g.filler[at] != "":
			if c.plan >= 0 {
				b.refusePlanned(c.plan, g.filler[at])
			}
		default:
			shows, state = true, describedYes
			if c.changed || !c.moved && (c.d.Review || c.d.Fingerprint != fingerprint && c.d.Signature != signature) {
				state = describedReview
			}
		}
		if !g.derived {
			// Only a map that an agent drew asks for descriptions.
			g.described[at] = state
		}
		if !shows {
			continue
		}
		if c.moved || c.plan >= 0 {
			// The description is saved under the item's own identifier with the item's content, so that
			// it stays when the identifier or the plan that it came from goes. One that the item outgrew
			// on the way keeps its mark.
			g.fromPlan = append(g.fromPlan, Description{Item: g.n[at].id, Fingerprint: fingerprint, Signature: signature,
				Label: strings.TrimSpace(c.d.Label), Summary: strings.TrimSpace(c.d.Summary), Technical: strings.TrimSpace(c.d.Technical), Review: c.changed})
		}
		g.n[at].label, g.n[at].summary, g.n[at].by = strings.TrimSpace(c.d.Label), strings.TrimSpace(c.d.Summary), byAgent
		if technical := strings.TrimSpace(c.d.Technical); technical != "" {
			g.technical[at] = technical
		}
	}
	b.applyServiceMarks(byItem)
}

// applyServiceMarks gives the packages that the dedicated agent marked as outside services their
// mark. The parity work of 2026-12-19 follows Floorplan, where the author of the map picks the
// meaningful outside packages: a mark is a description of a package's identifier, which only
// architecture_describe saves for the repository of its analysis. The server never guesses a
// service from the name of a package, so an unmarked package stays a package.
func (b *builder) applyServiceMarks(byItem map[string][]*Description) {
	g := b.g
	for i, xn := range g.extNode {
		if xn < 0 || !markable(b.scan.GetExternals()[i]) {
			continue
		}
		versions := byItem[g.n[xn].id]
		if len(versions) == 0 {
			continue
		}
		d := versions[0]
		label := strings.TrimSpace(d.Label)
		if label == "" {
			continue
		}
		g.n[xn].label = label
		if summary := strings.TrimSpace(d.Summary); summary != "" {
			g.n[xn].summary = summary
		}
		if technical := strings.TrimSpace(d.Technical); technical != "" {
			g.technical[xn] = technical
		}
		g.n[xn].by = byAgent
		g.n[xn].flags |= flagService
	}
}

// markable reports whether the agent may mark an external of the scan as an outside service: a
// package that the scan recorded and that does not come with the language.
func markable(x *linkv1.ArchitectureScanExternal) bool {
	return x.GetKind() == "package" && !builtinExternal(x.GetId())
}

// carried is a description that follows an item to its new identifier.
type carried struct {
	d *Description
	// changed says that the item also changed on the way, so the description needs a new look.
	changed bool
}

// followMoves pairs the files and routes without a description of their own with the gone items:
// items of saved descriptions that the graph no longer holds. The rules go from the strongest to
// the weakest.
//
//  1. A file has the content of a gone file, and no other file of the scan has that content.
//  2. A file has the signature of a gone file: the same package, leading comment, exported names
//     and routes, as after a rename with an edit inside a body. The file must have a leading
//     comment, an exported definition or a route, so that two files that offer nothing do not
//     pass for one another.
//  3. A file has the name, the language and the exported definitions of a gone file of the
//     previous scan, as after a move to another folder with an edit.
//  4. A route has the kind, the method, the file and the handler of a gone route of the previous
//     scan, as after a change of its address.
//
// A rule pairs two items only when each of them meets the rule with the other alone. An item that
// a rule finds in a tie is left to no weaker rule, so it needs a new description. A description
// that moves to an item whose content or address changed is marked for a new look.
func (b *builder) followMoves(byItem map[string][]*Description) map[int32]carried {
	g := b.g
	out := map[int32]carried{}
	gone := map[string]bool{}
	for item := range byItem {
		if _, still := g.byID[item]; !still {
			gone[item] = true
		}
	}
	var fresh []int32
	for i := range g.n {
		at := int32(i)
		if n := &g.n[at]; (n.kind == kindFile || n.kind == kindEndpoint) && n.file >= 0 && len(byItem[n.id]) == 0 {
			fresh = append(fresh, at)
		}
	}
	if len(gone) == 0 || len(fresh) == 0 {
		return out
	}
	spentNode, spentItem := map[int32]bool{}, map[string]bool{}
	type pair struct {
		at   int32
		item string
		d    *Description
	}
	// decide keeps the pairs of one rule whose two items appear in no other pair of that rule, and
	// spends every item that the rule found.
	decide := func(pairs []pair) {
		nodes, items := map[int32]int{}, map[string]int{}
		for _, p := range pairs {
			nodes[p.at]++
			items[p.item]++
		}
		for _, p := range pairs {
			if nodes[p.at] == 1 && items[p.item] == 1 {
				fingerprint, signature := g.fingerprintOf(p.at)
				changed := p.d.Fingerprint != fingerprint || g.n[p.at].kind == kindEndpoint && p.d.Signature != signature
				out[p.at] = carried{d: p.d, changed: changed}
			}
			spentNode[p.at], spentItem[p.item] = true, true
		}
	}
	// open lists the new items of a kind that no rule has spent.
	open := func(kind lgtmv1.ArchitectureItemKind) []int32 {
		var list []int32
		for _, at := range fresh {
			if g.n[at].kind == kind && !spentNode[at] {
				list = append(list, at)
			}
		}
		return list
	}
	// goneFiles lists the gone files that no rule has spent, in a fixed order.
	goneFiles := func() []string {
		var list []string
		for item := range gone {
			if strings.HasPrefix(item, "f:") && !spentItem[item] {
				list = append(list, item)
			}
		}
		sort.Strings(list)
		return list
	}
	// withVersion pairs a new item with each gone file that has a description meeting a test.
	withVersion := func(pairs []pair, at int32, items []string, meets func(*Description) bool) []pair {
		for _, item := range items {
			for _, d := range byItem[item] {
				if meets(d) {
					pairs = append(pairs, pair{at, item, d})
					break
				}
			}
		}
		return pairs
	}
	files := b.scan.GetFiles()

	// 1. The same content, which one file of the scan has, so that a copy takes nothing.
	sameContent := map[string]int{}
	for _, f := range files {
		if f.GetHash() != "" {
			sameContent[f.GetHash()]++
		}
	}
	var pairs []pair
	candidates := goneFiles()
	for _, at := range open(kindFile) {
		fingerprint, _ := g.fingerprintOf(at)
		if fingerprint != "" && sameContent[fingerprint] == 1 {
			pairs = withVersion(pairs, at, candidates, func(d *Description) bool { return d.Fingerprint == fingerprint })
		}
	}
	decide(pairs)

	// 2. The same signature, which names something.
	answers := map[string]bool{}
	for _, ep := range b.scan.GetEndpoints() {
		answers[ep.GetPath()] = true
	}
	pairs = nil
	candidates = goneFiles()
	for _, at := range open(kindFile) {
		f := files[g.n[at].file]
		if namesSomething(f, answers[f.GetPath()]) {
			pairs = withVersion(pairs, at, candidates, func(d *Description) bool { return d.Signature == f.GetSignature() })
		}
	}
	decide(pairs)

	previous := b.in.Previous
	if previous == nil {
		return out
	}
	// 3. The same file name, language and exported definitions, in another folder.
	shapes := map[string][]string{}
	previousHash := map[string]string{}
	for _, f := range previous.GetFiles() {
		item := "f:" + f.GetPath()
		previousHash[item] = f.GetHash()
		if gone[item] && !spentItem[item] {
			if shape := exportedShape(f); shape != "" {
				shapes[shape] = append(shapes[shape], item)
			}
		}
	}
	pairs = nil
	for _, at := range open(kindFile) {
		if shape := exportedShape(files[g.n[at].file]); shape != "" {
			for _, item := range shapes[shape] {
				pairs = append(pairs, pair{at, item, versionOf(byItem[item], previousHash[item])})
			}
		}
	}
	decide(pairs)

	// 4. The same handler of a route at another address.
	handlers := map[string][]string{}
	for _, ep := range previous.GetEndpoints() {
		if item := "e:" + ep.GetId(); gone[item] && !spentItem[item] {
			if key := handlerOf(ep); key != "" {
				handlers[key] = append(handlers[key], item)
			}
		}
	}
	pairs = nil
	for _, at := range open(kindEndpoint) {
		if key := handlerOf(b.scan.GetEndpoints()[g.n[at].ref]); key != "" {
			for _, item := range handlers[key] {
				pairs = append(pairs, pair{at, item, byItem[item][0]})
			}
		}
	}
	decide(pairs)
	return out
}

// namesSomething says whether a file's signature tells the file apart from the other files of its
// package: the scan gave it a signature of its own, and the file has a leading comment, an exported
// definition or a route.
func namesSomething(f *linkv1.ArchitectureScanFile, answers bool) bool {
	if f.GetSignature() == "" || f.GetSignature() == f.GetHash() {
		return false
	}
	if f.GetDoc() != "" || answers {
		return true
	}
	for _, s := range f.GetSymbols() {
		if s.GetExported() {
			return true
		}
	}
	return false
}

// exportedShape is the file name, the language and the sorted exported definitions of a file, or
// "" when the file exports nothing.
func exportedShape(f *linkv1.ArchitectureScanFile) string {
	var names []string
	for _, s := range f.GetSymbols() {
		if s.GetExported() {
			names = append(names, s.GetKind()+" "+s.GetReceiver()+" "+s.GetName())
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return baseOf(f.GetPath()) + "\x00" + f.GetLanguage() + "\x00" + strings.Join(names, "\x00")
}

// handlerOf is the kind, the method, the file and the definition that answer a route, or "" when
// the scan names no handler.
func handlerOf(ep *linkv1.ArchitectureScanEndpoint) string {
	if ep.GetPath() == "" || ep.GetSymbol() == "" {
		return ""
	}
	return ep.GetKind().String() + "\x00" + ep.GetMethod() + "\x00" + ep.GetPath() + "\x00" + ep.GetSymbol()
}

// versionOf returns the description of one content among the versions of an item, else the newest.
func versionOf(versions []*Description, fingerprint string) *Description {
	for _, d := range versions {
		if d.Fingerprint == fingerprint {
			return d
		}
	}
	return versions[0]
}

// pickDescription chooses among the saved descriptions of one item, the newest first: the one of
// the item's content, else the one of its signature, else the newest.
func pickDescription(versions []*Description, fingerprint, signature string) *Description {
	for _, d := range versions {
		if d.Fingerprint == fingerprint {
			return d
		}
	}
	for _, d := range versions {
		if d.Signature == signature {
			return d
		}
	}
	if len(versions) > 0 {
		return versions[0]
	}
	return nil
}

// checkPlanned says why the plan's description of an item does not count, by the same checks as a
// description of architecture_describe, or returns "".
func (b *builder) checkPlanned(at int32, d *Description) string {
	target, ok := b.g.DescriptionTarget(d.Item)
	if !ok {
		return "It names no file or route."
	}
	if reason := CheckDescription(target, d.Label, d.Summary); reason != "" {
		return reason
	}
	if reason := CheckTechnical(d.Summary, d.Technical); reason != "" {
		return reason
	}
	others := 0
	for item := range b.sentences[strings.ToLower(d.Summary)] {
		if item != b.g.n[at].id {
			others++
		}
	}
	if others >= SharedSummaryLimit {
		return "Other items carry the same sentence. Say what this one does on its own."
	}
	return ""
}

// refusePlanned keeps why a description of the plan does not count.
func (b *builder) refusePlanned(index int, reason string) {
	if b.g.planRefused == nil {
		b.g.planRefused = map[int]string{}
	}
	b.g.planRefused[index] = reason
}

// wordedItem is an item with the description that the map holds for it.
type wordedItem struct {
	target DescriptionTarget
	d      *Description
}

// Wording returns the shapes of the descriptions that the map holds, to check new ones against.
func (g *Graph) Wording() *Wording {
	w := NewWording()
	for _, item := range g.worded {
		w.Put(item.target, item.d.Label, item.d.Summary, item.d.Technical)
	}
	return w
}

// PlanDescriptions returns the descriptions that count for items without a saved one of their
// own: the plan's, and those that followed a file to its new path. The server saves them.
func (g *Graph) PlanDescriptions() []Description { return g.fromPlan }

// DescriptionProgress counts the items that need a description, those that have one that matches
// them, and those whose description needs a new look. An item that the agent left out needs none.
func (g *Graph) DescriptionProgress() (done, required, review int) {
	for _, state := range g.described {
		if state == describedLeft {
			continue
		}
		required++
		switch state {
		case describedYes:
			done++
		case describedReview:
			review++
		}
	}
	return done, required, review
}

// DescriptionTarget is what the server needs to check and save one description.
type DescriptionTarget struct {
	// Item is the identifier of the item, Path its file and Kind "file", "route" or "package". A
	// description of a package marks it as an outside service.
	Item, Path, Kind string
	// Required says that the item counts toward a complete analysis.
	Required               bool
	Fingerprint, Signature string
	// names are the words that only repeat what the scan knows: the parts of the path and the
	// names that the file defines.
	names map[string]bool
	base  string
}

// DescriptionTarget resolves a reference of the agent to a file or a route that can be described.
func (g *Graph) DescriptionTarget(reference string) (DescriptionTarget, bool) {
	at := g.resolve(reference)
	if at < 0 {
		return DescriptionTarget{}, false
	}
	n := &g.n[at]
	if n.kind == kindExternal {
		// Only a package that this repository's scan recorded can be marked. Its words are its
		// identifier, so that the sentence says more than the name of the package.
		x := g.scan.GetExternals()[n.ref]
		if !markable(x) {
			return DescriptionTarget{}, false
		}
		t := DescriptionTarget{Item: n.id, Kind: "package", Fingerprint: "package", Signature: x.GetId(), names: map[string]bool{}}
		for _, word := range words(x.GetId() + " " + x.GetName()) {
			t.names[word] = true
		}
		return t, true
	}
	if n.kind != kindFile && n.kind != kindEndpoint {
		return DescriptionTarget{}, false
	}
	t := DescriptionTarget{Item: n.id, Path: n.path, Kind: "file", Required: g.required[at] && !g.derived, names: map[string]bool{}}
	if n.kind == kindEndpoint {
		t.Kind = "route"
	}
	t.Fingerprint, t.Signature = g.fingerprintOf(at)
	t.base = strings.ToLower(baseOf(n.path))
	for _, word := range words(n.path) {
		t.names[word] = true
	}
	if n.file >= 0 {
		for _, s := range g.scan.GetFiles()[n.file].GetSymbols() {
			for _, word := range words(s.GetName()) {
				t.names[word] = true
			}
		}
	}
	if n.kind == kindEndpoint {
		ep := g.scan.GetEndpoints()[n.ref]
		for _, word := range words(ep.GetAddress() + " " + ep.GetSymbol() + " " + ep.GetMethod()) {
			t.names[word] = true
		}
	}
	return t, true
}

// words splits a name or a path into lower-case words: by separators and by the humps of camel
// case.
func words(text string) []string {
	var out []string
	var current []rune
	flush := func() {
		if len(current) > 0 {
			out = append(out, strings.ToLower(string(current)))
			current = current[:0]
		}
	}
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if i > 0 && unicode.IsUpper(r) && len(current) > 0 && unicode.IsLower(runes[i-1]) {
				flush()
			}
			current = append(current, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

// fillerWords add nothing to what the scan already says about an item.
var fillerWords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "of": true, "to": true, "in": true, "for": true,
	"on": true, "with": true, "by": true, "from": true, "as": true, "at": true, "is": true, "are": true, "it": true,
	"its": true, "this": true, "that": true, "these": true, "file": true, "files": true, "module": true, "code": true,
	"defines": true, "define": true, "contains": true, "contain": true, "exports": true, "export": true,
	"implements": true, "implementation": true, "includes": true, "holds": true, "has": true, "provides": true,
	"function": true, "functions": true, "class": true, "classes": true, "type": true, "types": true,
	"helper": true, "helpers": true, "utility": true, "utilities": true, "util": true, "utils": true, "logic": true,
	"handles": true, "handler": true, "related": true, "stuff": true, "various": true, "some": true, "misc": true,
	"go": true, "ts": true, "tsx": true, "js": true, "py": true, "rs": true, "more": true, "main": true,
}

// CheckDescription returns why a description is not useful, or "" when it is. It refuses a name
// that only repeats the file's name, a sentence that only restates the path and the defined names,
// and texts that are too short or too long to read. The caller refuses a sentence that many items
// share.
func CheckDescription(t DescriptionTarget, label, summary string) string {
	label, summary = strings.TrimSpace(label), strings.TrimSpace(summary)
	labelWords := strings.Fields(label)
	switch {
	case label == "":
		return "The name is empty. Give a plain name of two to six words."
	case len(labelWords) > 8 || len(label) > 80:
		return "The name is too long. Use two to six words."
	case strings.ContainsAny(label, "/\\"):
		return "The name is a path. Give a plain name, such as Order store."
	}
	stem := strings.TrimSuffix(t.base, extensionOf(t.base))
	if norm := strings.ToLower(strings.Join(words(label), "")); norm == strings.Join(words(stem), "") || norm == strings.Join(words(t.base), "") {
		return fmt.Sprintf("The name only repeats the file name %q. Say what the item is for, in plain words.", t.base)
	}
	if len(labelWords) == 1 && strings.IndexFunc(label[1:], unicode.IsUpper) >= 0 || strings.Contains(label, "_") {
		return "The name is an identifier. Give a plain name of two to six words."
	}
	summaryWords := strings.Fields(summary)
	switch {
	case summary == "":
		return "The sentence is empty. Say in one sentence what the item does for the product."
	case len(summaryWords) < 5:
		return "The sentence is too short. Say in one sentence of at least five words what the item does for the product."
	case len(summary) > 400:
		return "The sentence is too long. Keep it to one sentence of at most 400 bytes."
	case strings.EqualFold(summary, label):
		return "The sentence repeats the name. Say what the item does for the product."
	case t.Path != "" && strings.Contains(summary, t.Path):
		return "The sentence restates the path. Say what the item does for the product."
	}
	fresh := 0
	for _, word := range words(summary) {
		if !fillerWords[word] && !t.names[word] && len(word) > 1 {
			fresh++
		}
	}
	if fresh < 2 {
		return "The sentence only restates the path and the defined names. Say what the item does for the product, in words that a newcomer understands."
	}
	return ""
}

// secretPatterns find text that looks like a key, a token or a password: the prefixes of common
// keys, a private key block, a web token, and a name of a secret followed by its value.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(sk|pk|rk)_(live|test)_[A-Za-z0-9]{6,}`),
	regexp.MustCompile(`\b(sk|ghp|gho|ghs|ghu|github_pat|xox[abprs]|glpat)[-_][A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{12,}`),
	regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)\s*[:=]`),
}

// longToken finds a run of letters and digits long enough to be a generated key.
var longToken = regexp.MustCompile(`[A-Za-z0-9_+/=-]{24,}`)

// looksLikeSecret reports whether a text holds something that looks like a secret.
func looksLikeSecret(text string) bool {
	for _, p := range secretPatterns {
		if p.MatchString(text) {
			return true
		}
	}
	for _, run := range longToken.FindAllString(text, -1) {
		if strings.IndexFunc(run, unicode.IsDigit) >= 0 && strings.IndexFunc(run, unicode.IsLetter) >= 0 {
			return true
		}
	}
	return false
}

// codeInName finds what only code holds: brackets, operators, quotes for strings, and a member
// such as `runner.send`.
var codeInName = regexp.MustCompile("[(){}\\[\\]<>;=`$|&*#:\"]|[A-Za-z]\\.[A-Za-z]")

// CheckServiceMark returns why the mark of a package as an outside service cannot be saved, or "".
// The name is shown on the overview of several repositories, so it holds no path, no code and
// nothing that looks like a secret, and neither does the sentence hold a secret. CheckDescription
// judges the rest of the name and the sentence.
func CheckServiceMark(label, summary string) string {
	label = strings.TrimSpace(label)
	switch {
	case looksLikeSecret(label) || looksLikeSecret(summary):
		return "The text looks like a key, a token or a password. Give the plain name of the service and say what the product uses it for."
	case strings.ContainsAny(label, "/\\"):
		return "The name is a path. Give the plain name of the service, such as Text messages."
	case codeInName.MatchString(label):
		return "The name holds code. Give the plain name of the service, such as Text messages."
	}
	return ""
}

// extensionOf returns the extension of a file name with its dot, or "".
func extensionOf(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		return name[dot:]
	}
	return ""
}

// PendingItem is one item that still needs a description, with the facts of the scan that the
// agent needs to describe it without reading the whole file.
type PendingItem struct {
	Item, Path, Kind, Area string
	// Review says that the item had a description and changed what it offers since.
	Review bool
	// Facts are short lines: the leading comment, the definitions, the routes and the users.
	Facts []string
}

// PendingDescriptions lists the required items without a matching description, in the order of
// the tree, so that one batch covers the files of one area. It lists at most limit items and
// returns how many there are in all. A list of items that is not nil narrows both to those items.
func (g *Graph) PendingDescriptions(limit int, only []string) ([]PendingItem, int) {
	var waiting []int32
	held := make(map[string]bool, len(only))
	for _, item := range only {
		held[item] = true
	}
	for at, state := range g.described {
		if state != describedYes && state != describedLeft && (only == nil || held[g.n[at].id]) {
			waiting = append(waiting, at)
		}
	}
	sort.Slice(waiting, func(x, y int) bool { return g.pre[waiting[x]] < g.pre[waiting[y]] })
	total := len(waiting)
	if len(waiting) > limit {
		waiting = waiting[:limit]
	}
	out := make([]PendingItem, 0, len(waiting))
	for _, at := range waiting {
		n := &g.n[at]
		item := PendingItem{Item: n.id, Path: n.path, Kind: "file", Review: g.described[at] == describedReview}
		if area := g.areaNodeOf(at); area > 0 {
			item.Area = g.n[area].label
		}
		if g.filler[at] != "" {
			item.Facts = append(item.Facts, "its last description did not count. "+g.filler[at])
		}
		files := g.scan.GetFiles()
		if n.kind == kindEndpoint {
			item.Kind = "route"
			ep := g.scan.GetEndpoints()[n.ref]
			item.Facts = append(item.Facts, clipFact("route: "+strings.TrimSpace(ep.GetMethod()+" "+ep.GetAddress())))
			if ep.GetSymbol() != "" {
				item.Facts = append(item.Facts, clipFact(fmt.Sprintf("handler: %s at line %d", ep.GetSymbol(), ep.GetLine())))
			}
			if ep.GetDoc() != "" {
				item.Facts = append(item.Facts, clipFact("comment: "+ep.GetDoc()))
			}
		} else if n.file >= 0 {
			f := files[n.file]
			item.Facts = append(item.Facts, fmt.Sprintf("%d lines of %s", f.GetLines(), nonEmpty(f.GetLanguage(), "code")))
			if f.GetDoc() != "" {
				item.Facts = append(item.Facts, clipFact("comment: "+f.GetDoc()))
			}
			var defined []string
			for _, s := range f.GetSymbols() {
				if len(defined) == 10 {
					break
				}
				if s.GetReceiver() == "" && s.GetName() != "" && (s.GetExported() || len(f.GetSymbols()) <= 10) {
					defined = append(defined, s.GetName())
				}
			}
			if len(defined) > 0 {
				item.Facts = append(item.Facts, clipFact("defines: "+strings.Join(defined, ", ")))
			}
			var routes []string
			for _, kid := range g.kids[at] {
				if g.n[kid].kind == kindEndpoint && len(routes) < 6 {
					routes = append(routes, g.n[kid].label)
				}
			}
			if len(routes) > 0 {
				item.Facts = append(item.Facts, clipFact("routes: "+strings.Join(routes, "; ")))
			}
			if users := g.usersOf(at, 4); len(users) > 0 {
				item.Facts = append(item.Facts, clipFact("used by: "+strings.Join(users, ", ")))
			}
		}
		out = append(out, item)
	}
	return out, total
}

// usersOf names up to limit files outside an item that connect to something inside it.
func (g *Graph) usersOf(at int32, limit int) []string {
	var out []string
	seen := map[string]bool{}
	a, b := g.edgeRangeIn(at)
	for _, ei := range g.ein[a:b] {
		from := g.n[g.level[g.edges[ei].from]]
		if from.path != "" && from.path != g.n[at].path && !seen[from.path] {
			seen[from.path] = true
			out = append(out, from.path)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

func clipFact(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 240 {
		cut := 237
		for cut > 0 && !utf8Start(text[cut]) {
			cut--
		}
		text = text[:cut] + "..."
	}
	return text
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func nonEmpty(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}

// CheckTechnical says what is wrong with the sentence in developer terms that sits beside a plain
// one, or returns "". The sentence may be absent. When present, it must add something: it may not
// repeat the plain sentence, and it stays one sentence.
func CheckTechnical(summary, technical string) string {
	technical = strings.TrimSpace(technical)
	switch {
	case technical == "":
		return ""
	case len(strings.Fields(technical)) < 4:
		return "The technical sentence is too short. Say in at least four words how the item works: the mechanism, the protocol or the pattern."
	case len(technical) > 400:
		return "The technical sentence is too long. Keep it to one sentence of at most 400 bytes."
	case strings.EqualFold(technical, strings.TrimSpace(summary)):
		return "The technical sentence repeats the plain one. Say how the item works in developer terms, or leave it out."
	}
	return ""
}

// Refused returns the descriptions that this build refused for the first time, with the reason.
func (g *Graph) Refused() []Description { return g.refused }
