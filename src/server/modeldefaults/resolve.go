package modeldefaults

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// AdvertisedModel is availability evidence for exactly one account, machine and run mode.
// It deliberately has no capability tags. Runtime output cannot widen approved permissions.
type AdvertisedModel struct {
	// AdvertisedAlias records the short picker ID only after versioned identity verification.
	AdvertisedAlias  string `json:",omitempty"`
	Provider         string `json:",omitempty"`
	AdapterVersion   string `json:",omitempty"`
	Label            string `json:",omitempty"` // Display only, never identity evidence.
	ModelID          string
	Canonical        string
	Efforts          []string
	Tiers            []string
	NormalizedEffort string
	FixedSemantics   string
}

type Placement struct {
	MachineID           string
	SignInID            string // A server sign-in or an explicit machine-local account identity.
	CredentialRevision  uint64
	Harness             string
	RunMode             string
	ConfiguredRunMode   string // The selected harness setting, independent of its supported modes.
	InventoryRevision   string
	EligibleMachine     bool
	SignedIn            bool
	Authorized          bool
	Blocked             bool
	QuotaExhausted      bool
	ExhaustedModels     []string
	UnknownAliasMapping bool
	Cut                 bool
	Priority            int // The caller's existing machine and preferred-account ordering, lower first.
	Models              []AdvertisedModel
}

type ReviewException struct{ GrantID, ProjectID, RepositoryID, SubjectID string }

// Request contains authoritative assignment boundaries and scope relationships supplied by
// the caller. It does not authenticate user actions or consume grants. Later storage stages
// must recheck those facts and eligibility atomically before queuing any command.
type Request struct {
	// ImportPlanning keeps lead coordination requirements while inheriting
	// the planning team's high-complexity order.
	ImportPlanning bool `json:",omitempty"`
	ImageReview    bool `json:",omitempty"`
	Key            Key
	ProjectID      string
	RepositoryID   string
	ServiceID      string
	Scopes         []Scope
	Inventory      []Placement
	TargetMachine  string
	TargetSignIn   string
	// TargetHarness limits the order to one harness that the owner chose without a model.
	TargetHarness string `json:",omitempty"`
	RunMode       string
	// UseConfiguredRunModes is for settings projections and fills. Each placement keeps its
	// configured mode. Durable launch callers must supply their explicit run mode instead.
	UseConfiguredRunModes bool
	InventoryRevision     string
	Required              []Capability
	ReadOnly              bool
	WritesProduction      bool
	BuilderModel          string
	builderEffort         string // Set only from the actual builder selected in ResolvePair.
	AuthorVendors         []string
	ReviewedSubjectID     string
	ReviewException       *ReviewException
	WholeFlow             bool
	// AdditionalReviewerVendors records separately reserved independent review seats.
	AdditionalReviewerVendors []string
	// ExactChoice is accepted only after the caller validates current scoped grant authority.
	// It receives all hard checks and never falls through to a different choice.
	ExactChoice *Rung
	GrantID     string
	// PreferredBuilderVendor keeps a replacement on the vendor that delivered the work.
	PreferredBuilderVendor string `json:",omitempty"`
}

type Source struct {
	Kind           string
	ID             string
	Revision       uint64
	LadderRevision uint64
	WorkOverride   *Key
	Group          *Slot
}

type Rejection struct {
	Source                    Source
	RungID                    string
	Rank                      int
	MachineID, SignInID, Code string
	AdditionalCodes           []string
}

type Selection struct {
	Rung            Rung
	Rank            int
	Canonical       string
	Vendor          string
	Source          Source
	Placement       Placement
	ListVersion     string
	PolicyRevision  string
	ProfileID       string
	ProfileRevision uint64
	GrantID         string
}

type Fallback struct {
	Source      Source
	Rejections  []Rejection
	Replacement *Selection
}

type Result struct {
	Key       Key
	Selection *Selection
	Fallbacks []Fallback
	// Rejections describes the selected or final level. Skipped saved levels retain their own reasons.
	Rejections []Rejection
	Failure    string
	// Requirements names independent workflow seats. A single resolution never completes a panel.
	Requirements []string
	// UnavailableSuggestions are omitted shipped seeds, never executable or saved overrides.
	UnavailableSuggestions []Rejection
}

