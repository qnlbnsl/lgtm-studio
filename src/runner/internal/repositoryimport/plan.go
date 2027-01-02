// Package repositoryimport plans work from one pinned repository inventory.
package repositoryimport

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var (
	sourcePattern = regexp.MustCompile(`^(?:[a-zA-Z0-9_$@()\[\]-][a-zA-Z0-9_.$@()\[\]-]*/)*[a-zA-Z0-9_$-][a-zA-Z0-9_.$-]*#[a-zA-Z_$][a-zA-Z0-9_$]*(?:@[a-zA-Z0-9_-][a-zA-Z0-9_.-]*)?$`)
	pathPattern   = regexp.MustCompile("^0(/(0|[1-9][0-9]*))*$")
	invalid       = errors.New("invalid import inventory")
)

func validKey(value string) bool {
	return value != "" && len(value) <= 256 && strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validate(item *link.ImportItem) error {
	if !validKey(item.GetKey()) || (!item.Component && item.Source != "") || len(item.Source) > 256 || item.Source != "" && !sourcePattern.MatchString(item.Source) {
		return invalid
	}
	paths := map[string]bool{}
	for _, o := range item.Observations {
		if o == nil || len(o.Anchors) > 16 || len(o.Path) > 512 || !pathPattern.MatchString(o.Path) || paths[o.Path] || len(o.Source) > 256 || o.Source != "" && !sourcePattern.MatchString(o.Source) || len(o.Hints) > 64 || !validKey(o.Tag) || !validKey(o.Shape) {
			return invalid
		}
		paths[o.Path] = true
		for _, token := range o.Anchors {
			if !anchorPattern.MatchString(token) && !ownerPattern.MatchString(token) {
				return invalid
			}
		}
		for _, hint := range o.Hints {
			if !validKey(hint) {
				return invalid
			}
		}
	}
	return nil
}

type planner struct {
	anchors     anchorIndex
	tasks       map[string]*link.ImportTask
	questions   map[string]*link.ImportQuestion
	masters     map[string][]string
	shapes      map[string]string
	catalog     map[string]string
	definitions map[string]string
}

func questionID(reason, evidence string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(reason+"\x00"+evidence)))
}

func (p *planner) question(reason, evidence, key, path string) {
	id := questionID(reason, evidence)
	q := p.questions[id]
	if q == nil {
		q = &link.ImportQuestion{Id: id, Reason: reason}
		p.questions[id] = q
	}
	q.Occurrences = append(q.Occurrences, &link.ImportOccurrence{Item: key, Path: path})
}

func shapeOf(o *link.ImportObservation) string { return o.Tag + "\x00" + o.Shape }

// A different label or icon can change the structure of a known control.
// A tag can prompt a question, but cannot authorize a placement.
func variableControl(tag string) bool {
	switch tag {
	case "button", "a", "select", "textarea", "input", "label":
		return true
	}
	return false
}

type answerGroup struct {
	reason, evidence string
}

type answerPaths struct {
	all, unresolved []string
}

type answerGroups map[answerGroup]*answerPaths

type scopedAnswers struct {
	scope     string
	remaining map[[2]string]bool
	original  map[string]string
}

func (groups answerGroups) record(reason, evidence, path string, mapped bool) {
	if groups == nil {
		return
	}
	key := answerGroup{reason, evidence}
	g := groups[key]
	if g == nil {
		g = &answerPaths{}
		groups[key] = g
	}
	g.all = append(g.all, path)
	if !mapped {
		g.unresolved = append(g.unresolved, path)
	}
}

