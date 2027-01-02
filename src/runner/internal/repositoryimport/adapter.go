package repositoryimport

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var anchorPattern = regexp.MustCompile("^(css|component):[a-f0-9]{64}$")
var statePattern = regexp.MustCompile("^[a-z0-9_-][a-z0-9_.-]{0,63}$")

// Only a checked declaration can name an unannotated root. Preserve an exact
// annotation of that declaration, including an explicit variant, when present.
// Never guess an exported symbol by stripping punctuation from a display name.
func declarationSource(d *link.UiItem, root *link.ImportObservation) string {
	if d == nil {
		return ""
	}
	family := d.SourcePath + "#" + d.Name
	if !sourcePattern.MatchString(family) || strings.Contains(d.Name, "@") {
		return ""
	}
	if s := root.GetSource(); s == family || strings.HasPrefix(s, family+"@") {
		return s
	}
	if d.State != "" {
		state := strings.ToLower(d.State)
		if !statePattern.MatchString(state) {
			state = fmt.Sprintf("state-%x", sha256.Sum256([]byte(d.State)))
		}
		family += "@" + state
	}
	if len(family) > 256 {
		return ""
	}
	return family
}

// A bare source and its default variant describe the same definition.
// Keep the observed spelling on selectors so they still match the DOM.
func sourceKey(source string) string {
	return strings.TrimSuffix(source, "@default")
}

func rootOf(item *link.ImportItem) *link.ImportObservation {
	for _, o := range item.GetObservations() {
		if o.GetPath() == "0" {
			return o
		}
	}
	return nil
}

// The index retains a conflict sentinel instead of a list of candidate keys.
// Thousands of users of an ambiguous rule must not produce a quadratic join.
type anchorIndex struct {
	roots       map[string]*link.ImportObservation
	sources     map[string]string
	owners      map[string]string
	definitions map[string]string
}

func newAnchorIndex() anchorIndex {
	return anchorIndex{roots: map[string]*link.ImportObservation{}, sources: map[string]string{}, owners: map[string]string{}, definitions: map[string]string{}}
}

func definitionAnchor(family string) string {
	return fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:source:"+family)))
}

func (a anchorIndex) add(item *link.ImportItem) {
	// A symbol can nominate the initial capture of the default state only.
	// Multiple states must be distinguished by a checked root or a mapping.
	if item.Source != "" {
		file, sym, _ := strings.Cut(item.Source, "#")
		symbol, state, _ := strings.Cut(sym, "@")
		family := file + "#" + symbol
		token := definitionAnchor(family)
		if _, dup := a.definitions[token]; dup || rootOf(item) != nil || state != "" && !strings.EqualFold(state, "default") {
			a.definitions[token] = ""
		} else {
			a.definitions[token] = item.Source
		}
	}
	root := rootOf(item)
	if root == nil || root.Atomic || item.Source == "" || root.Source != "" && sourceKey(root.Source) != sourceKey(item.Source) {
		return
	}
	a.roots[item.Key] = root
	a.sources[item.Key] = item.Source
	for _, token := range root.Anchors {
		k := root.Tag + "\x00" + token
		if prev, ok := a.owners[k]; ok && prev != item.Key {
			a.owners[k] = ""
		} else {
			a.owners[k] = item.Key
		}
	}
}

// A DOM shape alone never selects a source. A selector can resolve a tie only
// if its exact checked root agrees with all the available evidence.
func (a anchorIndex) match(o *link.ImportObservation, hints []string) (source, anchor, problem string) {
	if len(hints) > 1 {
		return "", "", "conflicting-hint"
	}
	key := ""
	if len(hints) == 1 {
		key = hints[0]
	}
	ambiguous := false
	for _, token := range o.Anchors {
		owner, exists := a.owners[o.Tag+"\x00"+token]
		if !exists {
			continue
		}
		if owner == "" {
			ambiguous = true
			continue
		}
		if key != "" && owner != key {
			if len(hints) > 0 {
				return "", "", "conflicting-hint"
			}
			return "", "", "ambiguous-anchor"
		}
		key = owner
		if anchor == "" || token < anchor {
			anchor = token
		}
	}
	if key == "" {
		if ambiguous {
			return "", "", "ambiguous-anchor"
		}
		for _, token := range o.Anchors {
			if family, found := a.definitions[token]; found {
				if family == "" || source != "" && family != source {
					return "", "", "ambiguous-anchor"
				}
				source, anchor = family, token
			}
		}
		return source, anchor, ""
	}
	root := a.roots[key]
	if root == nil {
		return "", "", "unchecked-hint"
	}
	if shapeOf(root) != shapeOf(o) {
		// A changed button still needs both an explicit mapping and
		// independent matching source evidence. The editor verifies the
		// actual child layers and paints before accepting the placement.
		if root.Tag != "button" || o.Tag != "button" || len(hints) == 0 || anchor == "" {
			return "", "", "incompatible-structure"
		}
		anchor = "mapping"
	}
	// A base class alone cannot identify even the only variant checked so
	// far. A supplied selector can explain the missing token on replay.
	for _, token := range root.Anchors {
		if !slices.Contains(o.Anchors, token) {
			if len(hints) == 0 {
				return "", "", "ambiguous-anchor"
			}
			anchor = "mapping"
			break
		}
	}
	// Extra local styles are valid overrides. Shared definitions and other
	// source evidence must still agree with the selected variant.
	if ambiguous {
		for _, token := range o.Anchors {
			if _, known := a.owners[o.Tag+"\x00"+token]; !known && strings.HasPrefix(token, "css:") {
				continue
			}
			if !slices.Contains(root.Anchors, token) {
				if len(hints) > 0 {
					return "", "", "conflicting-hint"
				}
				return "", "", "ambiguous-anchor"
			}
		}
	}
	if anchor == "" || ambiguous && len(hints) == 1 {
		anchor = "mapping"
	}
	return a.sources[key], anchor, ""
}