func mandatory(k Key, readOnly bool) []Capability {
	switch k.Kind {
	case RepositoryAgent, ProjectLead, TeamLead:
		return []Capability{Coordinates}
	case Builder:
		if readOnly {
			return []Capability{ReadOnlyScouting}
		}
		return []Capability{WritesCode}
	case TestWriter:
		return []Capability{WritesTests}
	case Reviewer:
		return []Capability{Reviews}
	case GitMessages:
		return []Capability{WritesMessages}
	}
	return nil
}
func requirements(req Request) []Capability {
	tags := mandatory(req.Key, req.ReadOnly)
	if req.WritesProduction {
		tags = append(tags, WritesCode)
	}
	for _, tag := range req.Required {
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	return tags
}

func (l *List) canonical(identity string) string {
	for _, m := range l.Models {
		if m.Canonical == identity || slices.Contains(m.Aliases, identity) {
			return m.Canonical
		}
	}
	return ""
}

func (l *List) knownVendor(vendor string) bool {
	if vendor == "" {
		return false
	}
	for _, m := range l.Models {
		if m.Vendor == vendor {
			return true
		}
	}
	return false
}

func validateContext(req Request) error {
	if err := ValidateKey(req.Key); err != nil {
		return err
	}
	if req.UseConfiguredRunModes && req.RunMode != "" || !req.UseConfiguredRunModes && req.RunMode != "acp" && req.RunMode != "interactive" {
		return errors.New("explicit supported run mode required")
	}
	if len(req.Inventory) > 256 {
		return errors.New("too many inventory placements")
	}
	if len(req.Scopes) > 3 {
		return errors.New("too many policy scopes")
	}
	seen := map[string]bool{}
	for _, scope := range req.Scopes {
		if err := validateScope(scope, false); err != nil {
			return err
		}
		expected := map[string]string{"service": req.ServiceID, "repository": req.RepositoryID, "project": req.ProjectID}[scope.Kind]
		if expected == "" || scope.ID != expected || seen[scope.Kind] {
			return errors.New("scope does not belong to launch context")
		}
		seen[scope.Kind] = true
	}
	if req.ExactChoice != nil && req.GrantID == "" || req.GrantID != "" && req.ExactChoice == nil && (req.Key.Kind != Reviewer || !reviewExceptionMatches(req) || req.ReviewException.GrantID != req.GrantID) {
		return errors.New("exact selection requires validated grant reference")
	}
	for _, tag := range req.Required {
		if !slices.Contains(capabilities, tag) {
			return errors.New("unknown required capability")
		}
	}
	return nil
}

func validateRequest(req Request) error {
	if err := validateContext(req); err != nil {
		return err
	}
	if req.Key.Kind == Reviewer && req.ReviewedSubjectID == "" {
		return errors.New("reviewed subject required")
	}
	return nil
}

func applicable(scope Scope, key Key) (*Ladder, Source) {
	source := Source{Kind: scope.Kind, ID: scope.ID, Revision: scope.Revision}
	for _, w := range scope.Work {
		if w.Key == key || w.Key == defaultKey(key) {
			keyCopy := w.Key
			source.WorkOverride = &keyCopy
			source.LadderRevision = w.Ladder.Revision
			copy := cloneLadder(w.Ladder)
			return &copy, source
		}
	}
	slot := slotKey(key)
	for _, g := range scope.Groups {
		if sameSlot(g, slot) {
			source.Group = &Slot{Group: g.Group, Area: g.Area, Complexity: g.Complexity}
			source.LadderRevision = g.Revision
			copy := cloneLadder(g.Ladder)
			return &copy, source
		}
	}
	return nil, source
}

func reviewExceptionMatches(req Request) bool {
	e := req.ReviewException
	return e != nil && e.GrantID != "" && e.SubjectID != "" && e.SubjectID == req.ReviewedSubjectID && e.ProjectID == req.ProjectID && e.RepositoryID == req.RepositoryID
}

func (l *List) hardCheck(req Request, r Rung) string {
	if reason := l.candidate(r, requirements(req)); reason != "" {
		return reason
	}
	h, m := l.metadata(r)
	if h.RequiresInteractive && !req.UseConfiguredRunModes && req.RunMode != "interactive" {
		return "unsupported_run_mode"
	}
	if req.Key.Kind == TestWriter {
		builder := l.canonical(req.BuilderModel)
		if builder == "" {
			return "unknown_identity"
		}
		if builder == m.Canonical {
			return "pair_constraint"
		}
	}
	if req.Key.Kind == Reviewer {
		if req.ImageReview && !h.ImageInput {
			return "missing_capability"
		}
		if len(req.AuthorVendors) == 0 {
			return "unknown_identity"
		}
		for _, vendor := range req.AuthorVendors {
			if !l.knownVendor(vendor) {
				return "unknown_identity"
			}
		}
		if slices.Contains(req.AuthorVendors, m.Vendor) && !reviewExceptionMatches(req) {
			return "review_constraint"
		}
		effort := r.Effort
		if effort == "fixed" {
			effort = h.FixedSemantics
		}
		if req.WholeFlow {
			if effort != "high" {
				return "invalid_effort"
			}
			// A supplementary reviewer is never the sole whole-flow gate. A Codex whole-flow
			// review also needs an independently reserved reviewer of another provider.
			distinct := false
			for _, vendor := range req.AdditionalReviewerVendors {
				if l.knownVendor(vendor) && vendor != m.Vendor {
					distinct = true
				}
			}
			if (h.SupplementaryOnly || h.NeedsIndependentVendorReviewer) && !distinct {
				return "missing_additional_reviewer"
			}
		}
	}
	return ""
}

func orderedPlacements(req Request) []Placement {
	ps := slices.Clone(req.Inventory)
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Priority != ps[j].Priority {
			return ps[i].Priority < ps[j].Priority
		}
		if ps[i].MachineID != ps[j].MachineID {
			return ps[i].MachineID < ps[j].MachineID
		}
		return ps[i].SignInID < ps[j].SignInID
	})
	return ps
}

