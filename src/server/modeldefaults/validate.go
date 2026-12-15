package modeldefaults

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Load rejects ambiguous documents, unknown fields, and unsupported schemas before use.
func Load(data []byte) (*List, error) {
	if len(data) > 4<<20 {
		return nil, errors.New("model list exceeds 4 MiB")
	}
	if err := uniqueJSON(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var l List
	if err := d.Decode(&l); err != nil {
		return nil, err
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &l, nil
}

func uniqueJSON(d *json.Decoder) error {
	var walk func() error
	walk = func() error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				token, err := d.Token()
				if err != nil {
					return err
				}
				k, ok := token.(string)
				if !ok || seen[k] {
					return errors.New("duplicate JSON property")
				}
				seen[k] = true
				if err := walk(); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := walk(); err != nil {
					return err
				}
			}
		default:
			return errors.New("invalid JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := walk(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("model list has trailing data")
	}
	return nil
}

func identifier(s string) bool {
	return s != "" && len(s) <= 128 && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) == s
}
func validDate(s string) bool   { _, err := time.Parse("2006-01-02", s); return err == nil }
func validEffort(s string) bool { return s == "low" || s == "medium" || s == "high" }
func validArea(a Area) bool     { return slices.Contains(areas, a) }

func ValidateKey(k Key) error {
	valid := false
	switch k.Kind {
	case RepositoryAgent, ProjectLead, TeamLead:
		valid = (k.Area == None || validArea(k.Area)) && k.Complexity == ComplexityNone
	case Builder:
		valid = validArea(k.Area) && hasComplexity(k.Complexity)
	case TestWriter, Reviewer:
		valid = (k.Area == Any || validArea(k.Area)) && hasComplexity(k.Complexity)
	case GitMessages:
		valid = k.Area == None && k.Complexity == ComplexityNone
	}
	if !valid {
		return fmt.Errorf("invalid work classification: %+v", k)
	}
	return nil
}
func hasComplexity(c Complexity) bool { return c == Low || c == Medium || c == High }
func validateSlot(s Slot) error {
	switch s.Group {
	case Leads:
		if s.Area == Any && s.Complexity == ComplexityNone {
			return nil
		}
	case Builders:
		if validArea(s.Area) && hasComplexity(s.Complexity) {
			return nil
		}
	case TestWriters, Reviewers:
		if s.Area == Any && hasComplexity(s.Complexity) {
			return nil
		}
	case SmallJobs:
		if s.Area == None && s.Complexity == ComplexityNone {
			return nil
		}
	}
	return errors.New("invalid group classification slot")
}
func slotWork(s Slot) Key {
	kind := map[Group]Kind{Leads: ProjectLead, Builders: Builder, TestWriters: TestWriter, Reviewers: Reviewer, SmallJobs: GitMessages}[s.Group]
	area := s.Area
	if s.Group == Leads {
		area = None
	}
	return Key{kind, area, s.Complexity}
}

func rungShape(l Ladder) error {
	if len(l.Rungs) > MaxRungs {
		return errors.New("too many rungs")
	}
	ids := map[string]bool{}
	choices := map[string]bool{}
	for _, r := range l.Rungs {
		choice := r.Harness + "\x00" + r.ModelID + "\x00" + r.Effort
		if !identifier(r.ID) || len(r.Harness) > 32 || !identifier(r.Harness) || !identifier(r.ModelID) || !identifier(r.Canonical) || ids[r.ID] || choices[choice] {
			return errors.New("invalid or duplicate rung")
		}
		if len(r.Evidence) > 16 {
			return errors.New("too many evidence references")
		}
		ids[r.ID] = true
		choices[choice] = true
	}
	if len(l.TestCounterparts) > MaxRungs {
		return errors.New("too many test counterparts")
	}
	seen := map[[2]string]bool{}
	for _, rule := range l.TestCounterparts {
		key := [2]string{rule.Builder, rule.Effort}
		if seen[key] || !identifier(rule.Builder) || (!validEffort(rule.Effort) && rule.Effort != "fixed") || !ids[rule.TestRungID] {
			return errors.New("invalid test counterpart")
		}
		seen[key] = true
		for _, r := range l.Rungs {
			if r.ID == rule.TestRungID && r.Canonical == rule.Builder {
				return errors.New("a test writer must differ from the builder")
			}
		}
	}
	return nil
}

