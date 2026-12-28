package modeldefaults

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestListValidationRejectsAmbiguityAndUnsafeCandidates(t *testing.T) {
	t.Parallel()
	mutations := map[string]func(*List){
		"duplicate Guide":      func(l *List) { l.Guide = append(l.Guide, l.Guide[0]) },
		"duplicate group slot": func(l *List) { l.GroupDefaults = append(l.GroupDefaults, l.GroupDefaults[0]) },
		"invalid area":         func(l *List) { l.Guide[0].Area = Any },
		"unknown work kind":    func(l *List) { l.Guide[0].Kind = "scout" },
		"missing complexity":   func(l *List) { l.GroupDefaults[1].Complexity = ComplexityNone },
		"duplicate rung": func(l *List) {
			l.GroupDefaults[0].Rungs = append(l.GroupDefaults[0].Rungs, l.GroupDefaults[0].Rungs[0])
		},
		"duplicate choice with new id": func(l *List) {
			r := l.GroupDefaults[0].Rungs[0]
			r.ID = "different"
			l.GroupDefaults[0].Rungs = append(l.GroupDefaults[0].Rungs, r)
		},
		"too many rungs":                 func(l *List) { l.GroupDefaults[0].Rungs = make([]Rung, MaxRungs+1) },
		"dangling model":                 func(l *List) { l.GroupDefaults[0].Rungs[0].ModelID = "unlisted" },
		"dangling evidence":              func(l *List) { l.GroupDefaults[0].Rungs[0].Evidence = []string{"missing"} },
		"fast tier":                      func(l *List) { l.GroupDefaults[0].Rungs[0].Tier = "fast" },
		"ultrafast tier":                 func(l *List) { l.GroupDefaults[0].Rungs[0].Tier = "ultrafast" },
		"extra high effort":              func(l *List) { l.GroupDefaults[0].Rungs[0].Effort = "xhigh" },
		"ambiguous adapter alias":        func(l *List) { l.HarnessModels[1].AdapterAliases = slices.Clone(l.HarnessModels[0].AdapterAliases) },
		"missing alias version":          func(l *List) { l.HarnessModels[0].AdapterAliases[0].AdapterVersion = "" },
		"alias shadows exact identifier": func(l *List) { l.HarnessModels[0].AdapterAliases[0].ModelID = l.HarnessModels[1].ModelID },
		"unknown tag":                    func(l *List) { l.HarnessModels[0].Tags = append(l.HarnessModels[0].Tags, "unrestricted") },
		"unknown source":                 func(l *List) { l.HarnessModels[0].TagSource = "runtime" },
		"missing tag provenance":         func(l *List) { l.HarnessModels[0].PolicyRevision = "" },
		"missing capabilities":           func(l *List) { l.HarnessModels[0].Tags = nil },
		"unknown identity":               func(l *List) { l.Models[0].Vendor = "" },
		"unevaluated winner":             func(l *List) { l.Guide[0].Status = "not_evaluated" },
		"preference in evaluation":       func(l *List) { l.Guide[0].Best.Origin = "owner_preference" },
		"ungraded numeric score":         func(l *List) { n := 9.0; l.Evidence[len(l.Evidence)-1].Grade = &n },
		"duplicate ranking":              func(l *List) { l.Rankings = append(l.Rankings, l.Rankings[0]) },
		"unknown fixed semantics":        func(l *List) { l.HarnessModels[0].Efforts = []string{"fixed"} },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := shipped(t)
			mutate(l)
			if err := l.Validate(); err == nil {
				t.Fatal("invalid list accepted")
			}
		})
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(shippedDocument(t), &fields); err != nil {
		t.Fatal(err)
	}
	schema := fields["schema_version"]
	delete(fields, "schema_version")
	rest, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	doc := `{"schema_version":` + string(schema) + "," + string(rest[1:])
	if _, err := Load([]byte(doc)); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"duplicate": `{"schema_version":` + string(schema) + "," + doc[1:],
		"trailing":  doc + " {}",
		"unknown":   `{"unknown":1,` + doc[1:],
		"schema":    `{"schema_version":99,` + string(rest[1:]),
	} {
		if _, err := Load([]byte(raw)); err == nil {
			t.Errorf("Accepted %s", name)
		}
	}
}