func (l *List) placementCheck(req Request, r Rung, p Placement) string {
	if !p.SignedIn || !p.Authorized || !identifier(p.SignInID) {
		return "no_sign_in"
	}
	if !identifier(p.MachineID) {
		return "no_eligible_machine"
	}
	if p.CredentialRevision == 0 {
		return "stale_binding"
	}
	if !p.EligibleMachine {
		return "no_eligible_machine"
	}
	if p.Blocked {
		return "account_blocked"
	}
	if p.QuotaExhausted || slices.Contains(p.ExhaustedModels, r.ModelID) {
		return "quota_exhausted"
	}
	if p.RunMode != "acp" && p.RunMode != "interactive" || !req.UseConfiguredRunModes && p.RunMode != req.RunMode || req.UseConfiguredRunModes && p.ConfiguredRunMode != "" && p.RunMode != p.ConfiguredRunMode {
		return "unsupported_run_mode"
	}
	if h, _ := l.metadata(r); h.RequiresInteractive && p.RunMode != "interactive" {
		return "unsupported_run_mode"
	}
	for _, m := range p.Models {
		if m.ModelID == r.ModelID {
			if l.canonical(m.Canonical) != r.Canonical {
				return "unknown_identity"
			}
			h, model := l.metadata(r)
			if strings.HasPrefix(h.ProfileID, "owner-") {
				if p.RunMode != "acp" {
					return "unsupported_run_mode"
				}
				if m.Provider != "" && !strings.EqualFold(m.Provider, model.Vendor) {
					return "unknown_identity"
				}
			}
			if h.EncodedEffort != "" && m.NormalizedEffort != r.Effort {
				return "invalid_effort"
			}
			if !slices.Contains(m.Efforts, r.Effort) || m.NormalizedEffort != "" && m.NormalizedEffort != r.Effort || r.Effort == "fixed" && !validEffort(m.FixedSemantics) {
				return "invalid_effort"
			}
			if r.Effort == "fixed" && m.FixedSemantics != h.FixedSemantics {
				return "invalid_effort"
			}
			if !slices.Contains(m.Tiers, "standard") {
				return "nonstandard_tier"
			}
			return ""
		}
	}
	if p.UnknownAliasMapping {
		return "unknown_alias_mapping"
	}
	if p.Cut {
		return "incomplete_inventory"
	}
	return "model_unavailable"
}

// aims reports whether the request lets the rung run at the placement.
func (req Request) aims(r Rung, p Placement) bool {
	return p.Harness == r.Harness && (req.TargetHarness == "" || p.Harness == req.TargetHarness) &&
		(req.TargetMachine == "" || p.MachineID == req.TargetMachine) &&
		(req.TargetSignIn == "" || p.SignInID == req.TargetSignIn)
}

