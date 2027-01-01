package repositoryimport

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func resolveDeclarations(inv *link.ImportInventory) error {
	for _, item := range inv.Items {
		if item == nil || item.Script != nil && !ValidScript(item.Component, item.Script) {
			return invalid
		}
		d := item.Declaration
		if d == nil {
			continue
		}
		if d.Key != "" && d.Key != item.Key || (d.Route == "") != item.Component {
			return invalid
		}
		if item.Component && item.Source == "" {
			item.Source = declarationSource(d, rootOf(item))
		}
	}
	return nil
}

// A new capture starts from the saved navigation. A prior placement plan is
// evidence, never an instruction to bypass a fresh observation of the page.
func navigation(item *link.ImportItem) *link.UiPageScript {
	if item.Script == nil {
		d := item.Declaration
		if item.Component || d == nil || d.State != "" && !strings.EqualFold(d.State, "default") {
			return nil
		}
		s := &link.UiPageScript{Route: d.Route}
		if ValidScript(false, s) {
			return s
		}
		return nil
	}
	s := proto.CloneOf(item.Script)
	s.Observe = false
	if len(s.Instances) == 0 || s.Instances[0].Path == "" {
		return s
	}
	s.Instances = nil
	// A selector that matched several occurrences cannot carry different
	// values to each of them. Preserve those local differences by path.
	groups := map[[2]string]*link.UiInstance{}
	scoped := map[[2]string]bool{}
	for _, ref := range item.Script.Instances {
		if ref.Selector == "" {
			continue
		}
		id := [2]string{ref.Key, ref.Selector}
		values := &link.UiInstance{Overrides: ref.Overrides}
		if old := groups[id]; old != nil && !proto.Equal(old, values) {
			scoped[id] = true
		}
		groups[id] = values
	}
	for _, ref := range item.Script.Instances {
		if ref.Anchor != "mapping" && len(ref.Overrides) == 0 {
			continue
		}
		selector := ref.Selector
		if selector == "" || scoped[[2]string{ref.Key, ref.Selector}] {
			selector = occurrenceSelector(s.Selector, ref.Path)
			if selector == "" {
				return nil
			}
		}
		hint := &link.UiInstance{Selector: selector, Key: ref.Key, Overrides: ref.Overrides}
		if !slices.ContainsFunc(s.Instances, func(old *link.UiInstance) bool { return proto.Equal(hint, old) }) {
			s.Instances = append(s.Instances, hint)
		}
		if len(s.Instances) > 512 {
			return nil
		}
	}
	return s
}

// Keep the zero-based DOM child indexes of the original observation. A
// compound component selector needs a scoped query rather than concatenation.
func occurrenceSelector(root, path string) string {
	if path == "0" || !pathPattern.MatchString(path) {
		return ""
	}
	var out strings.Builder
	if root == "" {
		out.WriteString("body")
	} else {
		out.WriteString(root + " >> css=:scope")
	}
	for _, idx := range strings.Split(path, "/")[1:] {
		n, err := strconv.ParseUint(idx, 10, 16)
		if err != nil || n >= 16384 {
			return ""
		}
		fmt.Fprintf(&out, " > :nth-child(%d)", n+1)
	}
	if out.Len() > 4096 {
		return ""
	}
	return out.String()
}

// Generate one reproducible capture per declared state. Pick the first
// complete source occurrence in stable item and path order. A screen may be
// blocked on this master without invalidating its saved navigation.
func (p *planner) captureScripts(keys []string, items map[string]*link.ImportItem) {
	for _, key := range keys {
		item := items[key]
		p.tasks[key].Script = navigation(item)
	}
	for _, key := range keys {
		item := items[key]
		script := p.tasks[key].Script
		if script == nil {
			continue
		}
		generated := map[string]*link.ImportTask{}
		rows := slices.Clone(item.Observations)
		slices.SortFunc(rows, func(a, b *link.ImportObservation) int { return strings.Compare(a.Path, b.Path) })
		for _, o := range rows {
			if o.Atomic || o.Clipped || o.Path == "0" {
				continue
			}
			source, anchor := o.Source, "source"
			if source == "" {
				var problem string
				source, anchor, problem = p.anchors.match(o, o.Hints)
				if problem != "" || source == "" || anchor == "mapping" {
					continue
				}
			}
			keys := p.masters[sourceKey(source)]
			if len(keys) != 1 || keys[0] == key {
				continue
			}
			target := p.tasks[keys[0]]
			if target.Script != nil || slices.ContainsFunc(o.Hints, func(h string) bool { return h != target.Key }) {
				continue
			}
			selector := occurrenceSelector(script.Selector, o.Path)
			if selector == "" {
				continue
			}
			// The repository source syntax excludes quote and backslash characters.
			if anchor == "source" {
				selector += "[data-lgtm-source=\"" + o.Source + "\"]"
			}
			if len(items[target.Key].Observations) == 0 {
				generated[o.Path] = target
			}
			target.Script = &link.UiPageScript{Route: script.Route, Selector: selector, Clicks: script.Clicks, Focus: script.Focus, Hover: script.Hover, RootShape: o.Shape, RootAnchor: anchor}
		}
		// Newly identified masters have no observations yet. Infer their
		// immediate dependencies from the same source occurrence used to capture
		// them. Recheck all of these on the actual component capture.
		if len(generated) == 0 {
			continue
		}
		parents := map[string]bool{}
		for _, binding := range p.tasks[key].Bindings {
			parents[binding.Path] = true
			path := binding.Path
			for {
				cut := strings.LastIndexByte(path, '/')
				if cut < 0 {
					break
				}
				path = path[:cut]
				if !parents[path] {
					continue
				}
				if parent := generated[path]; parent != nil {
					parent.Requires = append(parent.Requires, binding.Key)
				}
				break
			}
		}
		for _, task := range generated {
			slices.Sort(task.Requires)
			task.Requires = slices.Compact(task.Requires)
		}
	}
}