// Scope decisions to one state, its exact navigation and the observed set
// of paths. A group answer cannot silently exempt a new control on replay.
func (p *planner) resolveAnswers(item *link.ImportItem, groups answerGroups) scopedAnswers {
	s, d := item.Script, item.Declaration
	state := fmt.Sprintf("%q", []string{item.Key, d.GetSourcePath(), d.GetState(), s.GetRoute(), s.GetSelector(), s.GetFocus(), s.GetHover()})
	scope := questionID(state, fmt.Sprintf("%q", s.GetClicks()))
	remaining := map[[2]string]bool{}
	answers := scopedAnswers{scope: scope, remaining: remaining, original: map[string]string{}}
	for _, a := range s.GetNonComponents() {
		remaining[[2]string{a.Question, a.Path}] = true
	}
	for group, paths := range groups {
		id := questionID(group.reason, scope+"\x00"+group.evidence+"\x00"+strings.Join(paths.all, "\x00"))
		// If a proposed placement cannot contain its children, a reply
		// must also work when the rejected selector is gone on replay.
		if len(paths.unresolved) < len(paths.all) {
			for _, path := range paths.all {
				answers.original[path] = id
			}
		}
		if len(paths.unresolved) == 0 {
			continue
		}
		all := [2]string{id, "*"}
		if remaining[all] {
			delete(remaining, all)
			continue
		}
		q := &link.ImportQuestion{Id: id, Reason: group.reason}
		for _, path := range paths.unresolved {
			key := [2]string{id, path}
			if remaining[key] {
				delete(remaining, key)
			} else {
				q.Occurrences = append(q.Occurrences, &link.ImportOccurrence{Item: item.Key, Path: path})
			}
		}
		if len(q.Occurrences) > 0 {
			p.questions[id] = q
		}
	}
	return answers
}

// A source can render different tags, while styles are local to a tag.
func evidenceKey(tag, token string) string {
	if strings.HasPrefix(token, "css:") {
		return tag + "\x00" + token
	}
	return token
}

// Compute membership before applying a selector so a reply can map one
// occurrence and explain its sibling without invalidating the group.
func (p *planner) decision(o *link.ImportObservation, source, problem string) (string, string) {
	if source != "" || problem != "" && problem != "ambiguous-anchor" && problem != "incompatible-structure" {
		return "", ""
	}
	tokens := sortedTokens(o)
	// A checked source owns its decisions. Wrappers and shared styles
	// can prompt an investigation only when no checked definition matches.
	var evidence string
	for _, token := range tokens {
		evidence += p.definitions[token]
	}
	if evidence == "" {
		for _, token := range tokens {
			evidence += p.catalog[evidenceKey(o.Tag, token)]
		}
	}
	if problem == "" {
		if o.Atomic {
			return "", ""
		}
		// A shared icon class does not nominate a different glyph.
		if o.Tag == "svg" && !componentEvidence(o) && !slices.ContainsFunc(tokens, ownerToken) {
			evidence = ""
		}
		if evidence == "" {
			definitions, known := p.shapes[shapeOf(o)]
			// A tag alone is enough to ask, but adding another master
			// of that tag with unrelated evidence cannot change the answer.
			_, control := p.shapes[o.Tag]
			if definitions == "" && !control && !(known && componentEvidence(o)) {
				return "", ""
			}
			// A plain control's shape can prompt a question. Another
			// master with the same shape says nothing about the answer.
			if !control {
				evidence = definitions
			}
		}
		problem = "unanchored"
	}
	return problem, signature(o, tokens) + "\x00" + evidence
}