func ValidateScope(s Scope) error { return validateScope(s, true) }

// Stored ladder shapes may be invalid after an import. Keep validating their scope
// boundaries, and let resolution reject the entire ladder as a visible fallback.
func validateScope(s Scope, strictLadders bool) error {
	if (s.Kind != "service" && s.Kind != "project" && s.Kind != "repository") || !identifier(s.ID) {
		return errors.New("invalid model scope")
	}
	if len(s.Groups) > 35 || len(s.Work) > 64 {
		return errors.New("too many scope entries")
	}
	slots := map[string]bool{}
	keys := map[Key]bool{}
	for _, slot := range s.Groups {
		if err := validateSlot(slot); err != nil {
			return err
		}
		id := fmt.Sprint(slot.Group, "/", slot.Area, "/", slot.Complexity)
		if slots[id] {
			return errors.New("duplicate group slot")
		}
		slots[id] = true
		if strictLadders {
			if slot.Group != TestWriters && len(slot.TestCounterparts) != 0 {
				return errors.New("counterparts require test writers")
			}
			if err := rungShape(slot.Ladder); err != nil {
				return err
			}
		}
	}
	for _, work := range s.Work {
		if work.Key != defaultKey(work.Key) {
			return errors.New("test and review defaults require the shared area key")
		}
		if err := ValidateKey(work.Key); err != nil {
			return err
		}
		if keys[work.Key] {
			return errors.New("duplicate work override")
		}
		keys[work.Key] = true
		if strictLadders {
			if work.Key.Kind != TestWriter && len(work.Ladder.TestCounterparts) != 0 {
				return errors.New("counterparts require test writers")
			}
			if err := rungShape(work.Ladder); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *List) metadata(r Rung) (*HarnessModel, *Model) {
	for _, h := range l.HarnessModels {
		if h.Harness == r.Harness && h.ModelID == r.ModelID {
			for _, m := range l.Models {
				if m.Canonical == h.Canonical {
					return &h, &m
				}
			}
		}
	}
	return nil, nil
}

func fastIdentifier(s string) bool {
	s = strings.ToLower(s)
	// Adapter metadata remains authoritative as well. The identifier check catches disguised slugs.
	return strings.Contains(s, "fast") || strings.Contains(s, "ultrafast") || strings.Contains(s, "turbo")
}

func (l *List) candidate(r Rung, required []Capability) string {
	h, m := l.metadata(r)
	if h == nil || m == nil || h.TagSource != "shipped" && h.TagSource != "profile" || h.PolicyRevision == "" {
		return "unapproved_policy"
	}
	if m.Canonical == "" || m.Vendor == "" || r.Canonical != m.Canonical {
		return "unknown_identity"
	}
	if r.Tier != "standard" || !slices.Contains(h.Tiers, "standard") || fastIdentifier(r.ModelID) || fastIdentifier(r.Harness) {
		return "nonstandard_tier"
	}
	if !slices.Contains(h.Efforts, r.Effort) || (!validEffort(r.Effort) && r.Effort != "fixed") || r.Effort == "fixed" && !validEffort(h.FixedSemantics) || h.EncodedEffort != "" && h.EncodedEffort != r.Effort {
		return "invalid_effort"
	}
	for _, tag := range required {
		if !slices.Contains(capabilities, tag) || !slices.Contains(h.Tags, tag) {
			return "missing_capability"
		}
	}
	return ""
}

// validateLadder is used for new choices, with requirements derived from the assignment boundaries.
// Saved ladders use shape validation so a later permission withdrawal remains visible as ineligible.
func (l *List) validateLadder(key Key, ladder Ladder, required []Capability) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	if err := rungShape(ladder); err != nil {
		return err
	}
	for _, r := range ladder.Rungs {
		if reason := l.candidate(r, required); reason != "" {
			return fmt.Errorf("rung %s: %s", r.ID, reason)
		}
	}
	return nil
}

func (l *List) Validate() error { return l.validate(true) }

func (l *List) validate(complete bool) error {
	if l.SchemaVersion != 2 || !identifier(l.ListVersion) || !validDate(l.EvaluatedThrough) {
		return errors.New("unsupported or invalid model list version")
	}
	evidence := map[string]bool{}
	reviewed := map[string]bool{}
	for _, e := range l.Evidence {
		if !identifier(e.ID) || evidence[e.ID] || !validDate(e.Date) || e.Date > l.EvaluatedThrough || e.Conclusion == "" || e.Limitations == "" {
			return errors.New("invalid evidence")
		}
		if e.Status != "reviewed" && e.Status != "ungraded" {
			return errors.New("unknown evidence status")
		}
		if e.Grade != nil && (e.Status != "reviewed" || *e.Grade < 0 || *e.Grade > 10) {
			return errors.New("ungraded or invalid numeric grade")
		}
		evidence[e.ID] = true
		reviewed[e.ID] = e.Status == "reviewed"
	}
	models := map[string]bool{}
	aliases := map[string]string{}
	for _, m := range l.Models {
		if !identifier(m.Canonical) || !identifier(m.Vendor) || models[m.Canonical] {
			return errors.New("invalid or duplicate canonical model")
		}
		models[m.Canonical] = true
		for _, alias := range append([]string{m.Canonical}, m.Aliases...) {
			if !identifier(alias) || aliases[alias] != "" {
				return errors.New("duplicate or ambiguous verified alias")
			}
			aliases[alias] = m.Canonical
		}
	}
	pairs := map[string]bool{}
	adapterAliases := map[string]bool{}
	for _, h := range l.HarnessModels {
		pair := h.Harness + "/" + h.ModelID
		if !identifier(h.Harness) || len(h.Harness) > 32 || !identifier(h.ModelID) || !models[h.Canonical] || pairs[pair] || !identifier(h.PolicyRevision) || len(h.Tags) == 0 || len(h.Efforts) == 0 || len(h.Tiers) == 0 {
			return errors.New("incomplete or duplicate harness-model metadata")
		}
		if len(h.AdapterAliases) > 16 {
			return errors.New("too many adapter aliases")
		}
		for _, alias := range h.AdapterAliases {
			key := h.Harness + "/" + alias.AdapterVersion + "/" + alias.ModelID
			if !identifier(alias.AdapterVersion) || !identifier(alias.ModelID) || adapterAliases[key] {
				return errors.New("invalid or ambiguous adapter alias")
			}
			adapterAliases[key] = true
		}
		pairs[pair] = true
		if h.TagSource != "shipped" && h.TagSource != "profile" {
			return errors.New("unapproved capability provenance")
		}
		if h.TagSource == "profile" && (h.ProfileID == "" || h.ProfileRevision == 0) {
			return errors.New("missing approved profile revision")
		}
		if !unique(h.Tags) || !unique(h.Efforts) || !unique(h.Tiers) {
			return errors.New("duplicate policy metadata")
		}
		for _, tag := range h.Tags {
			if !slices.Contains(capabilities, tag) {
				return errors.New("unknown capability tag")
			}
		}
		for _, effort := range h.Efforts {
			if !validEffort(effort) && (effort != "fixed" || !validEffort(h.FixedSemantics)) {
				return errors.New("unsupported effort semantics")
			}
		}
		if h.EncodedEffort != "" && (!validEffort(h.EncodedEffort) || len(h.Efforts) != 1 || h.Efforts[0] != h.EncodedEffort) {
			return errors.New("invalid encoded effort")
		}
		for _, tier := range h.Tiers {
			if tier != "standard" && tier != "fast" && tier != "ultrafast" {
				return errors.New("unknown launch tier")
			}
		}
	}
	// A versioned alias cannot shadow another approved exact launch identifier.
	for _, h := range l.HarnessModels {
		for _, alias := range h.AdapterAliases {
			if pairs[h.Harness+"/"+alias.ModelID] {
				return errors.New("adapter alias shadows an exact model identifier")
			}
		}
	}

	checkRefs := func(r Rung) error {
		if len(r.Evidence) == 0 {
			return errors.New("candidate lacks evidence")
		}
		accepted := false
		for _, id := range r.Evidence {
			if !evidence[id] {
				return errors.New("dangling evidence reference")
			}
			accepted = accepted || reviewed[id]
		}
		if !accepted {
			return errors.New("candidate has only ungraded evidence")
		}
		if r.Origin != "evaluation" && r.Origin != "owner_preference" && r.Origin != "profile" && r.Origin != "user_edit" {
			return errors.New("unknown rung origin")
		}
		return nil
	}
	guides := map[string]map[Key]bool{}
	for _, c := range l.Guide {
		if !identifier(c.Harness) {
			return errors.New("invalid Guide harness")
		}
		if guides[c.Harness] == nil {
			guides[c.Harness] = map[Key]bool{}
		}
		if guides[c.Harness][c.Key] {
			return errors.New("duplicate Guide key")
		}
		guides[c.Harness][c.Key] = true
		if err := ValidateKey(c.Key); err != nil {
			return err
		}
		for _, id := range c.Evidence {
			if !evidence[id] {
				return errors.New("dangling Guide evidence reference")
			}
		}
		if c.Status == "not_evaluated" {
			if c.Best != nil || c.Limitation == "" {
				return errors.New("unevaluated Guide cell has a winner or no limitation")
			}
			continue
		}
		if c.Status != "evaluated" && c.Status != "evaluated_provisional" || c.Best == nil || c.Best.Harness != c.Harness || c.Best.Origin != "evaluation" || c.Status == "evaluated_provisional" && !c.Best.Provisional {
			return errors.New("invalid evaluated Guide cell")
		}
		if err := checkRefs(*c.Best); err != nil {
			return err
		}
		if err := l.validateLadder(c.Key, Ladder{Rungs: []Rung{*c.Best}}, mandatory(c.Key, false)); err != nil {
			return err
		}
	}
	for _, keys := range guides {
		if len(keys) != len(Keys()) {
			return errors.New("invalid Guide key coverage")
		}
		for _, k := range Keys() {
			if !keys[k] {
				return errors.New("incomplete Guide coverage")
			}
		}
	}
	rankings := map[Key]bool{}
	for _, ranking := range l.Rankings {
		if rankings[ranking.Key] {
			return errors.New("duplicate ranking")
		}
		rankings[ranking.Key] = true
		if err := l.validateLadder(ranking.Key, Ladder{Rungs: ranking.Candidates}, mandatory(ranking.Key, false)); err != nil {
			return err
		}
		for _, r := range ranking.Candidates {
			if r.Origin != "evaluation" {
				return errors.New("preference in evaluated ranking")
			}
			if err := checkRefs(r); err != nil {
				return err
			}
		}
	}
	scope := Scope{Kind: "service", ID: "shipped", Groups: l.GroupDefaults}
	if err := ValidateScope(scope); err != nil {
		return err
	}
	for _, slot := range l.GroupDefaults {
		if err := l.validateLadder(slotWork(slot), slot.Ladder, mandatory(slotWork(slot), false)); err != nil {
			return err
		}
		for _, r := range slot.Rungs {
			if err := checkRefs(r); err != nil {
				return err
			}
		}
	}
	prefs := map[Group]bool{}
	for _, pref := range l.Preferences {
		if prefs[pref.Group] || !validDate(pref.Date) || pref.Reason == "" || (pref.Group != Leads && pref.Group != SmallJobs) {
			return errors.New("invalid owner preference")
		}
		prefs[pref.Group] = true
		k := Key{ProjectLead, None, ComplexityNone}
		if pref.Group == SmallJobs {
			k = Key{GitMessages, None, ComplexityNone}
		}
		if err := l.validateLadder(k, Ladder{Rungs: pref.Rungs}, mandatory(k, false)); err != nil {
			return err
		}
		for _, r := range pref.Rungs {
			if r.Origin != "owner_preference" {
				return errors.New("invalid preference provenance")
			}
			if err := checkRefs(r); err != nil {
				return err
			}
		}
	}

	if complete {
		if len(l.Models) == 0 || len(l.HarnessModels) == 0 || len(l.Evidence) == 0 || len(guides) == 0 || len(l.GroupDefaults) != 35 || len(l.Rankings) != len(Keys()) {
			return errors.New("incomplete shipped release")
		}
		for _, k := range Keys() {
			if !rankings[k] {
				return errors.New("missing ranking key")
			}
		}
		for _, cell := range l.Guide {
			if cell.Best == nil {
				continue
			}
			found := false
			for _, ranking := range l.Rankings {
				if ranking.Key == cell.Key {
					for _, r := range ranking.Candidates {
						if sameCandidate(r, *cell.Best) {
							found = true
							break
						}
					}
				}
			}
			if !found {
				return errors.New("Guide winner absent from evaluation ranking")
			}
		}
		members := map[Group][]Kind{Leads: {RepositoryAgent, ProjectLead, TeamLead}, Builders: {Builder}, TestWriters: {TestWriter}, Reviewers: {Reviewer}, SmallJobs: {GitMessages}}
		for _, slot := range l.GroupDefaults {
			if !slices.Equal(slot.Members, members[slot.Group]) || slot.ListVersion != l.ListVersion {
				return errors.New("invalid shipped group membership or version")
			}
			for _, r := range slot.Rungs {
				found := false
				if r.Origin == "owner_preference" {
					for _, pref := range l.Preferences {
						if pref.Group == slot.Group {
							for _, p := range pref.Rungs {
								if sameCandidate(r, p) {
									found = true
								}
							}
						}
					}
				} else {
					k := slotWork(slot)
					for _, ranking := range l.Rankings {
						if ranking.Key == k {
							for _, candidate := range ranking.Candidates {
								if sameCandidate(r, candidate) {
									found = true
								}
							}
						}
					}
				}
				if !found {
					return errors.New("shipped seed has no matching ranking or owner preference")
				}
			}
		}
	}
	return nil
}
func sameCandidate(a, b Rung) bool {
	return a.Harness == b.Harness && a.ModelID == b.ModelID && a.Canonical == b.Canonical && a.Effort == b.Effort && a.Tier == b.Tier && a.Origin == b.Origin && a.Provisional == b.Provisional && slices.Equal(a.Evidence, b.Evidence)
}
func unique[T comparable](values []T) bool {
	seen := map[T]bool{}
	for _, v := range values {
		if seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

// Profile is approved configuration, never runtime inventory. GovernsHarness must explicitly
// authorize replacing shipped metadata for that harness. An unapproved profile is rejected.
type Profile struct {
	ID             string
	Revision       uint64
	Approved       bool
	GovernsHarness string
	AppendOnly     bool // Owner additions must not replace shipped permissions.
	Models         []Model
	HarnessModels  []HarnessModel
}

func (l *List) WithProfile(p Profile) (*List, error) {
	if !p.Approved || !identifier(p.ID) || p.Revision == 0 || !identifier(p.GovernsHarness) {
		return nil, errors.New("unapproved profile")
	}
	copy := *l
	copy.Models = slices.Clone(l.Models)
	for i := range copy.Models {
		copy.Models[i].Aliases = slices.Clone(copy.Models[i].Aliases)
	}
	copy.HarnessModels = slices.Clone(l.HarnessModels)
	for _, m := range p.Models {
		found := false
		for _, old := range copy.Models {
			if old.Canonical == m.Canonical {
				found = true
				if old.Vendor != m.Vendor || !slices.Equal(old.Aliases, m.Aliases) {
					return nil, errors.New("profile changes canonical identity mapping")
				}
			}
		}
		if !found {
			m.Aliases = slices.Clone(m.Aliases)
			copy.Models = append(copy.Models, m)
		}
	}
	if !p.AppendOnly {
		copy.HarnessModels = slices.DeleteFunc(copy.HarnessModels, func(h HarnessModel) bool { return h.Harness == p.GovernsHarness })
	}
	for _, h := range p.HarnessModels {
		if h.Harness != p.GovernsHarness {
			return nil, errors.New("profile governs another harness")
		}
		h.TagSource = "profile"
		h.ProfileID = p.ID
		h.ProfileRevision = p.Revision
		copy.HarnessModels = append(copy.HarnessModels, h)
	}
	// Freeze both retained and profile metadata at this approval revision.
	for i := range copy.HarnessModels {
		h := &copy.HarnessModels[i]
		h.AdapterAliases = slices.Clone(h.AdapterAliases)
		h.Tags = slices.Clone(h.Tags)
		h.Efforts = slices.Clone(h.Efforts)
		h.Tiers = slices.Clone(h.Tiers)
	}
	// Validate metadata independently: a profile may remove permissions and invalidate saved
	// or shipped suggestions immediately, so those suggestions must not veto the new policy.
	metadata := copy
	metadata.Guide = nil
	metadata.Rankings = nil
	metadata.GroupDefaults = nil
	metadata.Preferences = nil
	if err := metadata.validate(false); err != nil {
		return nil, err
	}
	return &copy, nil
}

// ValidateStoredLadder checks approved metadata without requiring current availability.
// Migration uses it to retain invalid historical values in its audit without executing them.
func (l *List) ValidateStoredLadder(key Key, ladder Ladder) error {
	return l.validateLadder(key, ladder, mandatory(key, false))
}
