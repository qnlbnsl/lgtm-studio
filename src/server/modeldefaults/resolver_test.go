package modeldefaults

import (
	"fmt"
	"os"
	"slices"
	"testing"
)

func shippedDocument(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../internal/teams/selection/registry.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func shipped(t *testing.T) *List {
	t.Helper()
	list, err := Load(shippedDocument(t))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestShippedSeparationAndCoverage(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	if l.SchemaVersion != 2 || l.ListVersion != "2026-12-22.1" {
		t.Fatal("wrong release")
	}
	if len(l.Guide) != 4*64 || len(l.GroupDefaults) != 35 {
		t.Fatalf("incomplete coverage: %d cells, %d slots", len(l.Guide), len(l.GroupDefaults))
	}
	key := Key{RepositoryAgent, None, ComplexityNone}
	cell := l.GuideCell("claude", key)
	if cell.Best.Effort != "high" {
		t.Fatal("Guide must retain evaluated Opus high")
	}
	seed := l.Seed(key)
	if seed.Rungs[0].Effort != "medium" || seed.Rungs[0].ModelID != "claude-opus-5-6" || seed.Rungs[1].ModelID != "claude-opus-5-5" || seed.Rungs[2].Harness != "codex" {
		t.Fatal("owner preference must stay separate")
	}
	for _, h := range []string{"claude", "codex", "cursor", "antigravity"} {
		c := l.GuideCell(h, Key{GitMessages, None, ComplexityNone})
		if c.Status != "not_evaluated" || c.Best != nil {
			t.Fatal("messages have no evaluated winner")
		}
	}
}

func inventory(l *List) []Placement {
	var result []Placement
	for _, h := range []string{"claude", "codex", "cursor", "antigravity"} {
		p := Placement{MachineID: "machine", SignInID: h + "-account", CredentialRevision: 1, Harness: h, RunMode: "acp", InventoryRevision: "inventory-1", EligibleMachine: true, SignedIn: true, Authorized: true}
		for _, m := range l.HarnessModels {
			if m.Harness == h {
				p.Models = append(p.Models, AdvertisedModel{ModelID: m.ModelID, Canonical: m.Canonical, Efforts: m.Efforts, Tiers: m.Tiers, NormalizedEffort: m.EncodedEffort, FixedSemantics: m.FixedSemantics})
			}
		}
		result = append(result, p)
	}
	return result
}
func request(l *List, k Key) Request {
	return Request{Key: k, ProjectID: "project", RepositoryID: "repository", ServiceID: "service", RunMode: "acp", Inventory: inventory(l)}
}
func groupScope(kind string, k Key, ladder Ladder) Scope {
	slot := slotKey(k)
	slot.Ladder = ladder
	return Scope{Kind: kind, ID: kind, Revision: 7, Groups: []Slot{slot}}
}
func workScope(kind string, k Key, ladder Ladder) Scope {
	return Scope{Kind: kind, ID: kind, Revision: 7, Work: []WorkOverride{{Key: defaultKey(k), Ladder: ladder}}}
}
func resolve(t *testing.T, l *List, req Request) Result {
	t.Helper()
	r, err := l.Resolve(req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func hasReason(result Result, code string) bool {
	all := append([]Rejection(nil), result.Rejections...)
	all = append(all, result.UnavailableSuggestions...)
	for _, fallback := range result.Fallbacks {
		all = append(all, fallback.Rejections...)
	}
	for _, r := range all {
		if r.Code == code || slices.Contains(r.AdditionalCodes, code) {
			return true
		}
	}
	return false
}

func TestScopePrecedenceFallbackAndPreservation(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{Builder, "backend", Medium}
	seed := l.Seed(key)
	claude := Ladder{Rungs: []Rung{seed.Rungs[1]}}
	codex := Ladder{Rungs: []Rung{seed.Rungs[0]}}
	req := request(l, key)
	req.Scopes = []Scope{workScope("service", key, codex), workScope("repository", key, codex), groupScope("project", key, claude)}
	r := resolve(t, l, req)
	if r.Selection.Source.Kind != "project" || r.Selection.Rung.Harness != "claude" {
		t.Fatal("scope must precede specificity")
	}
	// A same-scope exact override masks its group even when empty.
	req.Scopes[2].Work = []WorkOverride{{Key: key, Ladder: Ladder{}}}
	r = resolve(t, l, req)
	if r.Selection.Source.Kind != "repository" || len(r.Fallbacks) != 1 || r.Fallbacks[0].Source.WorkOverride == nil || r.Fallbacks[0].Rejections[0].Code != "no_configured_rungs" {
		t.Fatalf("wrong exact override fallback: %+v", r)
	}
	if len(req.Scopes[2].Work) != 1 || len(req.Scopes[2].Work[0].Ladder.Rungs) != 0 {
		t.Fatal("resolver mutated saved override")
	}
	// Every empty scope remains an explicit, revisioned fallback.
	for i := range req.Scopes {
		req.Scopes[i] = workScope(req.Scopes[i].Kind, key, Ladder{})
	}
	r = resolve(t, l, req)
	if r.Selection.Source.Kind != "shipped" || len(r.Fallbacks) != 3 {
		t.Fatal("must exhaust project, repository, service")
	}
	for i, kind := range []string{"project", "repository", "service"} {
		if r.Fallbacks[i].Source.Kind != kind || r.Fallbacks[i].Source.Revision != 7 || r.Fallbacks[i].Replacement == nil {
			t.Fatal("missing ordered durable fallback data")
		}
	}
	// Removal resumes inheritance one level at a time.
	req.Scopes = []Scope{workScope("project", key, claude), workScope("repository", key, claude), workScope("service", key, claude)}
	for _, kind := range []string{"project", "repository", "service", "shipped"} {
		r = resolve(t, l, req)
		if r.Selection.Source.Kind != kind {
			t.Fatalf("wanted %s, got %s", kind, r.Selection.Source.Kind)
		}
		if len(req.Scopes) > 0 {
			req.Scopes = req.Scopes[1:]
		}
	}
}

func TestFallbackExhaustsRungsAndPlacementsThenRestartsAtTop(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	k := Key{ProjectLead, None, ComplexityNone}
	seed := l.Seed(k)
	req := request(l, k)
	req.Scopes = []Scope{workScope("project", k, seed), workScope("repository", k, seed)}
	req.Inventory[0].QuotaExhausted = true
	good := req.Inventory[0]
	good.SignInID = "second-account"
	good.QuotaExhausted = false
	good.Priority = 1
	req.Inventory = append(req.Inventory, good)
	r := resolve(t, l, req)
	if r.Selection.Rank != 1 || r.Selection.Placement.SignInID != "second-account" || len(r.Fallbacks) != 0 {
		t.Fatal("later placement of earlier rung must win")
	}
	req.Inventory = req.Inventory[:len(req.Inventory)-1]
	r = resolve(t, l, req)
	if r.Selection.Rank != 3 || r.Selection.Source.Kind != "project" || !hasReason(r, "quota_exhausted") {
		t.Fatal("later rung of same scope must win")
	}
	for i := range req.Inventory {
		req.Inventory[i].QuotaExhausted = true
	}
	r = resolve(t, l, req)
	if r.Selection != nil || r.Failure != "no_eligible_rung" || len(r.Fallbacks) != 2 {
		t.Fatal("full refusal must retain every saved level")
	}
	req.Inventory[0].QuotaExhausted = false
	r = resolve(t, l, req)
	if r.Selection.Source.Kind != "project" || r.Selection.Rank != 1 {
		t.Fatal("fresh assignment must restart at project scope")
	}
}

func shippedPlacementRefusals(l *List) Request {
	req := request(l, Key{ProjectLead, None, ComplexityNone})
	req.Inventory[0].QuotaExhausted = true
	blocked := req.Inventory[0]
	blocked.SignInID = "blocked-account"
	blocked.QuotaExhausted = false
	blocked.Blocked = true
	blocked.Priority = 1
	duplicate := blocked
	duplicate.SignInID = "also-blocked-account"
	duplicate.Priority = 2
	// Include a repeated refusal and unordered input to exercise distinct, ordered reasons.
	req.Inventory = append([]Placement{duplicate, blocked}, req.Inventory...)
	return req
}

func assertShippedPlacementRefusals(t *testing.T, l *List, req Request, result Result) {
	t.Helper()
	first := l.Seed(req.Key).Rungs[0]
	var refusals []Rejection
	for _, rejection := range result.UnavailableSuggestions {
		if rejection.RungID == first.ID {
			refusals = append(refusals, rejection)
		}
	}
	if len(refusals) != 1 {
		t.Fatalf("wanted one skipped suggestion for the first shipped rung, got %+v", refusals)
	}
	rejection := refusals[0]
	if rejection.Code != "quota_exhausted" || !slices.Equal(rejection.AdditionalCodes, []string{"account_blocked"}) {
		t.Errorf("distinct placement reasons were lost or duplicated: %+v", rejection)
	}
	if rejection.Rank != 1 || rejection.MachineID != "machine" || rejection.SignInID != "claude-account" {
		t.Errorf("primary refusal no longer identifies the first ordered placement: %+v", rejection)
	}
}

func TestReviewAllRefusalReasonsSurviveSuccessfulShippedFallback(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := shippedPlacementRefusals(l)
	result := resolve(t, l, req)
	if result.Selection == nil || result.Selection.Source.Kind != "shipped" || result.Selection.Rung.Harness != "codex" {
		t.Fatalf("expected the available shipped Codex fallback: %+v", result)
	}
	if len(result.UnavailableSuggestions) != 2 {
		t.Errorf("unexpected skipped suggestions: %+v", result.UnavailableSuggestions)
	}
	assertShippedPlacementRefusals(t, l, req, result)
}

func TestReviewShippedFailurePreservesPlacementReasons(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := shippedPlacementRefusals(l)
	for i := range req.Inventory {
		if req.Inventory[i].Harness == "codex" {
			req.Inventory[i].SignedIn = false
		}
	}
	result := resolve(t, l, req)
	if result.Selection != nil || result.Failure == "" || len(result.UnavailableSuggestions) != 3 {
		t.Fatalf("expected every shipped suggestion to be unavailable: %+v", result)
	}
	assertShippedPlacementRefusals(t, l, req, result)
	if !hasReason(result, "no_sign_in") {
		t.Error("the later shipped rung's refusal was lost")
	}
}

func TestPlacementReasonsAndNoInventoryUnion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, reason string
		change       func(*Request)
	}{
		{"signed out", "no_sign_in", func(r *Request) { r.Inventory[0].SignedIn = false }},
		{"blocked", "account_blocked", func(r *Request) { r.Inventory[0].Blocked = true }},
		{"quota", "quota_exhausted", func(r *Request) { r.Inventory[0].QuotaExhausted = true }},
		{"missing model", "model_unavailable", func(r *Request) { r.Inventory[0].Models = nil }},
		{"cut inventory", "incomplete_inventory", func(r *Request) { r.Inventory[0].Models = nil; r.Inventory[0].Cut = true }},
		{"offline machine", "no_eligible_machine", func(r *Request) { r.Inventory[0].EligibleMachine = false }},
		{"target machine", "no_eligible_machine", func(r *Request) { r.TargetMachine = "another-machine" }},
		{"wrong mode", "unsupported_run_mode", func(r *Request) { r.Inventory[0].RunMode = "interactive" }},
		{"unknown identity", "unknown_identity", func(r *Request) {
			for i := range r.Inventory[0].Models {
				r.Inventory[0].Models[i].Canonical = ""
			}
		}},
		{"runtime fast tier", "nonstandard_tier", func(r *Request) {
			for i := range r.Inventory[0].Models {
				r.Inventory[0].Models[i].Tiers = []string{"fast"}
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := shipped(t)
			k := Key{ProjectLead, None, ComplexityNone}
			req := request(l, k)
			tc.change(&req)
			r := resolve(t, l, req)
			if !hasReason(r, tc.reason) {
				t.Fatalf("missing %s: %+v", tc.reason, r.Rejections)
			}
		})
	}
	l := shipped(t)
	req := request(l, Key{ProjectLead, None, ComplexityNone})
	req.TargetSignIn = "claude-account"
	req.Inventory[0].Models = nil
	other := req.Inventory[0]
	other.SignInID = "other-account"
	other.Models = inventory(l)[0].Models
	req.Inventory = append(req.Inventory, other)
	r := resolve(t, l, req)
	if r.Selection != nil {
		t.Fatal("target account cannot borrow another account inventory")
	}
}

func TestLeadAreasAndGroupEditsKeepExactOverrides(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	for _, kind := range []Kind{RepositoryAgent, ProjectLead, TeamLead} {
		for _, area := range []Area{"infra", "mobile-ui"} {
			key := Key{kind, area, ComplexityNone}
			req := request(l, key)
			ladder := l.Seed(key)
			scope := groupScope("project", key, ladder)
			scope.Work = []WorkOverride{{Key: key, Ladder: cloneLadder(ladder)}}
			changed := cloneLadder(ladder)
			changed.Rungs = changed.Rungs[2:]
			updated := WithGroup(scope, Slot{Group: Leads, Area: Any, Complexity: ComplexityNone, Ladder: changed})
			req.Scopes = []Scope{updated}
			r := resolve(t, l, req)
			if r.Selection.Rung.Harness != "claude" || r.Selection.Source.WorkOverride == nil {
				t.Fatal("group update overwrote an explicit equal override")
			}
			req.Scopes = []Scope{WithoutWork(updated, key)}
			r = resolve(t, l, req)
			if r.Selection.Rung.Harness != "codex" || r.Selection.Source.Group == nil {
				t.Fatal("removal must use current group without merging")
			}
			if l.GuideCell("claude", key).Best != nil {
				t.Fatal("area inheritance must not invent evaluation")
			}
		}
	}
}

func TestPrefillAndGuideRemainIndependent(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	k := Key{ProjectLead, None, ComplexityNone}
	req := request(l, k)
	ladder, _, err := l.Prefill(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ladder.Rungs) != 3 || ladder.Rungs[0].Harness != "claude" || ladder.Rungs[0].Effort != "medium" {
		t.Fatal("owner-preferred lead order lost")
	}
	req.Inventory[0].SignedIn = false
	ladder, _, err = l.Prefill(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ladder.Rungs) != 1 || ladder.Rungs[0].Harness != "codex" {
		t.Fatal("prefill must only include signed-in advertised choices")
	}
	req.Inventory = nil
	ladder, _, err = l.Prefill(req)
	if err != nil || len(ladder.Rungs) != 0 {
		t.Fatal("empty inventory must have empty fill")
	}
	if l.GuideCell("claude", Key{RepositoryAgent, None, ComplexityNone}).Best.Effort != "high" {
		t.Fatal("availability changed Guide winner")
	}
}

func TestPairSelectionAndCanonicalSeparation(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	build := request(l, Key{Builder, "backend", Medium})
	tests := request(l, Key{TestWriter, "backend", Medium})
	build.Inventory = build.Inventory[1:2]
	tests.Inventory = tests.Inventory[1:2]
	pair, err := l.ResolvePair(build, tests)
	if err != nil {
		t.Fatal(err)
	}
	if pair.Builder.Selection.Canonical != "gpt-6.1-sol" || pair.Tests.Selection.Canonical != "gpt-6-luna" {
		t.Fatal("Codex pair must skip reserved builder identity")
	}
	// First builder cannot consume the only test identity: skip it and find a viable pair.
	k := Key{Builder, "contracts", Low}
	build = request(l, k)
	tests = request(l, Key{TestWriter, "contracts", Low})
	tests.Scopes = []Scope{workScope("project", tests.Key, Ladder{Rungs: []Rung{l.Seed(k).Rungs[0]}})}
	tests.ExactChoice = &tests.Scopes[0].Work[0].Ladder.Rungs[0]
	tests.GrantID = "validated-test-grant"
	pair, err = l.ResolvePair(build, tests)
	if err != nil {
		t.Fatal(err)
	}
	if pair.Builder.Selection.Canonical == pair.Tests.Selection.Canonical || !hasReason(pair.Builder, "pair_constraint") {
		t.Fatal("builder must advance for a possible pair")
	}
	// A later builder change must be checked against the reserved test identity.
	if err := l.CheckPair(pair.Tests.Selection.Rung, pair.Tests.Selection.Rung, k, tests.Key); err == nil {
		t.Fatal("same canonical model accepted")
	}
}

func TestReviewVendorExceptionAndPanels(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{Reviewer, "backend", Low})
	req.ReviewedSubjectID = "subject"
	req.AuthorVendors = []string{"anthropic"}
	r := resolve(t, l, req)
	if r.Selection.Vendor != "openai" || !hasReason(r, "review_constraint") {
		t.Fatal("reseller harness cannot substitute for provider distinction")
	}
	req.ReviewException = &ReviewException{GrantID: "grant", ProjectID: req.ProjectID, RepositoryID: req.RepositoryID, SubjectID: "subject"}
	r = resolve(t, l, req)
	if r.Selection.Vendor != "anthropic" {
		t.Fatal("valid scoped exception ignored")
	}
	req.ReviewException.SubjectID = "different-subject"
	r = resolve(t, l, req)
	if r.Selection.Vendor != "openai" {
		t.Fatal("exception leaked to another subject")
	}
	req.AuthorVendors = []string{""}
	r = resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "unknown_identity") {
		t.Fatal("unknown provider cannot establish independent review")
	}
	req.AuthorVendors = []string{"anthropic"}
	req.WholeFlow = true
	req.Key.Complexity = High
	r = resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "missing_additional_reviewer") {
		t.Fatal("Codex whole-flow review needs independent vendor")
	}
	req.AdditionalReviewerVendors = []string{"xai"}
	r = resolve(t, l, req)
	if r.Selection == nil || r.Selection.Rung.Effort != "high" {
		t.Fatal("complete panel failed")
	}
	req.Key.Complexity = Low
	r = resolve(t, l, req)
	if r.Selection == nil || r.Selection.Rung.Effort != "high" {
		t.Fatal("whole-flow must select high-complexity choices")
	}
}