func TestCapabilitiesAreDataAndAllMixedRequirementsApply(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	messages := l.Seed(Key{GitMessages, None, ComplexityNone})
	haiku, luna := messages.Rungs[0], messages.Rungs[1]
	if l.candidate(haiku, []Capability{WritesMessages}) != "" || l.candidate(haiku, []Capability{ReadOnlyScouting}) != "" || l.candidate(haiku, []Capability{WritesCode}) != "missing_capability" || l.candidate(haiku, []Capability{WritesTests}) != "missing_capability" {
		t.Fatal("Haiku permissions differ from the explicit evidence rule")
	}
	if l.candidate(luna, []Capability{WritesTests, WritesMessages, ReadOnlyScouting}) != "" || l.candidate(luna, []Capability{WritesCode}) != "missing_capability" {
		t.Fatal("Luna permissions differ from evidence")
	}
	req := request(l, Key{Builder, "docs-research", Low})
	req.ReadOnly = true
	req.WritesProduction = true
	req.ExactChoice = &haiku
	req.GrantID = "validated"
	r := resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "missing_capability") {
		t.Fatal("research label bypassed production boundary")
	}
	req.WritesProduction = false
	r = resolve(t, l, req)
	if r.Selection == nil {
		t.Fatal("read-only scouting permission should be usable")
	}
	req.Required = []Capability{WritesMessages, Coordinates}
	r = resolve(t, l, req)
	if r.Selection != nil {
		t.Fatal("mixed assignment must require every tag")
	}
}

func TestApprovedUnfamiliarProfileAndRuntimeCannotGrantTags(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	p := Profile{ID: "approved-profile", Revision: 4, Approved: true, GovernsHarness: "new-harness", Models: []Model{{Canonical: "tiny-new-model", Vendor: "new-provider"}}, HarnessModels: []HarnessModel{{Harness: "new-harness", ModelID: "tiny", Canonical: "tiny-new-model", Efforts: []string{"fixed"}, FixedSemantics: "medium", Tiers: []string{"standard"}, Tags: []Capability{WritesMessages}, PolicyRevision: "profile-4"}}}
	updated, err := l.WithProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{GitMessages, None, ComplexityNone}
	req := request(updated, key)
	rung := Rung{ID: "user-choice", Harness: "new-harness", ModelID: "tiny", Canonical: "tiny-new-model", Effort: "fixed", Tier: "standard", Origin: "user_edit"}
	req.Scopes = []Scope{workScope("project", key, Ladder{Rungs: []Rung{rung}})}
	req.Inventory = append(req.Inventory, Placement{MachineID: "machine", SignInID: "local-account", CredentialRevision: 1, Harness: "new-harness", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []AdvertisedModel{{ModelID: "tiny", Canonical: "tiny-new-model", Efforts: []string{"fixed"}, FixedSemantics: "medium", Tiers: []string{"standard"}}}})
	r := resolve(t, updated, req)
	if r.Selection == nil || r.Selection.ProfileID != p.ID || r.Selection.ProfileRevision != 4 || r.Selection.Source.Kind != "project" {
		t.Fatal("approved unfamiliar small model must work and retain profile revision")
	}
	if updated.GuideCell("new-harness", key) != nil {
		t.Fatal("profile permissions are not evaluation results")
	}
	req.Key = Key{Builder, "backend", Low}
	req.Scopes = []Scope{workScope("project", req.Key, Ladder{Rungs: []Rung{rung}})}
	r = resolve(t, updated, req)
	if !hasReason(r, "missing_capability") || r.Selection != nil && r.Selection.Rung.Harness == "new-harness" {
		t.Fatal("inventory widened profile permissions")
	}
	p.Approved = false
	if _, err := l.WithProfile(p); err == nil {
		t.Fatal("unapproved profile accepted")
	}
	p.Approved = true
	p.HarnessModels[0].Tags = []Capability{"unknown"}
	if _, err := l.WithProfile(p); err == nil {
		t.Fatal("unknown tag accepted")
	}
}

