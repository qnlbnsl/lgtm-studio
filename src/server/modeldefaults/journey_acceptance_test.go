package modeldefaults

import (
	"slices"
	"testing"
)

// Scope fallback must retain identity rules, as well as the capability checks
// covered by TestEmptyLevelsAndLowerScopeHardRules.
func TestScopeFallbackRetainsPairAndReviewIdentityRules(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{TestWriter, Reviewer} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			l := shipped(t)
			k := Key{kind, "backend", Low}
			req := request(l, k)
			seed := l.Seed(k)
			if kind == TestWriter {
				req.BuilderModel = seed.Rungs[0].Canonical
			} else {
				req.AuthorVendors = []string{"anthropic"}
				req.ReviewedSubjectID = "subject"
			}
			req.Scopes = []Scope{workScope("project", k, Ladder{}), workScope("repository", k, Ladder{Rungs: []Rung{seed.Rungs[0]}})}
			r := resolve(t, l, req)
			if r.Selection == nil || r.Selection.Source.Kind != "shipped" || len(r.Fallbacks) != 2 {
				t.Fatalf("A lower scope weakened the identity rule: %+v", r)
			}
			if kind == TestWriter && r.Selection.Canonical == req.BuilderModel {
				t.Fatal("Fallback reused the builder's canonical model")
			}
			if kind == Reviewer && slices.Contains(req.AuthorVendors, r.Selection.Vendor) {
				t.Fatal("Fallback selected an author provider")
			}
			// An unusable exact override cannot borrow the same scope's eligible group.
			group := slotKey(k)
			group.Ladder = Ladder{Rungs: []Rung{r.Selection.Rung}}
			req.Scopes[1].Groups = []Slot{group}
			r = resolve(t, l, req)
			if r.Selection == nil || r.Selection.Source.Kind != "shipped" || len(r.Fallbacks) != 2 {
				t.Fatal("An identity refusal fell through to the same scope's group")
			}
		})
	}
}

func TestPlacementTieBreakAndMachineConstraintSurviveFallback(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	k := Key{ProjectLead, None, ComplexityNone}
	req := request(l, k)
	first := req.Inventory[0]
	first.MachineID, first.SignInID = "a-machine", "b-account"
	second := first
	second.SignInID = "a-account"
	remote := first
	remote.MachineID, remote.SignInID = "b-machine", "a-account"
	req.Scopes = []Scope{workScope("project", k, Ladder{})}
	for _, placements := range [][]Placement{{remote, first, second}, {second, remote, first}, {first, second, remote}} {
		req.Inventory = placements
		r := resolve(t, l, req)
		if r.Selection == nil || r.Selection.Placement.MachineID != "a-machine" || r.Selection.Placement.SignInID != "a-account" {
			t.Fatalf("Input order changed the placement: %+v", r.Selection)
		}
	}
	first.QuotaExhausted, second.QuotaExhausted = true, true
	req.Inventory = []Placement{first, second, remote}
	req.TargetMachine = "a-machine"
	r := resolve(t, l, req)
	if r.Selection != nil || !hasReason(r, "quota_exhausted") {
		t.Fatal("A fallback escaped the explicit machine constraint")
	}
	req.TargetMachine = ""
	r = resolve(t, l, req)
	if r.Selection == nil || r.Selection.Placement.MachineID != "b-machine" {
		t.Fatal("An unconstrained launch did not use the other eligible machine")
	}
}