func TestScopeContextAndExactGrant(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	k := Key{ProjectLead, None, ComplexityNone}
	req := request(l, k)
	bad := groupScope("project", k, l.Seed(k))
	bad.ID = "unrelated"
	req.Scopes = []Scope{bad}
	if _, err := l.Resolve(req); err == nil {
		t.Fatal("unrelated scope accepted")
	}
	req.Scopes = nil
	choice := l.Seed(k).Rungs[0]
	req.ExactChoice = &choice
	req.GrantID = "validated-grant"
	req.Inventory[0].Blocked = true
	r := resolve(t, l, req)
	if r.Selection != nil || len(r.Fallbacks) != 0 {
		t.Fatal("exact grant must not fall through")
	}
	req.GrantID = ""
	if _, err := l.Resolve(req); err == nil {
		t.Fatal("unreferenced exact selection accepted")
	}
}

func TestSharedTestOverrideRetainsActualArea(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{TestWriter, "infra", Low}
	req := request(l, key)
	req.BuilderModel = "claude-sonnet-5-5"
	ladder := l.Seed(key)
	ladder.Rungs = ladder.Rungs[2:3]
	req.Scopes = []Scope{workScope("project", Key{TestWriter, Any, Low}, ladder)}
	r := resolve(t, l, req)
	if r.Selection.Source.Kind != "project" || r.Key.Area != "infra" || r.Selection.Source.WorkOverride.Area != Any {
		t.Fatal("shared test override did not preserve subject classification")
	}
}

