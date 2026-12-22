package selection

import (
	"slices"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3, sprint B: the registry names the vendor of each harness, and a model choice may
// name its own. The harnesses keep the order of the file. Claude Code is Anthropic's and Codex is
// OpenAI's when the file names no vendor. A vendor that is blank or too long is refused.
func TestRegistryVendors(t *testing.T) {
	t.Parallel()
	shipped := Shipped()
	wantOrder := []string{"claude", "codex", "antigravity", "cursor"}
	if got := shipped.Harnesses(); !slices.Equal(got, wantOrder) {
		t.Errorf("The shipped harnesses are %v in order, want %v.", got, wantOrder)
	}
	if got := shipped.Vendor("claude", "opus"); got != "anthropic" {
		t.Errorf("Claude Code's opus is of %q, want anthropic.", got)
	}
	if got := shipped.Vendor("codex", ""); got != "openai" {
		t.Errorf("Codex's default model is of %q, want openai.", got)
	}
	if got := shipped.Vendor("antigravity", "gemini-4-hydrogen"); got != "google" {
		t.Errorf("Gemini 4 Hydrogen is of %q, want google.", got)
	}
	for _, c := range []struct{ harness, model, want string }{
		{"cursor", "default[]", ""},
		{"antigravity", "unverified-model", ""},
		{"cursor", "gemini-4-hydrogen[effort=high]", "google"},
		{"antigravity", "claude-opus-example", "anthropic"},
		{"claude", "gpt-6.2-sol", "openai"},
		{"claude", "default", "anthropic"},
		{"codex", "unlisted-model", "openai"},
	} {
		if got := shipped.Vendor(c.harness, c.model); got != c.want {
			t.Errorf("The vendor of %s %q is %q, want %q.", c.harness, c.model, got, c.want)
		}
	}

	list := `[{"model": "m", "effort": "e"}]`
	roles := func(vendor, choices string) string {
		parts := []string{}
		if vendor != "" {
			parts = append(parts, `"vendor": "`+vendor+`"`)
		}
		for _, role := range []string{"builder", "test_writer", "reviewer"} {
			parts = append(parts, `"`+role+`": {"low": `+choices+`, "medium": `+choices+`, "high": `+choices+`}`)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	file := `{"codex": ` + roles("", list) + `, "zeta": ` + roles("zeta-labs", `[{"model": "m", "effort": "e", "vendor": "other-labs"}, {"model": "n", "effort": "e"}]`) +
		`, "claude": ` + roles("", list) + `}`
	registry, err := Parse([]byte(file))
	if err != nil {
		t.Fatalf("A registry with vendors was refused: %v", err)
	}
	if got := registry.Harnesses(); !slices.Equal(got, []string{"codex", "zeta", "claude"}) {
		t.Errorf("The harnesses are %v, want the order of the file: codex, zeta, claude.", got)
	}
	for _, c := range []struct{ harness, model, want string }{
		{"codex", "m", "openai"}, {"claude", "m", "anthropic"}, {"zeta", "n", ""},
		{"zeta", "m", "other-labs"}, {"zeta", "", ""},
	} {
		if got := registry.Vendor(c.harness, c.model); got != c.want {
			t.Errorf("The vendor of %s %q is %q, want %q.", c.harness, c.model, got, c.want)
		}
	}
	for name, bad := range map[string]string{
		"BlankVendor":       `{"claude": ` + roles(" ", list) + `}`,
		"LongVendor":        `{"claude": ` + roles(strings.Repeat("v", 129), list) + `}`,
		"BlankChoiceVendor": `{"claude": ` + roles("", `[{"model": "m", "effort": "e", "vendor": ""}]`) + `}`,
		"VendorNotText":     strings.Replace(`{"claude": `+roles("x", list)+`}`, `"vendor": "x"`, `"vendor": 1`, 1),
		"RepeatedHarness":   `{"claude": ` + roles("", list) + `, "claude": ` + roles("", list) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := Parse([]byte(bad)); err == nil {
				t.Fatalf("The registry %s was accepted.", bad)
			}
		})
	}
}

// The reviewer's harness: the first available harness of the registry's order whose vendor differs
// from the subject holder's, under every rule. Without one, "other preferred" takes the first
// available harness and marks the same vendor, "other required" finds none, and "any" takes the
// lead's harness, or the first available harness when the lead's is not available. An unspecified
// rule is "other preferred".
func TestPickReviewHarness(t *testing.T) {
	t.Parallel()
	both := []Offer{{Harness: "claude", Vendor: "anthropic"}, {Harness: "codex", Vendor: "openai"}}
	onlyClaude := both[:1]
	sameVendor := []Offer{{Harness: "claude", Vendor: "anthropic"}, {Harness: "claude-second", Vendor: "anthropic"}}
	preferred := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED
	required := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED
	anyVendor := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_ANY
	cases := []struct {
		name      string
		available []Offer
		subject   string
		rule      webv1.ReviewVendorRule
		lead      string
		want      string
		same, ok  bool
	}{
		{"OtherOfClaude", both, "anthropic", preferred, "claude", "codex", false, true},
		{"OtherOfCodex", both, "openai", required, "codex", "claude", false, true},
		{"PreferredFallsBack", onlyClaude, "anthropic", preferred, "claude", "claude", true, true},
		{"UnspecifiedIsPreferred", onlyClaude, "anthropic", webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_UNSPECIFIED, "claude", "claude", true, true},
		{"UnknownReviewerCannotSeparate", []Offer{{Harness: "cursor"}}, "google", required, "cursor", "", false, false},
		{"UnknownSubjectCannotSeparate", both, "", required, "claude", "", false, false},
		{"PreferredMayUseUnknown", []Offer{{Harness: "cursor"}}, "google", preferred, "cursor", "cursor", false, true},
		{"RequiredRefuses", onlyClaude, "anthropic", required, "claude", "", false, false},
		{"NothingAvailable", nil, "anthropic", preferred, "claude", "", false, false},
		{"AnyPrefersAnotherVendor", both, "anthropic", anyVendor, "claude", "codex", false, true},
		{"AnyOtherLead", both, "anthropic", anyVendor, "codex", "codex", false, true},
		{"AnyTakesTheLeads", sameVendor, "anthropic", anyVendor, "claude-second", "claude-second", true, true},
		{"AnyLeadUnavailable", onlyClaude, "openai", anyVendor, "codex", "claude", false, true},
		{"AnyLeadUnavailableSameVendor", onlyClaude, "anthropic", anyVendor, "codex", "claude", true, true},
		{"AnyNothingAvailable", nil, "anthropic", anyVendor, "claude", "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, same, ok := PickReview(c.available, c.subject, c.rule, c.lead)
			if got.Harness != c.want || same != c.same || ok != c.ok {
				t.Fatalf("The pick is %q, same vendor %v, found %v; want %q, %v, %v.", got.Harness, same, ok, c.want, c.same, c.ok)
			}
		})
	}
}
