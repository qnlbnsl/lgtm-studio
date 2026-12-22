package selection

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// blockedModels is an account that excludes the listed models; "" is the adapter's default.
type blockedModels []string

func (b blockedModels) Blocks(_ time.Time, model string) bool { return slices.Contains(b, model) }

// The candidates of a harness are the registry's entries in order, a named effort in place of each
// entry's effort, and the adapter's default last. A named model is the only candidate.
func TestCandidates(t *testing.T) {
	t.Parallel()
	registry, err := Parse([]byte(testRegistry))
	if err != nil {
		t.Fatal(err)
	}
	got := registry.Candidates("claude", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, nil, nil)
	want := []Candidate{{"claude", "opus", "xhigh"}, {"claude", "sonnet", "high"}, {"claude", "", ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("The candidates are %v, want %v.", got, want)
	}
	got = registry.Candidates("claude", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, nil, proto.String("low"))
	want = []Candidate{{"claude", "opus", "low"}, {"claude", "sonnet", "low"}, {"claude", "", "low"}}
	if !slices.Equal(got, want) {
		t.Fatalf("The candidates with a named effort are %v, want %v.", got, want)
	}
	got = registry.Candidates("claude", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, proto.String("haiku"), nil)
	if !slices.Equal(got, []Candidate{{"claude", "haiku", ""}}) {
		t.Fatalf("The candidates of a named model are %v.", got)
	}
}

// Choose takes the first offered candidate that the account does not exclude. Usage that excluded
// an offered candidate makes the walk usage-limited; with nothing offered it is unavailable. An
// unknown account excludes nothing.
func TestChoose(t *testing.T) {
	t.Parallel()
	candidates := []Candidate{{"claude", "opus", "xhigh"}, {"claude", "sonnet", "high"}, {"claude", "", ""}}
	all := func(Candidate) bool { return true }
	notSonnet := func(c Candidate) bool { return c.Model != "sonnet" }
	now := time.Now()

	cases := []struct {
		name    string
		offered func(Candidate) bool
		account Usage
		want    Candidate
		outcome Outcome
	}{
		{"Unknown", all, nil, candidates[0], Chosen},
		{"BelowLimit", all, blockedModels{}, candidates[0], Chosen},
		{"ModelSpecific", all, blockedModels{"opus"}, candidates[1], Chosen},
		{"DefaultAfterUnoffered", notSonnet, blockedModels{"opus"}, candidates[2], Chosen},
		{"AllExcluded", all, blockedModels{"opus", "sonnet", ""}, Candidate{}, UsageLimited},
		{"NothingOffered", func(Candidate) bool { return false }, blockedModels{"opus"}, Candidate{}, Unavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, outcome := Choose(candidates, now, c.offered, c.account)
			if got != c.want || outcome != c.outcome {
				t.Fatalf("Choose returned %v (%d), want %v (%d).", got, outcome, c.want, c.outcome)
			}
		})
	}
}

// A fallback list holds at most eight supported harnesses without repeats and without the named
// one, and never comes with a named model or effort.
func TestValidFallbacks(t *testing.T) {
	t.Parallel()
	supported := func(h string) bool { return h == "claude" || h == "codex" }
	cases := []struct {
		name      string
		fallbacks []string
		named     bool
		want      bool
	}{
		{"None", nil, true, true},
		{"One", []string{"codex"}, false, true},
		{"Named", []string{"claude"}, false, false},
		{"Repeat", []string{"codex", "codex"}, false, false},
		{"Unsupported", []string{"cursor"}, false, false},
		{"WithModel", []string{"codex"}, true, false},
		{"TooMany", slices.Repeat([]string{"codex"}, 9), false, false},
	}
	for _, c := range cases {
		if got := ValidFallbacks("claude", c.fallbacks, supported, c.named); got != c.want {
			t.Errorf("%s: ValidFallbacks returned %t, want %t.", c.name, got, c.want)
		}
	}
}

const testRegistry = `{"claude": {
  "builder": {"low": [{"model": "sonnet", "effort": "medium"}], "medium": [{"model": "sonnet", "effort": "high"}],
              "high": [{"model": "opus", "effort": "xhigh"}, {"model": "sonnet", "effort": "high"}]},
  "test_writer": {"low": [{"model": "sonnet", "effort": "medium"}], "medium": [{"model": "sonnet", "effort": "high"}],
                  "high": [{"model": "opus", "effort": "high"}]},
  "reviewer": {"low": [{"model": "sonnet", "effort": "medium"}], "medium": [{"model": "opus", "effort": "high"}],
               "high": [{"model": "opus", "effort": "xhigh"}]}}}`