func TestWholeFlowSelectsHighClassificationAndUnknownVendorFails(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{Reviewer, "backend", Low})
	req.ReviewedSubjectID = "subject"
	req.AuthorVendors = []string{"anthropic"}
	req.WholeFlow = true
	req.AdditionalReviewerVendors = []string{"xai"}
	r := resolve(t, l, req)
	if r.Selection == nil || r.Key.Complexity != High || r.Selection.Rung.Effort != "high" {
		t.Fatal("whole-flow review must derive high classification")
	}
	req.WholeFlow = false
	req.AuthorVendors = []string{"unknown-provider"}
	r = resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "unknown_identity") {
		t.Fatal("unknown author provider cannot prove cross-vendor coverage")
	}
}

func TestEmptyLevelsAndLowerScopeHardRules(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{Builder, "backend", Low}
	req := request(l, key)
	small := l.Seed(Key{GitMessages, None, ComplexityNone})
	req.Scopes = []Scope{workScope("project", key, Ladder{}), workScope("repository", key, small), workScope("service", key, Ladder{})}
	req.Inventory = nil
	r := resolve(t, l, req)
	if r.Selection != nil || r.Failure != "no_eligible_rung" || len(r.Fallbacks) != 3 || !hasReason(r, "missing_capability") {
		t.Fatal("lower-level rungs must retain all hard checks")
	}
	l.GroupDefaults = nil
	req.Scopes = []Scope{workScope("project", key, Ladder{}), workScope("repository", key, Ladder{}), workScope("service", key, Ladder{})}
	r = resolve(t, l, req)
	if r.Failure != "no_configured_rungs" || len(r.Fallbacks) != 3 {
		t.Fatal("all empty levels must have a distinct terminal reason")
	}
	for _, fallback := range r.Fallbacks {
		if fallback.Replacement != nil {
			t.Fatal("refusal invented a running replacement")
		}
	}
}

