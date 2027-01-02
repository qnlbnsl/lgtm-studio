package repositoryimport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// CapturePlan goes back to the same browser session. Only the observations
// and decisions for this root can cross that boundary.
type CapturePlan struct {
	Catalog      []*link.ImportObservation `json:"catalog,omitempty"`
	Defines      []string                  `json:"defines,omitempty"`
	Watches      []string                  `json:"watches,omitempty"`
	Script       *link.UiPageScript        `json:"script"`
	Observations []*link.ImportObservation `json:"observations"`
	Questions    []*link.ImportQuestion    `json:"questions,omitempty"`
	Blocked      bool                      `json:"blocked"`
	Explanation  string                    `json:"explanation,omitempty"`
}

func (r *CapturePlan) issue(reason, key, path string) {
	r.Blocked = true
	r.Questions = append(r.Questions, &link.ImportQuestion{Id: fmt.Sprintf("%x", sha256.Sum256([]byte(reason+"\x00"+key+"\x00"+path))), Reason: reason, Occurrences: []*link.ImportOccurrence{{Item: key, Path: path}}})
}

var guidance = map[string]string{
	"ambiguous-anchor":       "Map the selector to the intended component state or use non_components for an unrelated control.",
	"conflicting-hint":       "The selector conflicts with other component evidence. Check the selector and state.",
	"unchecked-hint":         "Capture and check the selected component before placing it.",
	"stale-answer":           "Remove outdated non_components entries. The current evidence has changed.",
	"unanchored":             "Check the source. Use instances for a component or non_components with path, question and reason for an unrelated control.",
	"unidentified":           "A known component has the same structure. Map it only if the source confirms the match.",
	"incompatible-structure": "The structure changed. Map a verified component, capture its variant or use non_components for an unrelated control.",
	"repeated":               "A repeated structure has no checked master. Review it for a reusable component.",
	"atomic":                 "The component has no individual editable layer. Capture its enclosing component.",
	"unresolved-source":      "Check the declared source and capture the matching component state.",
	"nested-source":          "Nested components differ. Capture a matching variant or both icons for a swap. For a container with its own content and no explicit source, remove its selector and use non_components with this path, question and reason. Its children stay linked.",
	"cycle":                  "Resolve the circular component references before drawing.",
	"missing-root":           "The selected component has no editable root. Check the capture selector.",
	"missing-hint":           "A declared selector has no visible placement inside the capture. Check the selector.",
	"conflicting-root":       "The selected component conflicts with its declared source. Check the component name and state.",
}

// The caller receives at most 1024 bytes. Always give at least one
// actionable question before filling the rest of the message.
func (r *CapturePlan) explain() {
	seen := map[string]bool{}
	var text strings.Builder
	add := func(part string) {
		if text.Len()+1+len(part) <= 1024 {
			if text.Len() > 0 {
				text.WriteByte(' ')
			}
			text.WriteString(part)
		}
	}
	for _, q := range r.Questions {
		if advisoryQuestion(q.Reason, true) || len(q.Occurrences) == 0 {
			continue
		}
		if !seen[q.Reason] {
			add(guidance[q.Reason])
			seen[q.Reason] = true
		}
		next := fmt.Sprintf("Path %s, question %s.", q.Occurrences[0].Path, q.Id)
		if len(q.Occurrences) > 1 && (q.Reason == "unanchored" || q.Reason == "ambiguous-anchor" || q.Reason == "incompatible-structure") {
			next += fmt.Sprintf(" The group has %d unresolved controls. Use path * only if all are unrelated.", len(q.Occurrences))
		}
		add(next)
	}
	for _, q := range r.Questions {
		if !seen[q.Reason] {
			message := guidance[q.Reason]
			if message == "" {
				message = "Review the component binding before drawing."
			}
			add(message)
			seen[q.Reason] = true
		}
	}
	r.Explanation = text.String()
}