// Harnesses names the harnesses of the request's order, best first, each once. It leaves out a
// harness that has a working sign-in there and still cannot run any of its rungs, such as one at
// its usage limit. A harness whose only obstacle is its sign-in stays, so that the owner sees it.
func (l *List) Harnesses(req Request) ([]string, error) {
	if err := validateRequest(req); err != nil {
		return nil, err
	}
	var rungs []Rung
	for _, kind := range []string{"project", "repository", "service"} {
		for _, scope := range req.Scopes {
			if ladder, _ := applicable(scope, req.orderKey()); scope.Kind == kind && ladder != nil {
				rungs = append(rungs, ladder.Rungs...)
			}
		}
	}
	rungs = append(rungs, l.Seed(req.orderKey()).Rungs...)
	var order []string
	starts, signedIn := map[string]bool{}, map[string]bool{}
	for _, r := range rungs {
		if l.hardCheck(req, r) != "" {
			continue
		}
		if !slices.Contains(order, r.Harness) {
			order = append(order, r.Harness)
		}
		for _, p := range req.Inventory {
			if !req.aims(r, p) {
				continue
			}
			switch l.placementCheck(req, r, p) {
			case "":
				starts[r.Harness] = true
			case "no_sign_in", "no_eligible_machine", "stale_binding", "account_blocked":
			default:
				signedIn[r.Harness] = true
			}
		}
	}
	return slices.DeleteFunc(order, func(harness string) bool { return signedIn[harness] && !starts[harness] }), nil
}

// Resolve walks scope levels before specificity, then all placements of each ordered rung.
// A selection means eligible in this snapshot. It never claims that a process started.
func (l *List) Resolve(req Request) (Result, error) { return l.resolve(req, nil) }

// CanPairBuilder checks the model and effort of a new preference across
// builder areas. Selection still requires an independent writer at launch.
func (l *List) CanPairBuilder(req Request, rule TestCounterpart) bool {
	for _, h := range l.HarnessModels {
		if h.Canonical != rule.Builder {
			continue
		}
		r := Rung{Harness: h.Harness, ModelID: h.ModelID, Canonical: h.Canonical, Effort: rule.Effort, Tier: "standard"}
		if l.candidate(r, []Capability{WritesCode}) != "" {
			continue
		}
		for _, p := range req.Inventory {
			if p.Harness == r.Harness && l.placementCheck(req, r, p) == "" {
				return true
			}
		}
	}
	return false
}

// applicable returns a private copy, so a failed builder attempt cannot
// reorder saved defaults or affect a later pairing.
func (ladder *Ladder) preferCounterpart(req Request) {
	if req.Key.Kind != TestWriter || req.builderEffort == "" {
		return
	}
	for _, rule := range ladder.TestCounterparts {
		if rule.Builder != req.BuilderModel || rule.Effort != req.builderEffort {
			continue
		}
		for i, r := range ladder.Rungs {
			if r.ID == rule.TestRungID {
				copy(ladder.Rungs[1:i+1], ladder.Rungs[:i])
				ladder.Rungs[0] = r
				return
			}
		}
	}
}

func (req Request) orderKey() Key {
	if req.ImportPlanning && req.Key.Kind == ProjectLead {
		return Key{Kind: Builder, Area: "planning", Complexity: High}
	}
	return req.Key
}

