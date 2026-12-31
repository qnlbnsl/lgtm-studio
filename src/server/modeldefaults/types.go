// Package modeldefaults loads approved model metadata and resolves ordered policy ladders.
// It performs no storage, network, authentication, or process operations. Callers supply
// authoritative scope relationships, approved profiles, and a consistent inventory snapshot.
package modeldefaults

import "slices"

type Kind string
type Area string
type Complexity string
type Group string
type Capability string

const (
	RepositoryAgent  Kind       = "repository_agent"
	ProjectLead      Kind       = "project_lead"
	TeamLead         Kind       = "team_lead"
	Builder          Kind       = "builder"
	TestWriter       Kind       = "test_writer"
	Reviewer         Kind       = "reviewer"
	GitMessages      Kind       = "git_messages"
	None             Area       = "none"
	Any              Area       = "any"
	ComplexityNone   Complexity = "none"
	Low              Complexity = "low"
	Medium           Complexity = "medium"
	High             Complexity = "high"
	Leads            Group      = "leads"
	Builders         Group      = "builders"
	TestWriters      Group      = "test_writers"
	Reviewers        Group      = "reviewers"
	SmallJobs        Group      = "small_jobs"
	WritesCode       Capability = "writes_code"
	WritesTests      Capability = "writes_tests"
	WritesMessages   Capability = "writes_messages"
	ReadOnlyScouting Capability = "read_only_scouting"
	Coordinates      Capability = "coordinates"
	Reviews          Capability = "reviews"
	MaxRungs                    = 32
)

var areas = []Area{"contracts", "backend", "migrations", "mobile-ui", "native-ios", "debugging", "infra", "planning", "docs-research"}
var capabilities = []Capability{WritesCode, WritesTests, WritesMessages, ReadOnlyScouting, Coordinates, Reviews}

type Key struct {
	Kind       Kind       `json:"work_kind"`
	Area       Area       `json:"work_area"`
	Complexity Complexity `json:"complexity"`
}

func (k Key) Group() Group {
	switch k.Kind {
	case RepositoryAgent, ProjectLead, TeamLead:
		return Leads
	case Builder:
		return Builders
	case TestWriter:
		return TestWriters
	case Reviewer:
		return Reviewers
	case GitMessages:
		return SmallJobs
	}
	return ""
}

// Keys enumerates the 64 default keys. Assignment resolutions retain actual subject areas.
func Keys() []Key {
	var keys []Key
	for _, kind := range []Kind{RepositoryAgent, ProjectLead, TeamLead} {
		keys = append(keys, Key{kind, None, ComplexityNone})
		for _, area := range areas {
			keys = append(keys, Key{kind, area, ComplexityNone})
		}
	}
	for _, area := range areas {
		for _, c := range []Complexity{Low, Medium, High} {
			keys = append(keys, Key{Builder, area, c})
		}
	}
	for _, kind := range []Kind{TestWriter, Reviewer} {
		for _, c := range []Complexity{Low, Medium, High} {
			keys = append(keys, Key{kind, Any, c})
		}
	}
	return append(keys, Key{GitMessages, None, ComplexityNone})
}

func defaultKey(k Key) Key {
	if k.Kind == TestWriter || k.Kind == Reviewer {
		k.Area = Any
	}
	return k
}

type Model struct {
	Canonical string   `json:"canonical_model"`
	Vendor    string   `json:"vendor"`
	Aliases   []string `json:"verified_aliases,omitempty"`
}

// AdapterAlias is a verified launch option for exactly one adapter release.
type AdapterAlias struct {
	AdapterVersion string `json:"adapter_version"`
	ModelID        string `json:"model_id"`
}

type HarnessModel struct {
	// ImageInput is audited for the harness and model together. A discovered
	// model does not acquire it from a runtime advertisement.
	ImageInput                     bool           `json:"image_input,omitempty"`
	AdapterAliases                 []AdapterAlias `json:"adapter_aliases,omitempty"`
	Harness                        string         `json:"harness"`
	ModelID                        string         `json:"model_id"`
	Canonical                      string         `json:"canonical_model"`
	Efforts                        []string       `json:"efforts"`
	Tiers                          []string       `json:"launch_tiers"`
	Tags                           []Capability   `json:"capability_tags"`
	TagSource                      string         `json:"tag_source"`
	PolicyRevision                 string         `json:"policy_revision"`
	ProfileID                      string         `json:"profile_id,omitempty"`
	ProfileRevision                uint64         `json:"profile_revision,omitempty"`
	EncodedEffort                  string         `json:"encoded_effort,omitempty"`
	FixedSemantics                 string         `json:"fixed_effort_semantics,omitempty"`
	RequiresInteractive            bool           `json:"requires_interactive,omitempty"`
	SupplementaryOnly              bool           `json:"supplementary_only,omitempty"`
	NeedsIndependentVendorReviewer bool           `json:"needs_independent_vendor_reviewer,omitempty"`
}

type Rung struct {
	ID          string   `json:"rung_id"`
	Harness     string   `json:"harness"`
	ModelID     string   `json:"model_id"`
	Canonical   string   `json:"canonical_model"`
	Effort      string   `json:"effort_id"`
	Tier        string   `json:"launch_tier"`
	Evidence    []string `json:"evidence_ids"`
	Origin      string   `json:"origin"`
	Provisional bool     `json:"provisional,omitempty"`
}