func TestRepositoryGroupMasksServiceWorkAndUnavailableFallsBack(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{ProjectLead, None, ComplexityNone}
	seed := l.Seed(key)
	a := Ladder{Rungs: []Rung{seed.Rungs[0]}}
	b := Ladder{Rungs: []Rung{seed.Rungs[2]}}
	req := request(l, key)
	service := workScope("service", key, a)
	req.Scopes = []Scope{service, groupScope("repository", key, b)}
	r := resolve(t, l, req)
	if r.Selection.Source.Kind != "repository" || r.Selection.Rung.Harness != "codex" {
		t.Fatal("repository group must mask service work")
	}
	req.Inventory[1].Blocked = true
	r = resolve(t, l, req)
	if r.Selection.Source.Kind != "service" || len(r.Fallbacks) != 1 || r.Fallbacks[0].Source.Kind != "repository" {
		t.Fatal("unavailable repository must fall to saved service work")
	}
	if req.Scopes[0].Work[0].Ladder.Rungs[0].Harness != "claude" {
		t.Fatal("masked service setting changed")
	}
}

func TestIndependentWorkflowSeatsAndCursorMode(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	for area, requirement := range map[Area]string{"debugging": "two_independent_vendor_investigations", "planning": "independent_sol_high_plan_review"} {
		req := request(l, Key{Builder, area, High})
		r := resolve(t, l, req)
		if r.Selection == nil || len(r.Requirements) != 1 || r.Requirements[0] != requirement {
			t.Fatal("single seat lost independent workflow requirement")
		}
	}
	req := request(l, Key{Reviewer, "backend", High})
	req.AuthorVendors = []string{"anthropic"}
	req.ReviewedSubjectID = "subject"
	guide := l.GuideCell("cursor", req.Key)
	req.ExactChoice = guide.Best
	req.GrantID = "validated-cursor-choice"
	r := resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "unsupported_run_mode") {
		t.Fatal("Cursor cannot silently change run mode")
	}
	req.RunMode = "interactive"
	req.Inventory[2].RunMode = "interactive"
	r = resolve(t, l, req)
	if r.Selection == nil {
		t.Fatal("proven standard interactive Cursor should be available for supplementary review")
	}
	req.WholeFlow = true
	r = resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "missing_additional_reviewer") {
		t.Fatal("supplementary Cursor cannot complete whole-flow panel alone")
	}
	req.AdditionalReviewerVendors = []string{"openai"}
	r = resolve(t, l, req)
	if r.Selection == nil {
		t.Fatal("supplementary reviewer with independent gate should work")
	}
}