func (l *List) resolve(req Request, pairCheck func(Selection) bool) (Result, error) {
	if req.Key.Kind == Reviewer && req.WholeFlow && hasComplexity(req.Key.Complexity) {
		req.Key.Complexity = High
	}
	result := Result{Key: req.Key}
	if err := validateRequest(req); err != nil {
		return result, err
	}
	for _, ranking := range l.Rankings {
		if ranking.Key == defaultKey(req.Key) {
			result.Requirements = slices.Clone(ranking.Requirements)
			break
		}
	}

	type level struct {
		ladder Ladder
		source Source
		saved  bool
	}
	var levels []level
	if req.ExactChoice != nil {
		if err := rungShape(Ladder{Rungs: []Rung{*req.ExactChoice}}); err != nil {
			return result, err
		}
		levels = append(levels, level{ladder: Ladder{Rungs: []Rung{*cloneRung(req.ExactChoice)}}, source: Source{Kind: "grant", ID: req.GrantID}})
	} else {
		for _, kind := range []string{"project", "repository", "service"} {
			for _, scope := range req.Scopes {
				if scope.Kind == kind {
					ladder, source := applicable(scope, req.orderKey())
					if ladder != nil {
						ladder.preferCounterpart(req)
						levels = append(levels, level{*ladder, source, true})
					}
				}
			}
		}
		seed, unavailable, err := l.Prefill(req)
		if err != nil {
			return result, err
		}
		result.UnavailableSuggestions = unavailable
		slot := slotKey(req.orderKey())
		slot.Ladder = Ladder{}
		levels = append(levels, level{ladder: seed, source: Source{Kind: "shipped", ID: l.ListVersion, Group: &slot}})
	}
	// Try the previous contributor's vendor across automatic defaults first.
	// Exact grants and owner-edited orders always keep their precedence.
	prefer := req.Key.Kind == Builder && req.PreferredBuilderVendor != "" && req.ExactChoice == nil
	anyRungs := false
	for _, level := range levels {
		var rejected []Rejection
		indexes := map[string]int{}
		record := func(r Rung, rank int, p Placement, code string) {
			if index, seen := indexes[r.ID]; seen {
				reason := &rejected[index]
				if reason.Code != code && !slices.Contains(reason.AdditionalCodes, code) {
					reason.AdditionalCodes = append(reason.AdditionalCodes, code)
				}
				return
			}
			indexes[r.ID] = len(rejected)
			rejected = append(rejected, Rejection{Source: level.source, RungID: r.ID, Rank: rank, MachineID: p.MachineID, SignInID: p.SignInID, Code: code})
		}

		if len(level.ladder.Rungs) == 0 {
			record(Rung{}, 0, Placement{}, "no_configured_rungs")
		}
		invalidShape := rungShape(level.ladder) != nil
		for i, r := range level.ladder.Rungs {
			anyRungs = true
			if invalidShape {
				record(r, i+1, Placement{}, "unapproved_policy")
				continue
			}
			if reason := l.hardCheck(req, r); reason != "" {
				record(r, i+1, Placement{}, reason)
				continue
			}
			if prefer && level.ladder.Origin == "initial_fill" {
				if _, m := l.metadata(r); m.Vendor != req.PreferredBuilderVendor {
					continue
				}
			}
			placements := 0
			for _, p := range orderedPlacements(req) {
				if !req.aims(r, p) {
					continue
				}
				placements++
				if reason := l.placementCheck(req, r, p); reason != "" {
					record(r, i+1, p, reason)
					continue
				}
				h, m := l.metadata(r)
				selection := Selection{Rung: *cloneRung(&r), Rank: i + 1, Canonical: m.Canonical, Vendor: m.Vendor, Source: level.source, Placement: p, ListVersion: l.ListVersion, PolicyRevision: h.PolicyRevision, ProfileID: h.ProfileID, ProfileRevision: h.ProfileRevision, GrantID: req.GrantID}
				// Detach the inventory from caller-owned slices and avoid leaking unrelated models.
				selection.Placement.Models = nil
				if pairCheck != nil && !pairCheck(selection) {
					record(r, i+1, p, "pair_constraint")
					continue
				}
				result.Rejections = rejected
				result.Selection = &selection
				for i := range result.Fallbacks {
					copy := selection
					result.Fallbacks[i].Replacement = &copy
				}
				return result, nil
			}
			if placements == 0 {
				code := "no_sign_in"
				if req.TargetMachine != "" {
					code = "no_eligible_machine"
				}
				record(r, i+1, Placement{}, code)
			}
		}
		result.Rejections = rejected
		if level.saved {
			result.Fallbacks = append(result.Fallbacks, Fallback{Source: level.source, Rejections: rejected})
		}
	}
	if prefer {
		// No eligible match. Preserve the usual order and refusal reasons.
		req.PreferredBuilderVendor = ""
		return l.resolve(req, pairCheck)
	}
	result.Failure = "no_configured_rungs"
	if anyRungs {
		result.Failure = "no_eligible_rung"
	}
	return result, nil
}