// A structure can nominate an investigation. Only a unique, exact source
// binding in the inventory can authorize a placement. A selector is a hint.
func (p *planner) observe(item *link.ImportItem, o *link.ImportObservation, region bool, parent *instanceScope, groups answerGroups) {
	inInstance := parent != nil
	if item.Component && o.Path == "0" {
		if o.Source != "" && sourceKey(item.Source) != sourceKey(o.Source) {
			p.question("conflicting-root", item.Source+"\x00"+o.Source, item.Key, o.Path)
		}
		return
	}
	// A vector beyond the visible edge of a partially clipped component
	// still has a measured slot inside that instance. It has no separate
	// placement on the screen when the enclosing item is a loose layer.
	vectorSlot := o.Atomic && o.Clipped && o.Tag == "svg"
	if vectorSlot && !inInstance && len(o.Hints) == 0 {
		return
	}
	hints := slices.Clone(o.Hints)
	slices.Sort(hints)
	hints = slices.Compact(hints)
	evidence := o.Source + "\x00" + strings.Join(hints, "\x00")
	source, anchor, problem := o.Source, "", ""
	if source == "" {
		source, anchor, problem = p.anchors.match(o, hints)
		if len(hints) == 0 {
			if reason, group := p.decision(o, source, problem); reason != "" {
				// Only an unchanged raw control inherits the prior decision.
				// New matches and conflicting evidence still need resolution.
				if reason == "unanchored" && parent.reviewed(o) {
					return
				}
				groups.record(reason, group, o.Path, false)
				return
			}
		} else if problem == "" && groups != nil {
			unmapped, _, issue := p.anchors.match(o, nil)
			if reason, group := p.decision(o, unmapped, issue); reason != "" {
				groups.record(reason, group, o.Path, true)
			}
		}
		if problem != "" {
			p.question(problem, evidence+"\x00"+signature(o, sortedTokens(o)), item.Key, o.Path)
			return
		}
		evidence = source + "\x00" + strings.Join(hints, "\x00")
	}
	candidates := p.masters[sourceKey(source)]
	if len(candidates) > 1 && len(hints) == 1 {
		key := hints[0]
		if root := p.anchors.roots[key]; root != nil && sourceKey(p.anchors.sources[key]) == sourceKey(source) && (shapeOf(root) == shapeOf(o) || anchor == "mapping") {
			candidates = hints
			anchor = "mapping"
		}
	}
	switch {
	case o.Atomic && !(vectorSlot && inInstance) && (source != "" || len(hints) > 0):
		p.question("atomic", evidence, item.Key, o.Path)
	case source == "" && len(hints) == 0:
		group := signature(o, sortedTokens(o))
		if _, known := p.shapes[shapeOf(o)]; known && !inInstance {
			p.question("unidentified", group, item.Key, o.Path)
		} else if !o.Atomic && !inInstance {
			switch o.Tag {
			case "button", "a", "svg", "img", "i", "input", "select", "textarea", "section", "nav", "aside", "header", "footer", "dialog", "form", "article":
				region = true
			}
			if region {
				p.question("repeated", group, item.Key, o.Path)
			}
		}
	case len(candidates) != 1:
		p.question("unresolved-source", evidence, item.Key, o.Path)
	case len(hints) > 1 || len(hints) == 1 && hints[0] != candidates[0]:
		p.question("conflicting-hint", evidence, item.Key, o.Path)
	default:
		// A shared stylesheet token alone cannot prove that a replay
		// still has the same variant. Preserve the whole observed set.
		if anchor != "" && anchor != "mapping" {
			if tokens := sortedTokens(o); len(tokens) > 1 {
				anchor = fmt.Sprintf("set:%x", sha256.Sum256([]byte(strings.Join(tokens, "\x00"))))
			}
		}
		task := p.tasks[item.Key]
		task.Bindings = append(task.Bindings, &link.UiInstance{Path: o.Path, Key: candidates[0], Source: source, Shape: o.Shape, Anchor: anchor})
		task.Requires = append(task.Requires, candidates[0])
	}
}

// Only the nearest placed ancestor can vouch for an unlinked control.
// A changed or explicitly mapped container has no inherited decisions.
type instanceScope struct {
	path     string
	controls map[string]string
}

func (s *instanceScope) reviewed(o *link.ImportObservation) bool {
	if s == nil || s.controls == nil || !plainControl(o) {
		return false
	}
	relative := "0" + strings.TrimPrefix(o.Path, s.path)
	return s.controls[relative] == signature(o, sortedTokens(o))
}

// Plan has no drawing, file system or agent side effects. Sorting roots,
// occurrences and edges makes equivalent discoveries produce identical plans.
func Plan(inventory *link.ImportInventory) (*link.ImportPlan, error) {
	if inventory == nil {
		return nil, invalid
	}
	// Reuse large immutable observation lists while resolving each declaration locally.
	inv := &link.ImportInventory{Chunk: inventory.Chunk}
	for _, item := range inventory.Items {
		if item == nil {
			return nil, invalid
		}
		inv.Items = append(inv.Items, &link.ImportItem{Key: item.Key, Component: item.Component, Source: item.Source, Observations: item.Observations, Declaration: item.Declaration, Script: item.Script})
	}
	if err := resolveDeclarations(inv); err != nil {
		return nil, err
	}
	return plan(inv, false)
}

