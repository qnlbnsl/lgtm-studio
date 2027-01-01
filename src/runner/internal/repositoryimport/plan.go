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
		if o == nil || len(o.Path) > 512 || !pathPattern.MatchString(o.Path) || paths[o.Path] || len(o.Source) > 256 || o.Source != "" && !sourcePattern.MatchString(o.Source) || len(o.Hints) > 64 || !validKey(o.Tag) || !validKey(o.Shape) {
			return invalid
		}
		paths[o.Path] = true
		for _, hint := range o.Hints {
			if !validKey(hint) {
				return invalid
			}
		}
	}
	return nil
}

type planner struct {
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
func (p *planner) observe(item *link.ImportItem, o *link.ImportObservation) {
	if item.Component && o.Path == "0" {
		if o.Source != "" && item.Source != o.Source {
			p.question("conflicting-root", item.Source+"\x00"+o.Source, item.Key, o.Path)
		}
		return
	}
	hints := slices.Clone(o.Hints)
	slices.Sort(hints)
	hints = slices.Compact(hints)
	evidence := o.Source + "\x00" + strings.Join(hints, "\x00")
	candidates := p.masters[o.Source]
	switch {
	case o.Atomic && (o.Source != "" || len(hints) > 0):
		p.question("atomic", evidence, item.Key, o.Path)
	case o.Source == "" && len(hints) == 0:
		if p.shapes[shapeOf(o)] {
			p.question("unidentified", shapeOf(o), item.Key, o.Path)
		} else if !o.Atomic {
			switch o.Tag {
			case "button", "a", "svg", "input", "select", "textarea", "section", "nav", "aside", "header", "footer", "dialog", "form", "article":
				p.question("repeated", shapeOf(o), item.Key, o.Path)
			}
		}
	case len(candidates) != 1:
		p.question("unresolved-source", evidence, item.Key, o.Path)
	case len(hints) > 1 || len(hints) == 1 && hints[0] != candidates[0]:
		p.question("conflicting-hint", evidence, item.Key, o.Path)
	default:
		task := p.tasks[item.Key]
		task.Bindings = append(task.Bindings, &link.UiInstance{Path: o.Path, Key: candidates[0], Source: o.Source, Shape: o.Shape})
		task.Requires = append(task.Requires, candidates[0])
	}
}

// Plan has no drawing, file system or agent side effects. Sorting roots,
// occurrences and edges makes equivalent discoveries produce identical plans.
func Plan(inventory *link.ImportInventory) (*link.ImportPlan, error) {
	if len(inventory.GetItems()) == 0 || len(inventory.Items) > maxItems {
		return nil, invalid
	}
	p := planner{map[string]*link.ImportTask{}, map[string]*link.ImportQuestion{}, map[string][]string{}, map[string]bool{}}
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
			if item.Source != "" {
				p.masters[item.Source] = append(p.masters[item.Source], item.Key)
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
		for _, o := range obs {
			p.observe(item, o)
		}
		task := p.tasks[key]
		slices.Sort(task.Requires)
		task.Requires = slices.Compact(task.Requires)
	}
	ordered := p.order(keys)
	plan := &link.ImportPlan{Tasks: ordered}
	for _, id := range slices.Sorted(maps.Keys(p.questions)) {
		q := p.questions[id]
		if q.Reason == "repeated" && len(q.Occurrences) < 2 {
			continue
		}
		for _, occ := range q.Occurrences {
			p.tasks[occ.Item].Blocked = true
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