// ResolveCapture keeps source selection on the runner. The browser supplies
// occurrence evidence and selector indices, never the checked inventory.
func ResolveCapture(req *link.HttpExchange, raw []byte) (*CapturePlan, error) {
	obs, err := Observations(raw)
	if err != nil || !validKey(req.ItemKey) || len(req.Inventory) > maxItems || !ValidScript(req.ComponentCapture, req.Capture) {
		return nil, invalid
	}
	var seen struct{ Matches map[string][]int }
	if json.Unmarshal(raw, &seen) != nil {
		return nil, invalid
	}
	result := &CapturePlan{Script: proto.Clone(req.Capture).(*link.UiPageScript), Observations: obs}
	result.Script.Instances = nil
	result.Script.Observe = false
	items := &link.ImportInventory{Chunk: true}
	var current *link.ImportItem
	roots := map[string]*link.ImportObservation{}
	for _, in := range req.Inventory {
		if in == nil || in.Declaration != nil && in.Declaration.Key != "" && in.Declaration.Key != in.Key {
			return nil, invalid
		}
		item := &link.ImportItem{Key: in.Key, Component: in.Component, Source: in.Source, Observations: in.Observations, Declaration: in.Declaration}
		if item.Key == req.ItemKey {
			if item.Component != req.ComponentCapture {
				return nil, invalid
			}
			current = item
			item.Script = req.Capture
			item.Observations = obs
		}
		if item.Component {
			root := rootOf(item)
			if item.Source == "" {
				item.Source = declarationSource(in.Declaration, root)
			}
			if item == current {
				if root != nil && req.Capture.RootAnchor != "" && (root.Shape != req.Capture.RootShape || root.Clipped || req.Capture.RootAnchor == "source" && root.Source == "" || req.Capture.RootAnchor != "source" && !slices.Contains(root.Anchors, req.Capture.RootAnchor)) {
					result.issue("conflicting-root", item.Key, "0")
				}
				if root == nil || root.Atomic {
					result.issue("missing-root", item.Key, "0")
				} else if root.Source == "" {
					root.Source = item.Source
				}
			}
			if root != nil && !root.Atomic {
				roots[item.Key] = root
			}
		}
		items.Items = append(items.Items, item)
	}
	if current == nil {
		return nil, invalid
	}
	planned, err := plan(items, true)
	if err != nil {
		return nil, err
	}
	tasks := map[string]*link.ImportTask{}
	for _, task := range planned.Tasks {
		tasks[task.Key] = task
	}
	target := tasks[current.Key]
	result.Blocked = result.Blocked || target.Blocked
	// Only include questions on the target's dependency chain.
	needed := map[string]bool{}
	var require func(string)
	require = func(key string) {
		if needed[key] {
			return
		}
		needed[key] = true
		for _, k := range tasks[key].Requires {
			require(k)
		}
	}
	require(current.Key)
	for _, q := range planned.Questions {
		scoped := &link.ImportQuestion{Id: q.Id, Reason: q.Reason}
		for _, place := range q.Occurrences {
			if needed[place.Item] && (place.Item == current.Key || !advisoryQuestion(q.Reason, true)) {
				scoped.Occurrences = append(scoped.Occurrences, place)
			}
		}
		if len(scoped.Occurrences) > 0 {
			result.Questions = append(result.Questions, scoped)
		}
	}
	hints := req.Capture.Instances
	found := make([]bool, len(hints))
	for _, o := range obs {
		for _, index := range seen.Matches[o.Path] {
			if index < 0 || index >= len(hints) || !slices.Contains(o.Hints, hints[index].Key) {
				return nil, invalid
			}
			if o.Path != "0" {
				found[index] = true
			}
		}
	}
	for _, ok := range found {
		if !ok {
			result.issue("missing-hint", current.Key, "0")
			break
		}
	}
	for _, binding := range target.Bindings {
		if roots[binding.Key] == nil {
			result.issue("unchecked-hint", current.Key, binding.Path)
			continue
		}
		var selected *link.UiInstance
		for _, i := range seen.Matches[binding.Path] {
			hint := hints[i]
			if hint.Key != binding.Key {
				return nil, invalid
			}
			if selected != nil && !proto.Equal(&link.UiInstance{Overrides: selected.Overrides}, &link.UiInstance{Overrides: hint.Overrides}) {
				result.issue("conflicting-hint", current.Key, binding.Path)
				break
			}
			if selected == nil || hint.Selector < selected.Selector {
				selected = hint
			}
		}
		if selected != nil {
			binding.Overrides = selected.Overrides
			if binding.Anchor == "mapping" {
				binding.Selector = selected.Selector
			}
		}
		result.Script.Instances = append(result.Script.Instances, binding)
	}
	if !ValidScript(req.ComponentCapture, result.Script) {
		return nil, invalid
	}
	result.indexOccurrences(current.Component)
	result.explain()
	return result, nil
}