// A shape alone cannot establish identity. Unknown repeats also remain
// advisory until the complete inventory is available.
func advisoryQuestion(reason string, partial bool) bool {
	return reason == "unidentified" || partial && reason == "repeated"
}

func plan(inventory *link.ImportInventory, incremental bool) (*link.ImportPlan, error) {
	if len(inventory.GetItems()) == 0 || len(inventory.Items) > maxItems {
		return nil, invalid
	}
	p := planner{
		anchors: newAnchorIndex(), tasks: map[string]*link.ImportTask{}, questions: map[string]*link.ImportQuestion{},
		masters: map[string][]string{}, shapes: map[string]string{}, catalog: map[string]string{}, definitions: map[string]string{},
	}
	items := map[string]*link.ImportItem{}
	count := 0
	for _, item := range inventory.Items {
		count += len(item.GetObservations())
		if count > maxOccurrences || validate(item) != nil || items[item.Key] != nil {
			return nil, invalid
		}
		items[item.Key] = item
		p.tasks[item.Key] = &link.ImportTask{Key: item.Key}
		if item.Component {
			p.anchors.add(item)
			if item.Source != "" {
				p.masters[sourceKey(item.Source)] = append(p.masters[sourceKey(item.Source)], item.Key)
			}
			if root := rootOf(item); root != nil {
				p.shapes[shapeOf(root)] = ""
			}
		}
	}
	keys := slices.Sorted(maps.Keys(items))
	controls := map[string]map[string]string{}
	// Hash each group once, in key order. The screen can have thousands
	// of controls with the same shape.
	for _, key := range keys {
		if root := rootOf(items[key]); items[key].Component && root != nil && !root.Atomic {
			for _, child := range items[key].Observations {
				if plainControl(child) {
					if controls[key] == nil {
						controls[key] = map[string]string{}
					}
					controls[key][child.Path] = signature(child, sortedTokens(child))
				}
			}
			tokens := sortedTokens(root)
			descriptor := key + "\x00" + items[key].Source + "\x00" + signature(root, tokens)
			if definition := p.anchors.identity[key]; definition != "" {
				p.definitions[definition] = questionID(p.definitions[definition], descriptor)
			}
			tokens = append(tokens, declaredTokens(items[key].Source)...)
			slices.Sort(tokens)
			for _, token := range slices.Compact(tokens) {
				index := evidenceKey(root.Tag, token)
				p.catalog[index] = questionID(p.catalog[index], descriptor)
			}
			if variableControl(root.Tag) {
				p.shapes[root.Tag] = ""
			} else if len(root.Anchors) == 0 || componentEvidence(root) {
				group := shapeOf(root)
				p.shapes[group] = questionID(p.shapes[group], descriptor)
			}
		}
	}
	answers := map[string]scopedAnswers{}
	for _, key := range keys {
		item := items[key]
		obs := slices.Clone(item.Observations)
		slices.SortFunc(obs, func(a, b *link.ImportObservation) int { return strings.Compare(a.Path, b.Path) })
		// Suppress advisory repeats inside instances. An unverified control
		// still needs an answer when its enclosing container is mapped.
		var parents []instanceScope
		separate := map[string]bool{}
		for _, answer := range item.Script.GetNonComponents() {
			separate[answer.Path] = true
		}
		var groups answerGroups
		// A checked catalog has already answered for its own raw controls.
		if !incremental || item.Script != nil {
			groups = answerGroups{}
		}
		for _, o := range obs {
			// Paths sort descendants together. Skip similarly prefixed siblings
			// such as 0/10 when looking for children of 0/1.
			region := false
			if o.Tag == "div" || o.Tag == "span" || strings.Contains(o.Tag, "-") {
				prefix := o.Path + "/"
				first, _ := slices.BinarySearchFunc(obs, prefix, func(a *link.ImportObservation, b string) int { return strings.Compare(a.Path, b) })
				region = first+1 < len(obs) && strings.HasPrefix(obs[first+1].Path, prefix)
			}
			var parent *instanceScope
			for len(parents) > 0 {
				last := &parents[len(parents)-1]
				if strings.HasPrefix(o.Path, last.path+"/") {
					parent = last
					break
				}
				parents = parents[:len(parents)-1]
			}
			task := p.tasks[key]
			before := len(task.Bindings)
			p.observe(item, o, region, parent, groups)
			if len(task.Bindings) > before {
				b := task.Bindings[before]
				scope := instanceScope{path: o.Path}
				root := p.anchors.roots[b.Key]
				if root != nil && controls[b.Key] != nil && b.Anchor != "mapping" && !separate[o.Path] &&
					shapeOf(root) == shapeOf(o) && slices.Equal(sortedTokens(root), sortedTokens(o)) {
					scope.controls = controls[b.Key]
				}
				parents = append(parents, scope)
			}
		}
		answers[key] = p.resolveAnswers(item, groups)
		task := p.tasks[key]
		slices.Sort(task.Requires)
		task.Requires = slices.Compact(task.Requires)
	}
	if !incremental {
		p.captureScripts(keys, items)
	}
	ordered := p.order(keys)
	p.checkNested(ordered, items, answers)
	plan := &link.ImportPlan{Tasks: ordered}
	for _, id := range slices.Sorted(maps.Keys(p.questions)) {
		q := p.questions[id]
		if !inventory.Chunk && q.Reason == "repeated" && len(q.Occurrences) < 2 {
			continue
		}
		if !advisoryQuestion(q.Reason, incremental || inventory.Chunk) {
			for _, occ := range q.Occurrences {
				p.tasks[occ.Item].Blocked = true
			}
		}
		plan.Questions = append(plan.Questions, q)
	}
	for _, task := range ordered {
		for _, dep := range task.Requires {
			if p.tasks[dep].Blocked {
				task.Blocked = true
				break
			}
		}
	}
	return plan, nil
}

