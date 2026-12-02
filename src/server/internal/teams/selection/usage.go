package selection

import (
	"slices"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// MaxFallbacks is the most fallback harnesses that a lead may name for one worker.
const MaxFallbacks = 8

// Candidate is one launch choice of a worker: a harness with a model and an effort. An empty
// model or effort is the adapter's default.
type Candidate struct {
	Harness, Model, Effort string
}

// Usage is what the filter needs to know about the account of one harness: whether a new start
// of a model skips it at a time. An empty model is an adapter default that cannot be resolved.
type Usage interface {
	Blocks(now time.Time, modelID string) bool
}

// Outcome says how a walk through the candidates ended.
type Outcome int

const (
	// Chosen means that a candidate is offered and usable.
	Chosen Outcome = iota + 1
	// UsageLimited means that usage excluded at least one offered candidate and none remains.
	UsageLimited
	// Unavailable means that no candidate is offered at all, so the existing refusal applies.
	Unavailable
)

// Candidates returns the ordered launch choices of one harness for a role and a complexity. A named
// model is the only choice, with the named effort. Otherwise the registry's entries come first, a
// named effort in place of each entry's effort, and the adapter's default model comes last.
func (r *Registry) Candidates(harness, role string, complexity linkv1.WorkerComplexity, model, effort *string) []Candidate {
	namedEffort := ""
	if effort != nil {
		namedEffort = *effort
	}
	if model != nil {
		return []Candidate{{Harness: harness, Model: *model, Effort: namedEffort}}
	}
	choices := r.Choices(harness, role, complexity)
	candidates := make([]Candidate, 0, len(choices)+1)
	for _, choice := range choices {
		candidate := Candidate{Harness: harness, Model: choice.Model, Effort: choice.Effort}
		if effort != nil {
			candidate.Effort = namedEffort
		}
		if !slices.Contains(candidates, candidate) {
			candidates = append(candidates, candidate)
		}
	}
	return append(candidates, Candidate{Harness: harness, Effort: namedEffort})
}

// Choose returns the first candidate of one harness that the machine's description offers and that
// the harness's account does not exclude at the time now. offered says whether the description
// offers a candidate. account is nil when the account's usage is unknown, and then it excludes
// nothing. A candidate's model is passed to the account as it is, so an adapter default meets every
// restricted model-specific bucket.
func Choose(candidates []Candidate, now time.Time, offered func(Candidate) bool, account Usage) (Candidate, Outcome) {
	limited := false
	for _, candidate := range candidates {
		if !offered(candidate) {
			continue
		}
		if account != nil && account.Blocks(now, candidate.Model) {
			limited = true
			continue
		}
		return candidate, Chosen
	}
	if limited {
		return Candidate{}, UsageLimited
	}
	return Candidate{}, Unavailable
}

// ValidFallbacks reports whether a lead's fallback list is usable for a worker of the named harness:
// at most MaxFallbacks harnesses, each supported, none repeated and none the named harness, and no
// list together with a named model or effort, because those name a choice of one harness.
func ValidFallbacks(named string, fallbacks []string, supported func(string) bool, modelOrEffortNamed bool) bool {
	if len(fallbacks) == 0 {
		return true
	}
	if modelOrEffortNamed || len(fallbacks) > MaxFallbacks {
		return false
	}
	seen := map[string]bool{named: true}
	for _, harness := range fallbacks {
		if !supported(harness) || seen[harness] {
			return false
		}
		seen[harness] = true
	}
	return true
}