func TestReviewUnapprovedProfileDraftCannotWidenApprovedCapabilities(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	p := Profile{
		ID: "approved-profile", Revision: 4, Approved: true, GovernsHarness: "new-harness",
		Models: []Model{{Canonical: "tiny-new-model", Vendor: "new-provider"}},
		HarnessModels: []HarnessModel{{
			Harness: "new-harness", ModelID: "tiny", Canonical: "tiny-new-model",
			Efforts: []string{"medium"}, Tiers: []string{"standard"},
			Tags: []Capability{WritesMessages}, PolicyRevision: "profile-4",
		}},
	}
	approved, err := l.WithProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	rung := Rung{ID: "custom-builder", Harness: "new-harness", ModelID: "tiny", Canonical: "tiny-new-model", Effort: "medium", Tier: "standard"}
	req := request(approved, Key{Builder, "backend", Low})
	req.WritesProduction = true
	req.Scopes = []Scope{workScope("project", req.Key, Ladder{Rungs: []Rung{rung}})}
	req.Inventory = append(req.Inventory, Placement{
		MachineID: "machine", SignInID: "local-account", CredentialRevision: 1,
		Harness: "new-harness", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
		Models: []AdvertisedModel{{ModelID: "tiny", Canonical: "tiny-new-model", Efforts: []string{"medium"}, Tiers: []string{"standard"}}},
	})
	// Editing the next draft must require a fresh approval before permissions change.
	p.Approved = false
	p.Revision++
	p.HarnessModels[0].Tags[0] = WritesCode
	result := resolve(t, approved, req)
	if result.Selection == nil || result.Selection.Rung.Harness == "new-harness" || !hasReason(result, "missing_capability") {
		t.Fatalf("unapproved draft widened the approved production permissions: %+v", result)
	}
	h, _ := approved.metadata(rung)
	if h.ProfileRevision != 4 || !slices.Equal(h.Tags, []Capability{WritesMessages}) {
		t.Fatalf("approved policy changed without a new revision: %+v", h)
	}
}

func TestApprovedProfileDetachesRetainedAndNewMetadata(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	l.Models[0].Aliases = []string{"retained-alias"}
	p := Profile{
		ID: "approved-profile", Revision: 4, Approved: true, GovernsHarness: "new-harness",
		Models: []Model{{Canonical: "tiny-new-model", Vendor: "new-provider", Aliases: []string{"new-alias"}}},
		HarnessModels: []HarnessModel{{
			Harness: "new-harness", ModelID: "tiny", Canonical: "tiny-new-model",
			Efforts: []string{"medium"}, Tiers: []string{"standard"},
			Tags: []Capability{WritesMessages}, PolicyRevision: "profile-4",
		}},
	}
	approved, err := l.WithProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(approved)
	if err != nil {
		t.Fatal(err)
	}
	for _, metadata := range [][]HarnessModel{l.HarnessModels, p.HarnessModels} {
		for i := range metadata {
			metadata[i].Tags[0] = WritesCode
			metadata[i].Efforts[0] = "low"
			metadata[i].Tiers[0] = "fast"
		}
	}
	l.Models[0].Aliases[0] = "changed-retained-alias"
	p.Models[0].Aliases[0] = "changed-new-alias"
	after, err := json.Marshal(approved)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("editing caller-owned metadata changed the approved policy")
	}
	if approved.canonical("retained-alias") != l.Models[0].Canonical || approved.canonical("new-alias") != "tiny-new-model" || approved.canonical("changed-retained-alias") != "" || approved.canonical("changed-new-alias") != "" {
		t.Error("editing caller-owned aliases changed approved identity mappings")
	}
}

func TestAliasSeparationAndEncodedEffort(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	// Explicit approved aliases preserve one canonical model across harnesses.
	sol := l.Models[3]
	sol.Aliases = []string{"verified-sol"}
	l.Models[3] = sol
	h := l.HarnessModels[3]
	h.Harness = "reseller"
	h.ModelID = "verified-sol"
	h.Canonical = sol.Canonical
	h.TagSource = "shipped"
	l.HarnessModels = append(l.HarnessModels, h)
	req := request(l, Key{TestWriter, "backend", Low})
	req.BuilderModel = "verified-sol"
	seed := l.Seed(req.Key)
	alias := seed.Rungs[2]
	alias.ID = "alias-rung"
	alias.Harness = "reseller"
	alias.ModelID = "verified-sol"
	req.Scopes = []Scope{workScope("project", req.Key, Ladder{Rungs: []Rung{alias}})}
	r := resolve(t, l, req)
	if !hasReason(r, "pair_constraint") {
		t.Fatal("same canonical model through another harness was not rejected")
	}
	req.BuilderModel = "unknown-model"
	r = resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "unknown_identity") {
		t.Fatal("unknown builder cannot establish separation")
	}
	cursor := l.HarnessModels[len(l.HarnessModels)-3]
	if cursor.Harness != "cursor" {
		t.Fatal("bad fixture")
	}
	r1 := Rung{ID: "cursor", Harness: "cursor", ModelID: cursor.ModelID, Canonical: cursor.Canonical, Effort: "medium", Tier: "standard"}
	if l.candidate(r1, []Capability{Reviews}) != "invalid_effort" {
		t.Fatal("slug effort mismatch accepted")
	}
}