// A container with its own content can be kept separate by an explicit
// decision at this path. A source annotation or vector cannot be waived.
func (p *planner) separateContainer(a scopedAnswers, key string, b *link.UiInstance, o *link.ImportObservation, want, actual [sha256.Size]byte) bool {
	id := a.original[o.Path]
	if id == "" {
		id = questionID("nested-source", fmt.Sprintf("%s:%s:%q:%q:%x:%x", a.scope, o.Path, b.Key, signature(o, sortedTokens(o)), want, actual))
	}
	answer := [2]string{id, o.Path}
	if o.Source == "" && o.Tag != "svg" && a.remaining[answer] {
		delete(a.remaining, answer)
		return true
	}
	q := p.questions[id]
	if q == nil {
		q = &link.ImportQuestion{Id: id}
		p.questions[id] = q
	}
	q.Reason = "nested-source"
	q.Occurrences = append(q.Occurrences, &link.ImportOccurrence{Item: key, Path: o.Path})
	return false
}

// Compare immediate child bindings at relative paths. A nested state
// change needs a decision before a parent placement can hide it. A digest
// keeps comparison linear even for a widely reused, complex component.
func (p *planner) checkNested(ordered []*link.ImportTask, items map[string]*link.ImportItem, answers map[string]scopedAnswers) {
	signatures := map[string][sha256.Size]byte{}
	digest := func(parts []string) [sha256.Size]byte {
		return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	}
	for _, task := range ordered {
		key := task.Key
		a := answers[key]
		groups := map[string][]string{}
		links := map[string]*link.UiInstance{}
		for _, binding := range task.Bindings {
			links[binding.Path] = binding
		}
		// A raw vector has no component to swap. Require the same
		// observed geometry on both sides of its enclosing instance.
		rows := slices.Clone(items[key].Observations)
		slices.SortFunc(rows, func(a, b *link.ImportObservation) int { return strings.Compare(a.Path, b.Path) })
		// Children precede parents. An accepted exception removes only
		// the container, never the checked placements inside it.
		for _, o := range slices.Backward(rows) {
			b := links[o.Path]
			if b != nil && !p.tasks[b.Key].Blocked && len(items[b.Key].Observations) > 0 {
				actual, want := digest(groups[o.Path]), signatures[b.Key]
				if actual != want && p.separateContainer(a, key, b, o, want, actual) {
					delete(links, o.Path)
					b = nil
				}
			}
			if b == nil && len(groups[o.Path]) == 0 && (o.Path == "0" || o.Tag != "svg" || o.Atomic && !o.Clipped) {
				continue
			}
			parent := o.Path
			for {
				cut := strings.LastIndexByte(parent, '/')
				if cut < 0 {
					parent = ""
					break
				}
				parent = parent[:cut]
				if links[parent] != nil {
					break
				}
			}
			relative := strings.TrimPrefix(o.Path, parent)
			if parent == "" {
				relative = strings.TrimPrefix(relative, "0")
			}
			if b == nil && len(groups[o.Path]) > 0 {
				parts := groups[o.Path]
				for i := 0; i < len(parts); i += 2 {
					groups[parent] = append(groups[parent], relative+parts[i], parts[i+1])
				}
				continue
			}
			nested := "\x01raw:" + o.Shape
			if b != nil {
				nested = b.Key
				// The binding keeps the exact icon key for drawing and
				// verification. Only its slot is common to checked icons.
				if root := p.anchors.roots[b.Key]; o.Tag == "svg" && root != nil && root.Tag == "svg" && root.Shape == b.Shape {
					nested = "\x01svg"
				}
			}
			groups[parent] = append(groups[parent], relative, nested)
		}
		signatures[key] = digest(groups[""])
		if len(links) != len(task.Bindings) {
			task.Bindings = slices.DeleteFunc(task.Bindings, func(b *link.UiInstance) bool { return links[b.Path] == nil })
			task.Requires = task.Requires[:0]
			for _, b := range task.Bindings {
				task.Requires = append(task.Requires, b.Key)
			}
			slices.Sort(task.Requires)
			task.Requires = slices.Compact(task.Requires)
		}
		for _, answer := range items[key].Script.GetNonComponents() {
			if a.remaining[[2]string{answer.Question, answer.Path}] {
				p.question("stale-answer", answer.Question, key, answer.Path)
			}
		}
	}
}

