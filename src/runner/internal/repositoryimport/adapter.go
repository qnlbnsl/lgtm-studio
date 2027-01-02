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
var ownerPattern = regexp.MustCompile("^owner:[a-f0-9]{64}$")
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
	exact       map[string]string
	identity    map[string]string
	variants    map[string]string
	glyphs      map[string]bool
	definitions map[string]string
}

func newAnchorIndex() anchorIndex {
	return anchorIndex{
		roots: map[string]*link.ImportObservation{}, sources: map[string]string{},
		owners: map[string]string{}, definitions: map[string]string{},
		identity: map[string]string{}, variants: map[string]string{},
		exact: map[string]string{}, glyphs: map[string]bool{},
	}
}

func definitionAnchor(family string) string {
	return fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:source:"+family)))
}

// React can name a wrapper without exposing its source. Such a name is
// evidence for a question only, even when just one master has that name.
func ownerToken(token string) bool { return strings.HasPrefix(token, "owner:") }

func declaredTokens(source string) []string {
	file, symbol, ok := strings.Cut(source, "#")
	if !ok {
		return nil
	}
	name, _, _ := strings.Cut(symbol, "@")
	return []string{definitionAnchor(file + "#" + name), fmt.Sprintf("owner:%x", sha256.Sum256([]byte("owner:name:"+name)))}
}

// CapturePriority identifies declared sources when a host has more
// owners than will fit in an observation. Only digests reach the browser.
// A saved interaction replays without an inventory, using its bound sources.
func CapturePriority(req *link.HttpExchange) []string {
	var tokens []string
	for _, item := range req.Inventory {
		if !item.GetComponent() {
			continue
		}
		source := item.Source
		if source == "" {
			source = declarationSource(item.Declaration, rootOf(item))
		}
		tokens = append(tokens, declaredTokens(source)...)
	}
	if len(req.Inventory) == 0 {
		for _, instance := range req.Capture.GetInstances() {
			tokens = append(tokens, declaredTokens(instance.GetSource())...)
		}
	}
	if root := req.Capture.GetRootAnchor(); anchorPattern.MatchString(root) {
		tokens = append(tokens, root)
	}
	return sortedCopy(tokens)
}

func componentEvidence(o *link.ImportObservation) bool {
	return slices.ContainsFunc(o.Anchors, func(token string) bool { return strings.HasPrefix(token, "component:") })
}

func sortedTokens(o *link.ImportObservation) []string {
	tokens := slices.Clone(o.Anchors)
	slices.Sort(tokens)
	return slices.Compact(tokens)
}

// Names may raise questions, but cannot break a tie between sources.
func placementTokens(o *link.ImportObservation) []string {
	return slices.DeleteFunc(sortedTokens(o), ownerToken)
}

func signature(o *link.ImportObservation, tokens []string) string {
	return shapeOf(o) + "\x00" + strings.Join(tokens, "\x00")
}

func registerOwner(index map[string]string, evidence, key string) {
	if previous, ok := index[evidence]; ok && previous != key {
		index[evidence] = ""
	} else {
		index[evidence] = key
	}
}