func TestCapabilityWithdrawalAndListUpdatesDoNotRewriteScopes(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{Builder, "backend", Medium}
	saved := groupScope("project", key, l.Seed(key))
	before, _ := json.Marshal(saved)
	// Preserve saved concrete identities across a release while current metadata removes a permission.
	l.ListVersion = "next-release"
	for i, h := range l.HarnessModels {
		if h.Harness == "codex" {
			l.HarnessModels[i].Tags = slices.DeleteFunc(slices.Clone(h.Tags), func(c Capability) bool { return c == WritesCode })
		}
	}
	req := request(l, key)
	req.Scopes = []Scope{saved}
	r := resolve(t, l, req)
	if r.Selection.Rung.Harness != "claude" || !hasReason(r, "missing_capability") {
		t.Fatal("withdrawn capability stayed launchable")
	}
	after, _ := json.Marshal(saved)
	if string(before) != string(after) {
		t.Fatal("list update rewrote saved choices")
	}
}

func TestFastVariantsNeverGainRoutinePermission(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"normal-fast", "FAST_model", "model-ultrafast", "model-turbo"} {
		l := shipped(t)
		h := l.HarnessModels[0]
		h.ModelID = id
		l.HarnessModels = append(l.HarnessModels, h)
		r := Rung{ID: "fast", Harness: h.Harness, ModelID: id, Canonical: h.Canonical, Effort: "medium", Tier: "standard"}
		if reason := l.candidate(r, []Capability{WritesCode}); reason != "nonstandard_tier" {
			t.Fatalf("%s: %s", id, reason)
		}
	}
}

func TestInitialBuilderMapping(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	table := []struct {
		area                                                 Area
		claudeModels, claudeEfforts, codexEfforts, preferred string
	}{
		{"contracts", "sonnet sonnet opus", "medium high high", "medium high high", "claude codex claude"},
		{"backend", "sonnet sonnet opus", "medium high high", "medium high high", "codex codex codex"},
		{"migrations", "sonnet sonnet opus", "medium high high", "medium high high", "claude codex claude"},
		{"mobile-ui", "sonnet sonnet opus", "medium high high", "medium high high", "claude claude claude"},
		{"native-ios", "sonnet opus opus", "medium high high", "medium high high", "codex codex claude"},
		{"debugging", "sonnet opus opus", "high high high", "high high high", "codex claude claude"},
		{"infra", "sonnet sonnet opus", "medium high high", "medium high high", "codex codex codex"},
		{"planning", "opus opus opus", "medium high high", "medium high high", "codex claude claude"},
		{"docs-research", "sonnet sonnet opus", "medium high high", "medium high high", "claude claude claude"},
	}
	for _, row := range table {
		for i, c := range []Complexity{Low, Medium, High} {
			key := Key{Builder, row.area, c}
			cc := l.GuideCell("claude", key)
			cx := l.GuideCell("codex", key)
			expected := "claude-" + strings.Fields(row.claudeModels)[i] + "-5-5"
			if cc.Best.ModelID != expected || cc.Best.Effort != strings.Fields(row.claudeEfforts)[i] || cx.Best.ModelID != "gpt-6.1-sol" || cx.Best.Effort != strings.Fields(row.codexEfforts)[i] {
				t.Fatalf("wrong Guide mapping for %+v", key)
			}
			seed := l.Seed(key)
			if seed.Rungs[0].Harness != strings.Fields(row.preferred)[i] || len(seed.Rungs) != 3 {
				t.Fatalf("wrong ranked seed for %+v", key)
			}
			if row.area == "contracts" || row.area == "migrations" {
				for _, r := range seed.Rungs {
					if !r.Provisional {
						t.Fatal("unmapped source provisional marks lost")
					}
				}
			}
			if row.area == "mobile-ui" && !seed.Rungs[0].Provisional {
				t.Fatal("provisional website mapping lost")
			}
			for _, h := range []string{"cursor", "antigravity"} {
				if l.GuideCell(h, key).Best != nil {
					t.Fatal("unevaluated builder received an invented winner")
				}
			}
		}
	}
}