// A strongly connected group is one question. Its callers wait on it,
// while the other branches can be drawn in dependency order.
func (p *planner) order(keys []string) []*link.ImportTask {
	var stack []string
	var ordered []*link.ImportTask
	index, low := map[string]int{}, map[string]int{}
	active := map[string]bool{}
	var visit func(string)
	visit = func(key string) {
		index[key] = len(index) + 1
		low[key] = index[key]
		stack = append(stack, key)
		active[key] = true
		task := p.tasks[key]
		for _, dep := range task.Requires {
			if index[dep] == 0 {
				visit(dep)
				low[key] = min(low[key], low[dep])
			} else if active[dep] {
				low[key] = min(low[key], index[dep])
			}
		}
		if low[key] != index[key] {
			return
		}
		start := len(stack) - 1
		for stack[start] != key {
			start--
		}
		group := stack[start:]
		slices.Sort(group)
		cycle := len(group) > 1 || slices.Contains(task.Requires, key)
		var evidence string
		if cycle {
			evidence = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(group, "\x00"))))
		}
		for _, name := range group {
			active[name] = false
			ordered = append(ordered, p.tasks[name])
			if cycle {
				p.tasks[name].Blocked = true
				p.question("cycle", evidence, name, "0")
			}
		}
		stack = stack[:start]
	}
	for _, key := range keys {
		if index[key] == 0 {
			visit(key)
		}
	}
	return ordered
}