// Prefill projects only approved evaluated or owner-preferred seeds through the current inventory.
// Skipped suggestions remain available in Seed and Guide, without becoming executable defaults.
func (l *List) Prefill(req Request) (Ladder, []Rejection, error) {
	if err := validateContext(req); err != nil {
		return Ladder{}, nil, err
	}
	seed := l.Seed(req.orderKey())
	filled := cloneLadder(seed)
	filled.Rungs = nil
	var skipped []Rejection
	for i, r := range seed.Rungs {
		rejection := Rejection{RungID: r.ID, Rank: i + 1}
		reason := l.candidate(r, requirements(req))
		eligible := false
		h, _ := l.metadata(r)
		if reason == "" && h.RequiresInteractive && !req.UseConfiguredRunModes && req.RunMode != "interactive" {
			reason = "unsupported_run_mode"
		}
		if reason == "" {
			reason = "no_sign_in"
			if req.TargetMachine != "" {
				reason = "no_eligible_machine"
			}
			for _, p := range orderedPlacements(req) {
				if !req.aims(r, p) {
					continue
				}
				reason = l.placementCheck(req, r, p)
				if reason == "" {
					eligible = true
					break
				}
				if rejection.Code == "" {
					rejection.Code = reason
					rejection.MachineID = p.MachineID
					rejection.SignInID = p.SignInID
				} else if rejection.Code != reason && !slices.Contains(rejection.AdditionalCodes, reason) {
					rejection.AdditionalCodes = append(rejection.AdditionalCodes, reason)
				}
			}
		}
		if eligible {
			filled.Rungs = append(filled.Rungs, r)
		} else {
			if rejection.Code == "" {
				rejection.Code = reason
			}
			skipped = append(skipped, rejection)
		}
	}
	filled.Origin = "initial_fill"
	filled.ListVersion = l.ListVersion
	filled.SnapshotID = req.InventoryRevision
	return filled, skipped, nil
}

type PairResult struct {
	Builder Result
	Tests   Result
}

// ResolvePair reserves no state. The caller must persist both returned identities atomically.
// The first builder with a valid test partner wins. A matching counterpart
// is tried first within its own scope, followed by the regular test order.
func (l *List) ResolvePair(build, test Request) (PairResult, error) {
	if build.Key.Kind != Builder || test.Key.Kind != TestWriter {
		return PairResult{}, errors.New("build and test requests required")
	}
	if build.ProjectID != test.ProjectID || build.RepositoryID != test.RepositoryID || build.Key.Complexity != test.Key.Complexity {
		return PairResult{}, errors.New("pair classification or context mismatch")
	}
	if err := validateRequest(test); err != nil {
		return PairResult{}, err
	}
	pair := PairResult{}
	var pairErr error
	result, err := l.resolve(build, func(selection Selection) bool {
		request := test
		request.BuilderModel = selection.Canonical
		request.builderEffort = selection.Rung.Effort
		candidate, e := l.Resolve(request)
		if e != nil {
			pairErr = e
			return false
		}
		pair.Tests = candidate
		if candidate.Selection == nil {
			return false
		}
		return true
	})
	pair.Builder = result
	if err != nil {
		return pair, err
	}
	if pairErr != nil {
		return pair, pairErr
	}
	return pair, nil
}

// CheckPair revalidates an observed pair without mutating requested history. Unknown identities
// cannot establish separation. A mismatch still needs the later durable blocking recovery flow.
func (l *List) CheckPair(build, test Rung, buildKey, testKey Key) error {
	if buildKey.Kind != Builder || testKey.Kind != TestWriter {
		return errors.New("build and test keys required")
	}
	if err := ValidateKey(buildKey); err != nil {
		return err
	}
	if err := ValidateKey(testKey); err != nil {
		return err
	}
	if reason := l.candidate(build, mandatory(buildKey, false)); reason != "" {
		return fmt.Errorf("builder: %s", reason)
	}
	if reason := l.candidate(test, mandatory(testKey, false)); reason != "" {
		return fmt.Errorf("test writer: %s", reason)
	}
	if l.canonical(build.Canonical) == "" || l.canonical(test.Canonical) == "" || l.canonical(build.Canonical) == l.canonical(test.Canonical) {
		return errors.New("pair_constraint")
	}
	return nil
}

// ValidateNewLadder checks every proposed rung, including later rungs, against approved
// metadata and at least one positive usable inventory report. Pair and review constraints
// depend on the later assignment and remain enforced by Resolve and ResolvePair.
func (l *List) ValidateNewLadder(req Request, ladder Ladder) error {
	if err := validateContext(req); err != nil {
		return err
	}
	if err := l.validateLadder(req.Key, ladder, requirements(req)); err != nil {
		return err
	}
	for _, r := range ladder.Rungs {
		h, _ := l.metadata(r)
		if h.RequiresInteractive && !req.UseConfiguredRunModes && req.RunMode != "interactive" {
			return fmt.Errorf("rung %s: unsupported_run_mode", r.ID)
		}
		eligible := false
		for _, p := range orderedPlacements(req) {
			if !req.aims(r, p) {
				continue
			}
			if l.placementCheck(req, r, p) == "" {
				eligible = true
				break
			}
		}
		if !eligible {
			return fmt.Errorf("rung %s: no positive usable inventory report", r.ID)
		}
	}
	return nil
}