func TestReleaseRequiresCompleteConsistentEvidenceAndMembership(t *testing.T) {
	t.Parallel()
	mutations := map[string]func(*List){
		"empty release":                func(l *List) { l.Guide = nil; l.Rankings = nil; l.GroupDefaults = nil },
		"missing ranking":              func(l *List) { l.Rankings = l.Rankings[1:] },
		"missing group":                func(l *List) { l.GroupDefaults = l.GroupDefaults[1:] },
		"invalid group member":         func(l *List) { l.GroupDefaults[0].Members = []Kind{Builder} },
		"Guide evidence reference":     func(l *List) { l.Guide[0].Evidence = []string{"missing"} },
		"Guide not present in ranking": func(l *List) { l.Guide[0].Best.Effort = "medium" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := shipped(t)
			mutate(l)
			if err := l.Validate(); err == nil {
				t.Fatal("inconsistent release accepted")
			}
		})
	}
}

func TestNewLadderNeedsPositiveInventoryWhileSavedChoiceSurvives(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	key := Key{ProjectLead, None, ComplexityNone}
	req := request(l, key)
	seed := l.Seed(key)
	if err := l.ValidateNewLadder(req, seed); err != nil {
		t.Fatal(err)
	}
	req.Inventory[0].Models = nil
	if err := l.ValidateNewLadder(req, seed); err == nil {
		t.Fatal("new unadvertised rung accepted")
	}
	req.Scopes = []Scope{workScope("project", key, seed)}
	r := resolve(t, l, req)
	if r.Selection.Rung.Harness != "codex" || len(req.Scopes[0].Work[0].Ladder.Rungs) != 3 {
		t.Fatal("saved unavailable rung should survive and use its next rung")
	}
}

func TestEncodedEffortRequiresPositiveNormalizedReport(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	req := request(l, Key{Reviewer, "backend", High})
	req.AuthorVendors = []string{"anthropic"}
	req.ReviewedSubjectID = "subject"
	req.RunMode = "interactive"
	req.ExactChoice = l.GuideCell("cursor", req.Key).Best
	req.GrantID = "validated"
	req.Inventory[2].RunMode = "interactive"
	for i := range req.Inventory[2].Models {
		req.Inventory[2].Models[i].NormalizedEffort = ""
	}
	r := resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "invalid_effort") {
		t.Fatal("unknown normalized slug effort accepted")
	}
}

func TestNonBuilderGuideMappingDoesNotInventEvidence(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	for _, kind := range []Kind{RepositoryAgent, ProjectLead, TeamLead} {
		key := Key{kind, None, ComplexityNone}
		claude := l.GuideCell("claude", key)
		effort := "high"
		if kind == TeamLead {
			effort = "medium"
		}
		if claude.Best.ModelID != "claude-opus-5-5" || claude.Best.Effort != effort {
			t.Fatal("lead Guide mapping changed")
		}
		codex := l.GuideCell("codex", key)
		if kind == TeamLead {
			if codex.Best != nil {
				t.Fatal("owner lead inheritance became evaluated Codex team-lead evidence")
			}
		} else if codex.Best == nil || codex.Best.Effort != "medium" {
			t.Fatal("Codex evaluated lead mapping changed")
		}
	}
	for _, kind := range []Kind{TestWriter, Reviewer} {
		for _, c := range []Complexity{Low, Medium, High} {
			key := Key{kind, Any, c}
			claude := l.GuideCell("claude", key)
			codex := l.GuideCell("codex", key)
			effort := "high"
			model := "claude-sonnet-5-5"
			if c == Low {
				effort = "medium"
			}
			if c == High {
				model = "claude-opus-5-5"
			}
			if claude.Best.ModelID != model || claude.Best.Effort != effort || codex.Best.ModelID != "gpt-6.1-sol" || codex.Best.Effort != effort {
				t.Fatal("test or review Guide mapping changed")
			}
			if l.GuideCell("antigravity", key).Best != nil {
				t.Fatal("unevaluated Antigravity work got a winner")
			}
			cursor := l.GuideCell("cursor", key)
			if kind == Reviewer && c == High {
				if cursor.Best == nil || cursor.Best.ModelID != "grok-4.7-high" {
					t.Fatal("missing supplementary reviewer")
				}
			} else if cursor.Best != nil {
				t.Fatal("ungraded Cursor classification got an invented default")
			}
		}
	}
}