// A counterpart changes the preferred test writer only for this exact
// verified builder. It never adds a choice to the approved order.
type TestCounterpart struct {
	Builder    string `json:"builder_canonical_model"`
	Effort     string `json:"builder_effort_id"`
	TestRungID string `json:"test_rung_id"`
}
type Ladder struct {
	TestCounterparts []TestCounterpart `json:"test_counterparts,omitempty"`
	Rungs            []Rung            `json:"rungs"`
	Revision         uint64            `json:"revision,omitempty"`
	Origin           string            `json:"origin,omitempty"`
	ListVersion      string            `json:"source_list_version,omitempty"`
	SnapshotID       string            `json:"sign_in_snapshot_id,omitempty"`
	Author           string            `json:"author_user_id,omitempty"`
	SavedAt          string            `json:"saved_at,omitempty"`
}

type Slot struct {
	Group      Group      `json:"group"`
	Area       Area       `json:"work_area"`
	Complexity Complexity `json:"complexity"`
	Ladder
	Members []Kind `json:"members,omitempty"`
}

type WorkOverride struct {
	Key    Key    `json:"key"`
	Ladder Ladder `json:"ladder"`
}

type Scope struct {
	Kind     string         `json:"kind"`
	ID       string         `json:"id"`
	Revision uint64         `json:"revision"`
	Groups   []Slot         `json:"group_slots"`
	Work     []WorkOverride `json:"work_overrides"`
}

type Evidence struct {
	ID          string   `json:"id"`
	Date        string   `json:"date"`
	Conclusion  string   `json:"conclusion"`
	Limitations string   `json:"limitations"`
	Requested   *Rung    `json:"requested,omitempty"`
	Observed    *Rung    `json:"observed,omitempty"`
	Grade       *float64 `json:"grade,omitempty"`
	Status      string   `json:"status"`
}

type GuideCell struct {
	Harness string `json:"harness"`
	Key
	Status     string   `json:"status"`
	Best       *Rung    `json:"best"`
	Evidence   []string `json:"evidence_ids"`
	Limitation string   `json:"limitation"`
}

type Ranking struct {
	Key
	Candidates   []Rung   `json:"candidates"`
	Requirements []string `json:"requirements,omitempty"`
}

type Preference struct {
	Group  Group  `json:"group"`
	Date   string `json:"date"`
	Reason string `json:"reason"`
	Rungs  []Rung `json:"rungs"`
}

type List struct {
	SchemaVersion    int            `json:"schema_version"`
	ListVersion      string         `json:"list_version"`
	EvaluatedThrough string         `json:"evaluated_through"`
	Evidence         []Evidence     `json:"evidence"`
	Models           []Model        `json:"models"`
	HarnessModels    []HarnessModel `json:"harness_models"`
	Guide            []GuideCell    `json:"guide"`
	Rankings         []Ranking      `json:"rankings"`
	GroupDefaults    []Slot         `json:"group_defaults"`
	Preferences      []Preference   `json:"owner_preferences"`
}

func (l *List) GuideCell(harness string, key Key) *GuideCell {
	for _, c := range l.Guide {
		if c.Harness == harness && c.Key == defaultKey(key) {
			c.Best = cloneRung(c.Best)
			c.Evidence = slices.Clone(c.Evidence)
			return &c
		}
	}
	return nil
}
func cloneRung(r *Rung) *Rung {
	if r == nil {
		return nil
	}
	copy := *r
	copy.Evidence = slices.Clone(r.Evidence)
	return &copy
}
func cloneLadder(l Ladder) Ladder {
	l.Rungs = slices.Clone(l.Rungs)
	l.TestCounterparts = slices.Clone(l.TestCounterparts)
	for i := range l.Rungs {
		l.Rungs[i].Evidence = slices.Clone(l.Rungs[i].Evidence)
	}
	return l
}

func slotKey(k Key) Slot {
	s := Slot{Group: k.Group(), Area: k.Area, Complexity: k.Complexity}
	if s.Group == Leads || s.Group == TestWriters || s.Group == Reviewers {
		s.Area = Any
	}
	return s
}
func sameSlot(a, b Slot) bool {
	return a.Group == b.Group && a.Area == b.Area && a.Complexity == b.Complexity
}

// Seed returns a detached shipped ladder; it never changes saved scope records.
func (l *List) Seed(key Key) Ladder {
	wanted := slotKey(key)
	for _, slot := range l.GroupDefaults {
		if sameSlot(slot, wanted) {
			return cloneLadder(slot.Ladder)
		}
	}
	return Ladder{}
}

// WithGroup returns a new scope. Exact work overrides, even identical ones, remain explicit.
func WithGroup(scope Scope, slot Slot) Scope {
	scope.Groups = slices.Clone(scope.Groups)
	slot.Ladder = cloneLadder(slot.Ladder)
	for i, s := range scope.Groups {
		if sameSlot(s, slot) {
			scope.Groups[i] = slot
			return scope
		}
	}
	scope.Groups = append(scope.Groups, slot)
	return scope
}

// WithoutWork removes only this exact local override, resuming inheritance.
func WithoutWork(scope Scope, key Key) Scope {
	key = defaultKey(key)
	scope.Work = slices.DeleteFunc(slices.Clone(scope.Work), func(w WorkOverride) bool { return w.Key == key })
	return scope
}