func TestAllGroupsCanPrefillBeforeAssignmentsExist(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	for _, key := range []Key{{ProjectLead, None, ComplexityNone}, {Builder, "backend", Low}, {TestWriter, Any, Medium}, {Reviewer, Any, High}, {GitMessages, None, ComplexityNone}} {
		ladder, _, err := l.Prefill(request(l, key))
		if err != nil || len(ladder.Rungs) == 0 {
			t.Fatalf("%+v cannot prefill: %v", key, err)
		}
	}
}

func TestFailedPairRetainsTestRefusal(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	build := request(l, Key{Builder, "backend", Low})
	tests := request(l, Key{TestWriter, "backend", Low})
	tests.Inventory = nil
	pair, err := l.ResolvePair(build, tests)
	if err != nil {
		t.Fatal(err)
	}
	if pair.Builder.Selection != nil || pair.Builder.Failure != "no_eligible_rung" || pair.Tests.Failure == "" || len(pair.Tests.Rejections) == 0 {
		t.Fatal("failed pair must explain the test seat refusal")
	}
}

func TestLargeInventoryRetainsEveryRungReason(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{ProjectLead, None, ComplexityNone}
	req := request(l, key)
	first := req.Inventory[0]
	first.Blocked = true
	req.Inventory = nil
	for i := 0; i < 256; i++ {
		p := first
		p.SignInID = fmt.Sprintf("account-%03d", i)
		req.Inventory = append(req.Inventory, p)
	}
	req.Scopes = []Scope{workScope("project", key, l.Seed(key))}
	r := resolve(t, l, req)
	second := false
	for _, reason := range r.Fallbacks[0].Rejections {
		if reason.Rank == 2 {
			second = true
		}
	}
	if !second {
		t.Fatal("repeated placement failures crowded out the next rung reason")
	}
}

