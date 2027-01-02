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
	sourcePattern = regexp.MustCompile("^(?:[a-zA-Z0-9_$@-][a-zA-Z0-9_.$@-]*/)*[a-zA-Z0-9_$-][a-zA-Z0-9_.$-]*#[a-zA-Z_$][a-zA-Z0-9_$]*(?:@[a-zA-Z0-9_-][a-zA-Z0-9_.-]*)?$")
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
			if !anchorPattern.MatchString(token) {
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
	anchors   anchorIndex
	tasks     map[string]*link.ImportTask
	questions map[string]*link.ImportQuestion
	masters   map[string][]string
	shapes    map[string]bool
}

func (p *planner) question(reason, evidence, key, path string) {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(reason+"\x00"+evidence)))
	q := p.questions[id]
	if q == nil {
		q = &link.ImportQuestion{Id: id, Reason: reason}
		p.questions[id] = q
	}
	q.Occurrences = append(q.Occurrences, &link.ImportOccurrence{Item: key, Path: path})
}

func shapeOf(o *link.ImportObservation) string { return o.Tag + "\x00" + o.Shape }

// A structure can nominate an investigation. Only a unique, exact source
// binding in the inventory can authorize a placement. A selector is a hint.
func (p *planner) observe(item *link.ImportItem, o *link.ImportObservation, region, inInstance bool) {
	if item.Component && o.Path == "0" {
		if o.Source != "" && sourceKey(item.Source) != sourceKey(o.Source) {
			p.question("conflicting-root", item.Source+"\x00"+o.Source, item.Key, o.Path)
		}
		return
	}
	hints := slices.Clone(o.Hints)
	slices.Sort(hints)
	hints = slices.Compact(hints)
	evidence := o.Source + "\x00" + strings.Join(hints, "\x00")
	source, anchor, problem := o.Source, "", ""
	if source == "" {
		source, anchor, problem = p.anchors.match(o, hints)
		if problem != "" {
			tokens := slices.Clone(o.Anchors)
			slices.Sort(tokens)
			p.question(problem, evidence+"\x00"+shapeOf(o)+"\x00"+strings.Join(tokens, "\x00"), item.Key, o.Path)
			return
		}
		evidence = source + "\x00" + strings.Join(hints, "\x00")
	}
	candidates := p.masters[sourceKey(source)]
	if len(candidates) > 1 && len(hints) == 1 {
		key := hints[0]
		if root := p.anchors.roots[key]; root != nil && sourceKey(p.anchors.sources[key]) == sourceKey(source) && shapeOf(root) == shapeOf(o) {
			candidates = hints
			anchor = "mapping"
		}
	}
	switch {
	case o.Atomic && (source != "" || len(hints) > 0):
		p.question("atomic", evidence, item.Key, o.Path)
	case source == "" && len(hints) == 0:
		tokens := slices.Clone(o.Anchors)
		slices.Sort(tokens)
		group := shapeOf(o) + "\x00" + strings.Join(tokens, "\x00")
		if p.shapes[shapeOf(o)] {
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
		task := p.tasks[item.Key]
		task.Bindings = append(task.Bindings, &link.UiInstance{Path: o.Path, Key: candidates[0], Source: source, Shape: o.Shape, Anchor: anchor})
		task.Requires = append(task.Requires, candidates[0])
	}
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
	p := planner{newAnchorIndex(), map[string]*link.ImportTask{}, map[string]*link.ImportQuestion{}, map[string][]string{}, map[string]bool{}}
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
			for _, o := range item.Observations {
				if o.Path == "0" {
					p.shapes[shapeOf(o)] = true
				}
			}
		}
	}
	keys := slices.Sorted(maps.Keys(items))
	for _, key := range keys {
		item := items[key]
		obs := slices.Clone(item.Observations)
		slices.SortFunc(obs, func(a, b *link.ImportObservation) int { return strings.Compare(a.Path, b.Path) })
		// An instance already accounts for its anonymous descendants. Ask
		// about these at their defining master, never again at every use.
		outer := ""
		for _, o := range obs {
			// Paths sort descendants together. Skip similarly prefixed siblings
			// such as 0/10 when looking for children of 0/1.
			region := false
			if o.Tag == "div" || o.Tag == "span" || strings.Contains(o.Tag, "-") {
				prefix := o.Path + "/"
				first, _ := slices.BinarySearchFunc(obs, prefix, func(a *link.ImportObservation, b string) int { return strings.Compare(a.Path, b) })
				region = first+1 < len(obs) && strings.HasPrefix(obs[first+1].Path, prefix)
			}
			if outer != "" && !strings.HasPrefix(o.Path, outer) {
				outer = ""
			}
			before := len(p.tasks[key].Bindings)
			p.observe(item, o, region, outer != "")
			if outer == "" && len(p.tasks[key].Bindings) > before {
				outer = o.Path + "/"
			}
		}
		task := p.tasks[key]
		slices.Sort(task.Requires)
		task.Requires = slices.Compact(task.Requires)
	}
	if !incremental {
		p.captureScripts(keys, items)
	}
	ordered := p.order(keys)
	p.checkNested(keys, items)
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

// Compare immediate child bindings at relative paths. A nested state
// change needs a decision before a parent placement can hide it. A digest
// keeps comparison linear even for a widely reused, complex component.
func (p *planner) checkNested(keys []string, items map[string]*link.ImportItem) {
	signatures := map[string]map[string][sha256.Size]byte{}
	for _, key := range keys {
		groups := map[string][]string{}
		bound := map[string]bool{}
		for _, b := range p.tasks[key].Bindings {
			parent := b.Path
			for {
				cut := strings.LastIndexByte(parent, '/')
				if cut < 0 {
					parent = ""
					break
				}
				parent = parent[:cut]
				if bound[parent] {
					break
				}
			}
			relative := strings.TrimPrefix(b.Path, parent)
			if parent == "" {
				relative = strings.TrimPrefix(relative, "0")
			}
			groups[parent] = append(groups[parent], relative, b.Key)
			bound[b.Path] = true
		}
		signatures[key] = map[string][sha256.Size]byte{}
		for path, parts := range groups {
			signatures[key][path] = sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		}
	}
	for _, key := range keys {
		for _, b := range p.tasks[key].Bindings {
			if p.tasks[b.Key].Blocked || len(items[b.Key].Observations) == 0 {
				continue
			}
			actual, want := signatures[key][b.Path], signatures[b.Key][""]
			if actual != want {
				p.question("nested-source", fmt.Sprintf("%s:%x:%x", b.Key, want, actual), key, b.Path)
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
