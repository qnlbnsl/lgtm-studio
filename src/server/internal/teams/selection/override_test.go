package selection

import (
	"reflect"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestRegistryOverridesReplaceWholeRows(t *testing.T) {
	t.Parallel()
	key := RowKey{Harness: "claude", Role: "builder", Complexity: "medium"}
	row := func(model string) *webv1.ModelRow {
		return &webv1.ModelRow{Harness: key.Harness, Role: key.Role, Complexity: key.Complexity,
			Choices: []*webv1.ModelChoice{{ModelId: model}, {ModelId: "second", EffortId: "high"}}}
	}
	global, project, proposal := row("global"), row("project"), row("pending")
	proposal.Proposed = true
	base := Shipped()
	got := base.WithOverrides([]*webv1.ModelRow{global}, []*webv1.ModelRow{project, proposal})
	choices := func(r *Registry) []Choice {
		return r.Choices(key.Harness, key.Role, linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM)
	}
	if want := []Choice{{Model: "project"}, {Model: "second", Effort: "high"}}; !reflect.DeepEqual(choices(got), want) {
		t.Fatalf("The effective project row is %v, want %v.", choices(got), want)
	}
	if choices(base)[0].Model == "project" || choices(base)[0].Model == "global" {
		t.Fatal("An override changed the shipped registry.")
	}
	if reset := base.WithOverrides([]*webv1.ModelRow{global}); choices(reset)[0].Model != "global" {
		t.Fatalf("Resetting the project row returned %v.", choices(reset))
	}
}

func TestResolveStartDefaults(t *testing.T) {
	t.Parallel()
	supports := func(model, effort string) bool {
		return (model == "" || model == "registry" || model == "account" || model == "harness") &&
			(effort == "" || effort == "low" || effort == "high" && model != "registry")
	}
	defaults := Choice{Model: "harness", Effort: "high"}
	for _, tt := range []struct {
		input         Candidate
		signIn        string
		model, effort string
	}{
		{Candidate{Model: "registry", Effort: "low"}, "account", "registry", "low"},
		{Candidate{Model: "registry"}, "account", "registry", ""},
		{Candidate{}, "account", "account", "high"},
		{Candidate{Effort: "low"}, "unknown", "harness", "low"},
	} {
		got := ResolveStartDefaults(tt.input, tt.signIn, defaults, supports)
		if got.Model != tt.model || got.Effort != tt.effort {
			t.Errorf("Resolving %+v with sign-in %q got %+v, want %q and %q.", tt.input, tt.signIn, got, tt.model, tt.effort)
		}
	}
}
