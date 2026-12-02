package selection

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The shipped registry holds an ordered list for every harness, role and complexity, with the
// owner's defaults of 2026-12-01. Unspecified means medium.
func TestShippedRegistry(t *testing.T) {
	registry := Shipped()
	want := map[string]map[linkv1.WorkerComplexity][]Choice{
		"claude": {
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW:    {{"sonnet", "medium"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM: {{"opus", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH:   {{"opus", "xhigh"}, {"opus", "high"}},
		},
		"codex": {
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW:    {{"gpt-6.2-sol", "medium"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM: {{"gpt-6.2-sol", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH:   {{"gpt-6.2-sol", "xhigh"}, {"gpt-6.2-sol", "high"}},
		},
	}
	for harness, byComplexity := range want {
		for _, role := range []string{"builder", "test_writer", "reviewer"} {
			for complexity, choices := range byComplexity {
				if got := registry.Choices(harness, role, complexity); !slices.Equal(got, choices) {
					t.Errorf("The registry chose %v for %s, %s, %s; want %v.", got, harness, role, complexity, choices)
				}
			}
			medium := registry.Choices(harness, role, linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM)
			if got := registry.Choices(harness, role, linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED); !slices.Equal(got, medium) {
				t.Errorf("An unspecified complexity chose %v for %s, %s; want medium's %v.", got, harness, role, medium)
			}
		}
	}
	if got := registry.Choices("gemini", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW); got != nil {
		t.Errorf("A harness without entries chose %v; want none.", got)
	}
	if got := registry.Choices("claude", "manager", linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW); got != nil {
		t.Errorf("A role without entries chose %v; want none.", got)
	}
	// Stage 1, part 5: a project lead that the repository agent starts gets the role "lead".
	leads := map[string]map[linkv1.WorkerComplexity][]Choice{
		"claude": {
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW:    {{"opus", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM: {{"opus", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH:   {{"opus", "xhigh"}, {"opus", "high"}},
		},
		"codex": {
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW:    {{"gpt-6.2-sol", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM: {{"gpt-6.2-sol", "high"}},
			linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH:   {{"gpt-6.2-sol", "xhigh"}, {"gpt-6.2-sol", "high"}},
		},
	}
	for harness, byComplexity := range leads {
		for complexity, choices := range byComplexity {
			if got := registry.Choices(harness, "lead", complexity); !slices.Equal(got, choices) {
				t.Errorf("The registry chose %v for a lead on %s, %s; want %v.", got, harness, complexity, choices)
			}
		}
	}
	// The caller may change the returned list without changing the registry.
	registry.Choices("claude", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW)[0].Model = "changed"
	if registry.Choices("claude", "builder", linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW)[0].Model != "sonnet" {
		t.Error("A change of the returned list changed the registry.")
	}
}

// A registry file that misses a list, holds an empty choice or names an unknown key is refused.
func TestParseRefuses(t *testing.T) {
	full := func(harness string) string {
		list := `[{"model": "m", "effort": "e"}]`
		roles := []string{}
		for _, role := range []string{"builder", "test_writer", "reviewer"} {
			roles = append(roles, `"`+role+`": {"low": `+list+`, "medium": `+list+`, "high": `+list+`}`)
		}
		return `"` + harness + `": {` + strings.Join(roles, ", ") + `}`
	}
	if _, err := Parse([]byte("{" + full("claude") + "}")); err != nil {
		t.Fatalf("A complete registry was refused: %v", err)
	}
	withLead := strings.Replace("{"+full("claude")+"}", `"reviewer"`, `"lead": {"low": [{"model": "m", "effort": "e"}], `+
		`"medium": [{"model": "m", "effort": "e"}], "high": [{"model": "m", "effort": "e"}]}, "reviewer"`, 1)
	if _, err := Parse([]byte(withLead)); err != nil {
		t.Fatalf("A complete registry with the role of a lead was refused: %v", err)
	}
	if _, err := Parse([]byte(strings.Replace(withLead, `"lead": {"low"`, `"lead": {"lower"`, 1))); err == nil {
		t.Fatal("A registry whose lead misses a complexity was accepted.")
	}
	cases := map[string]string{
		"Empty":             `{}`,
		"MissingRole":       `{"claude": {"builder": {"low": [{"model": "m", "effort": "e"}]}}}`,
		"MissingComplexity": strings.Replace("{"+full("claude")+"}", `, "high": [{"model": "m", "effort": "e"}]}`, `}`, 1),
		"UnknownComplexity": strings.Replace("{"+full("claude")+"}", `"high": [{"model": "m", "effort": "e"}]}`, `"high": [{"model": "m", "effort": "e"}], "extra": []}`, 1),
		"EmptyList":         strings.Replace("{"+full("claude")+"}", `"low": [{"model": "m", "effort": "e"}]`, `"low": []`, 1),
		"EmptyModel":        strings.Replace("{"+full("claude")+"}", `"model": "m"`, `"model": ""`, 1),
		"EmptyEffort":       strings.Replace("{"+full("claude")+"}", `"effort": "e"`, `"effort": ""`, 1),
		"LongModel":         strings.Replace("{"+full("claude")+"}", `"model": "m"`, `"model": "`+strings.Repeat("m", 129)+`"`, 1),
		"UnknownRole":       strings.Replace("{"+full("claude")+"}", `"reviewer"`, `"lead"`, 1),
		"UnknownField":      strings.Replace("{"+full("claude")+"}", `"effort": "e"`, `"effort": "e", "weight": 1`, 1),
		"NotJSON":           `{`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(data)); err == nil {
				t.Fatalf("The registry %s was accepted.", data)
			}
		})
	}
}