func TestShippedResolutionUsesProjectedSeed(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{ProjectLead, None, ComplexityNone}
	req := request(l, key)
	req.Inventory[0].SignedIn = false
	r := resolve(t, l, req)
	if r.Selection == nil || r.Selection.Rank != 1 || r.Selection.Rung.Harness != "codex" {
		t.Fatal("shipped resolution must use the inventory-projected ladder")
	}
}

func TestSettingsProjectionUsesConfiguredRunModes(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{ProjectLead, None, ComplexityNone})
	req.Inventory[0].RunMode = "interactive"
	req.RunMode = ""
	req.UseConfiguredRunModes = true
	seed, _, err := l.Prefill(req)
	if err != nil || len(seed.Rungs) < 2 || seed.Rungs[0].Harness != "claude" {
		t.Fatalf("The settings fill omitted a signed-in configured harness: %v", err)
	}
	result := resolve(t, l, req)
	if result.Selection == nil || result.Selection.Placement.RunMode != "interactive" {
		t.Fatal("The preview changed the selected harness's configured mode")
	}
	req.UseConfiguredRunModes = false
	req.RunMode = "acp"
	result = resolve(t, l, req)
	if result.Selection == nil || result.Selection.Rung.Harness != "codex" {
		t.Fatal("An explicit launch mode was changed as fallback")
	}
}