func (a anchorIndex) add(item *link.ImportItem) {
	// A symbol can nominate the initial capture of the default state only.
	// Multiple states must be distinguished by a checked root or a mapping.
	var declared string
	if item.Source != "" {
		file, sym, _ := strings.Cut(item.Source, "#")
		symbol, state, _ := strings.Cut(sym, "@")
		family := file + "#" + symbol
		token := definitionAnchor(family)
		declared = token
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
	// A wrapper can render a different component as its only child. Keep
	// the wrapper available for deliberate mappings, but never let it claim
	// the child's identity, even through a shared style or an exact match.
	if componentEvidence(root) && !slices.Contains(root.Anchors, declared) {
		custom := fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:custom:"+root.Tag)))
		if !strings.Contains(root.Tag, "-") || !slices.Contains(root.Anchors, custom) {
			return
		}
		declared = custom
	}
	if root.Tag == "svg" {
		a.glyphs[root.Shape] = true
	}
	tokens := placementTokens(root)
	if len(tokens) > 0 {
		registerOwner(a.exact, signature(root, tokens), item.Key)
	}
	if componentEvidence(root) {
		// Only the declared definition belongs to this component. Other
		// components on the same host can distinguish an exact composition,
		// but cannot nominate this component or become a required wrapper.
		a.identity[item.Key] = declared
		registerOwner(a.owners, root.Tag+"\x00"+declared, item.Key)
		registerOwner(a.variants, variantSignature(root, declared), item.Key)
		return
	}
	for _, token := range tokens {
		registerOwner(a.owners, root.Tag+"\x00"+token, item.Key)
	}
}

func styleToken(token string) bool { return strings.HasPrefix(token, "css:") }

func variantSignature(o *link.ImportObservation, definition string) string {
	tokens := slices.DeleteFunc(sortedTokens(o), func(t string) bool { return !styleToken(t) })
	return signature(o, append(tokens, definition))
}

// A single checked definition survives a restyle or an unchecked wrapper.
// For shared hosts, require an exact composition or an explicit selector.
// A selector can choose between present definitions, never invent one.
func (a anchorIndex) matchComponent(o *link.ImportObservation, hint string) (source, anchor, problem string) {
	tokens := placementTokens(o)
	var matches []string
	for _, token := range tokens {
		if !strings.HasPrefix(token, "component:") {
			continue
		}
		if _, ok := a.owners[o.Tag+"\x00"+token]; ok {
			matches = append(matches, token)
		}
	}
	if hint != "" {
		if a.roots[hint] == nil {
			return "", "", "unchecked-hint"
		}
		token := a.identity[hint]
		if !slices.Contains(matches, token) {
			return "", "", "conflicting-hint"
		}
		if variant := a.variants[variantSignature(o, token)]; variant != "" && variant != hint {
			return "", "", "conflicting-hint"
		}
		return a.sources[hint], "mapping", ""
	}
	switch len(matches) {
	case 0:
		// A declaration without a capture can nominate the initial master.
		for _, token := range tokens {
			if family, known := a.definitions[token]; known {
				if family == "" || source != "" && family != source {
					return "", "", "ambiguous-anchor"
				}
				source, anchor = family, token
			}
		}
		return source, anchor, ""
	case 1:
		token := matches[0]
		key := a.owners[o.Tag+"\x00"+token]
		if key == "" {
			key = a.variants[variantSignature(o, token)]
			if key == "" {
				return "", "", "ambiguous-anchor"
			}
		}
		root := a.roots[key]
		if shapeOf(root) != shapeOf(o) {
			return "", "", "incompatible-structure"
		}
		// Extra styles can be local overrides. When styles are observable,
		// a missing one can indicate a state that has not been checked yet.
		if slices.ContainsFunc(tokens, styleToken) {
			for _, style := range root.Anchors {
				if styleToken(style) && !slices.Contains(tokens, style) {
					return "", "", "ambiguous-anchor"
				}
			}
		}
		return a.sources[key], token, ""
	default:
		if exact := a.exact[signature(o, tokens)]; exact != "" {
			// The composition can distinguish a wrapper from its child,
			// but cannot be the only difference between two states.
			token := a.identity[exact]
			if a.variants[variantSignature(o, token)] == exact {
				return a.sources[exact], token, ""
			}
		}
		return "", "", "ambiguous-anchor"
	}
}

// A DOM shape alone never selects a source. Resolve component definitions
// before considering the weaker stylesheet evidence.
func (a anchorIndex) match(o *link.ImportObservation, hints []string) (source, anchor, problem string) {
	if len(hints) > 1 {
		return "", "", "conflicting-hint"
	}
	key := ""
	if len(hints) == 1 {
		key = hints[0]
	}
	if componentEvidence(o) {
		return a.matchComponent(o, key)
	}
	// A shared icon class is not evidence for a different glyph.
	if o.Tag == "svg" && key == "" && !a.glyphs[o.Shape] {
		return "", "", ""
	}
	if len(o.Anchors) != 0 {
		tokens := placementTokens(o)
		if exact := a.exact[signature(o, tokens)]; exact != "" {
			if key != "" && key != exact {
				return "", "", "conflicting-hint"
			}
			// The full set identified this variant. The first token is
			// provenance for planning. Save the complete set for replay.
			return a.sources[exact], tokens[0], ""
		}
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
		return source, anchor, ""
	}
	root := a.roots[key]
	if root == nil {
		return "", "", "unchecked-hint"
	}
	if shapeOf(root) != shapeOf(o) {
		// A changed container needs both an explicit mapping and
		// independent matching source evidence. The editor verifies the
		// actual child layers and paints before accepting the placement.
		if root.Tag != o.Tag || len(hints) == 0 || !slices.ContainsFunc(root.Anchors, func(token string) bool {
			return !ownerToken(token) && slices.Contains(o.Anchors, token)
		}) {
			return "", "", "incompatible-structure"
		}
		anchor = "mapping"
	}
	// A base class alone cannot identify even the only variant checked so
	// far. A supplied selector can explain the missing token on replay.
	for _, token := range root.Anchors {
		if !ownerToken(token) && !slices.Contains(o.Anchors, token) {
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
			if _, known := a.owners[o.Tag+"\x00"+token]; !known && (ownerToken(token) || strings.HasPrefix(token, "css:")) {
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