// ReplayHints keeps only the agent's selector choices when rechecking a
// saved placement plan. Repeated selectors are collapsed to the original hint.
func ReplayHints(saved *link.UiPageScript) *link.UiPageScript {
	in := proto.CloneOf(saved)
	in.Instances = nil
	seen := map[[2]string]bool{}
	for _, i := range saved.Instances {
		key := [2]string{i.Key, i.Selector}
		if i.Anchor == "mapping" && !seen[key] {
			in.Instances = append(in.Instances, &link.UiInstance{Selector: i.Selector, Key: i.Key})
			seen[key] = true
		}
	}
	return in
}

// A local override belongs only to the same occurrence of the same definition.
func RestoreOverrides(saved, current *link.UiPageScript) {
	old := map[string]*link.UiInstance{}
	for _, i := range saved.Instances {
		old[i.Path] = i
	}
	for _, i := range current.GetInstances() {
		if prior := old[i.Path]; prior != nil && prior.Key == i.Key && prior.Source == i.Source && prior.Anchor == i.Anchor && prior.Shape == i.Shape && prior.Selector == i.Selector {
			i.Overrides = prior.Overrides
		}
	}
}

// Keep the signature of plain controls in a checked component. A later
// screen can reuse that review at the same path inside an exact instance.
func plainControl(o *link.ImportObservation) bool {
	return o.Path != "0" && !o.Atomic && o.Source == "" && len(o.Hints) == 0 && variableControl(o.Tag)
}

// A team may define a component after another team has already captured a
// plain layer. Only the runner interprets these keys. A hit asks for a fresh
// placement check and never authorizes an instance by structural similarity.
func (r *CapturePlan) indexOccurrences(component bool) {
	linked := map[string]bool{}
	for _, i := range r.Script.GetInstances() {
		linked[i.Path] = true
	}
	watches := map[string]bool{}
	for _, o := range r.Observations {
		// The editor can swap checked nested icons. Inline vector paths
		// must match exactly because a paint override cannot change them.
		if component && (o.Path == "0" || linked[o.Path] || plainControl(o) || o.Tag == "svg" && (!o.Atomic || o.Clipped)) {
			r.Catalog = append(r.Catalog, o)
		}
		if o.Atomic {
			continue
		}
		definition := component && o.Path == "0"
		add := func(key string) {
			token := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
			if definition {
				r.Defines = append(r.Defines, token)
			} else {
				watches[token] = true
			}
		}
		if definition && (variableControl(o.Tag) || len(o.Anchors) == 0 || componentEvidence(o)) || !definition && o.Source == "" {
			if variableControl(o.Tag) {
				add("control:" + o.Tag)
			} else {
				add("shape:" + shapeOf(o))
			}
		}
		if o.Source != "" {
			add("source:" + sourceKey(o.Source))
		}
		if definition {
			for _, a := range declaredTokens(o.Source) {
				add("anchor:" + a)
			}
		}
		for _, a := range o.Anchors {
			add("anchor:" + evidenceKey(o.Tag, a))
		}
	}
	slices.Sort(r.Defines)
	r.Defines = slices.Compact(r.Defines)
	r.Watches = slices.Sorted(maps.Keys(watches))
}