func TestConfiguredNativeModeCannotSilentlyBecomeACP(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{Kind: ProjectLead, Area: None, Complexity: ComplexityNone})
	req.RunMode = ""
	req.UseConfiguredRunModes = true
	for i := range req.Inventory {
		req.Inventory[i].ConfiguredRunMode = "interactive"
		// No native placements are available on this machine.
		req.Inventory[i].RunMode = "acp"
	}
	result, err := l.Resolve(req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selection != nil {
		t.Fatal("a configured native start silently launched through ACP")
	}
}

func TestBuilderEffortCounterpart(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	build := request(l, Key{Builder, "backend", Medium})
	tests := request(l, Key{TestWriter, "backend", Medium})
	initial, err := l.ResolvePair(build, tests)
	if err != nil || initial.Builder.Selection == nil || initial.Tests.Selection == nil {
		t.Fatal("missing fixture pair")
	}
	builder, writer := initial.Builder.Selection.Rung, initial.Tests.Selection.Rung
	var preferred Rung
	for _, r := range l.Seed(tests.Key).Rungs {
		if r.Canonical == builder.Canonical || r.Canonical == writer.Canonical {
			continue
		}
		if l.ValidateNewLadder(tests, Ladder{Rungs: []Rung{r}}) == nil {
			preferred = r
			break
		}
	}
	if preferred.ID == "" {
		t.Fatal("the fixture needs three independent identities")
	}
	original := []Rung{writer, preferred}
	rule := TestCounterpart{Builder: builder.Canonical, Effort: builder.Effort, TestRungID: preferred.ID}
	assert := func(match TestCounterpart, want string) {
		t.Helper()
		tests.Scopes = []Scope{groupScope("project", tests.Key, Ladder{Rungs: original, TestCounterparts: []TestCounterpart{match}})}
		pair, err := l.ResolvePair(build, tests)
		if err != nil || pair.Tests.Selection == nil || pair.Tests.Selection.Canonical != want {
			t.Fatalf("wrong test counterpart: want %s, got %v, error %v", want, pair.Tests.Selection, err)
		}
		if original[0].ID != writer.ID {
			t.Fatal("mutated the saved order")
		}
	}
	assert(rule, preferred.Canonical)
	other := rule
	other.Effort = "low"
	if builder.Effort == "low" {
		other.Effort = "high"
	}
	assert(other, writer.Canonical)
	for i := range tests.Inventory {
		tests.Inventory[i].Models = slices.DeleteFunc(tests.Inventory[i].Models, func(m AdvertisedModel) bool { return m.Canonical == preferred.Canonical })
	}
	assert(rule, writer.Canonical)
	for _, bad := range []TestCounterpart{
		{Builder: writer.Canonical, Effort: rule.Effort, TestRungID: writer.ID},
		{Builder: rule.Builder, Effort: "invalid", TestRungID: writer.ID},
		{Builder: rule.Builder, Effort: rule.Effort, TestRungID: "unknown"},
	} {
		if ValidateScope(groupScope("service", tests.Key, Ladder{Rungs: original, TestCounterparts: []TestCounterpart{bad}})) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestImportLeadUsesPlanningOrderAndCoordinates(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	lead := Key{ProjectLead, "backend", ComplexityNone}
	planning := Key{Builder, "planning", High}
	req := request(l, lead)
	req.Scopes = []Scope{workScope("service", planning, l.Seed(planning))}
	if normal := resolve(t, l, req); normal.Selection.Source.Kind == "service" {
		t.Fatal("ordinary lead inherited planning settings")
	}
	req.ImportPlanning = true
	result := resolve(t, l, req)
	if result.Selection.Source.Kind != "service" || result.Key != lead || !slices.Equal(requirements(req), []Capability{Coordinates}) {
		t.Fatalf("wrong import lead resolution: %v", result.Selection.Source)
	}
}

func TestHarnessesOfAnImportKeepTheOnesThatNeedASignIn(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{ProjectLead, None, ComplexityNone})
	req.ImportPlanning, req.TargetMachine = true, "machine"
	names := func() []string {
		t.Helper()
		order, err := l.Harnesses(req)
		if err != nil {
			t.Fatal(err)
		}
		return order
	}
	all := names()
	first := resolve(t, l, req).Selection
	if len(all) < 2 || all[0] != first.Rung.Harness {
		t.Fatalf("the order %v does not start with %s", all, first.Rung.Harness)
	}
	at := func(harness string) *Placement {
		return &req.Inventory[slices.IndexFunc(req.Inventory, func(p Placement) bool { return p.Harness == harness })]
	}
	at(all[0]).SignedIn, at(all[0]).Blocked, at(all[0]).Models = false, true, nil
	if got := names(); !slices.Equal(got, all) {
		t.Fatalf("a refused sign-in changed the order from %v to %v", all, got)
	}
	if got := resolve(t, l, req).Selection; got == nil || got.Rung.Harness == all[0] {
		t.Fatalf("the refused harness was selected: %v", got)
	}
	req.TargetHarness = all[0]
	if got := resolve(t, l, req).Selection; got != nil {
		t.Fatalf("the chosen harness is refused and %s started", got.Rung.Harness)
	}
	req.TargetHarness = all[1]
	if got := resolve(t, l, req).Selection; got == nil || got.Rung.Harness != all[1] {
		t.Fatalf("the chosen harness %s did not start: %v", all[1], got)
	}
	req.TargetHarness = ""
	at(all[1]).Models = nil
	if got := names(); slices.Contains(got, all[1]) {
		t.Fatalf("a signed-in harness without a usable model is offered: %v", got)
	}
}

func TestOpenCodeUsesTheSameFallbackOrder(t *testing.T) {
	l := shipped(t)
	for _, key := range []Key{{Builder, "backend", Medium}, {GitMessages, None, ComplexityNone}} {
		req := request(l, key)
		best := resolve(t, l, req).Selection
		if best == nil {
			t.Fatalf("missing fixture model for %v", key)
		}
		missing := Rung{ID: "missing", Harness: "opencode", ModelID: "local-missing/qwen", Canonical: "local-missing/qwen", Effort: "fixed", Tier: "standard"}
		req.Scopes = []Scope{workScope("project", key, Ladder{Rungs: []Rung{missing, best.Rung}})}
		if r := resolve(t, l, req); r.Selection == nil || r.Selection.Rank != 2 || r.Selection.Rung.ID != best.Rung.ID || r.Selection.Source.Kind != "project" || len(r.Rejections) == 0 {
			t.Fatalf("skipped the next configured model for %v: %+v", key, r)
		}
		req.Scopes = []Scope{workScope("project", key, Ladder{Rungs: []Rung{missing}})}
		if r := resolve(t, l, req); r.Selection == nil || r.Selection.Canonical != best.Canonical || len(r.Fallbacks) != 1 {
			t.Fatalf("skipped the broader scope for %v: %+v", key, r)
		}
	}
}

func TestPictureReviewRequiresImageInput(t *testing.T) {
	l := shipped(t)
	req := request(l, Key{Reviewer, Any, Low})
	req.AuthorVendors = []string{"openai"}
	req.ReviewedSubjectID = "subject"
	req.ImageReview = true
	got := resolve(t, l, req)
	if got.Selection == nil || got.Selection.Rung.Harness != "claude" {
		t.Fatalf("missing independent picture reviewer: %v", got)
	}
	for i := range l.HarnessModels {
		l.HarnessModels[i].ImageInput = false
	}
	if got := resolve(t, l, req); got.Selection != nil || !hasReason(got, "missing_capability") {
		t.Fatal("allowed text-only reviewer", got)
	}
}
