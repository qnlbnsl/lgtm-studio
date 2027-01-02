package repositoryimport

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRepairPlanGroupsOverlapsAndPreservesBoundaries(t *testing.T) {
	r := Review{Candidate: Candidate{Commit: "tip", Digest: "frozen", CandidateSpec: CandidateSpec{Outputs: []ReviewOutput{
		{ID: "guide", Area: "sources", Files: []string{guideFile}},
		{ID: "diagram", Area: "diagrams", Files: []string{"design/icon.svg"}},
		{ID: "drawing", Area: "interface", Files: []string{"design/icon.svg", "design/page.fig", "src/app.ts", "docs/../src/app.ts"}},
		{ID: "reuse", Area: "interface"},
		{ID: "tests", Area: "tests", Files: []string{".lgtm/tests.json"}},
		{ID: "deferred", Area: "scope", Omission: "later"},
	}}}}
	for _, id := range []string{"tests", "drawing", "guide", "diagram", "reuse", "deferred", setupFile} {
		r.Findings = append(r.Findings, ReviewFinding{id, "key", "defect in " + id})
	}
	r.Fixes = []ReviewFix{{Output: "guide", Target: "guide", Proposal: "Quoted proposal"}}
	plans := repairAssignments(r)
	if len(plans) != 3 {
		t.Fatalf("want guide, drawing and tests, got %v", plans)
	}
	seen := map[string]bool{}
	for _, p := range plans {
		if seen[p.Id] || p.Id == "" || !strings.Contains(p.Brief, "tip") || strings.Contains(p.Brief, "src/app.ts") {
			t.Fatal(p)
		}
		seen[p.Id] = true
		switch p.Area {
		case "sources":
			if !strings.Contains(p.Brief, "Quoted proposal") || strings.Contains(p.Brief, "defect in tests") {
				t.Fatal(p)
			}
		case "tests":
			if !slices.Equal(p.Outputs, []string{"tests"}) {
				t.Fatal(p)
			}
		default:
			if !slices.Equal(p.Outputs, []string{"diagram", "drawing", "reuse"}) || !strings.Contains(p.Brief, "design/page.fig") {
				t.Fatal(p)
			}
		}
	}
	slices.Reverse(r.Findings)
	if manifestDigest(plans) != manifestDigest(repairAssignments(r)) {
		t.Fatal("dispatch depends on arrival order")
	}
	r.Candidate.Digest = "different"
	for _, p := range repairAssignments(r) {
		if seen[p.Id] {
			t.Fatal("stale assignment")
		}
	}
}

func TestRepairPlanNeverSplitsOneWriterOrSendsInvalidBrief(t *testing.T) {
	r := Review{Candidate: reviewFixture(t)}
	for i := 0; i < 30; i++ {
		r.Findings = append(r.Findings, ReviewFinding{"guide", "issue", strings.Repeat("文", 1350)})
	}
	for _, p := range repairAssignments(r) {
		if len(p.Brief) > 32768 || !utf8.ValidString(p.Brief) {
			t.Fatal("oversize repair")
		}
	}
	if got := repairAssignments(r); len(got) != 1 || len(got[0].Evidence) < 32768 || !strings.Contains(got[0].Brief, "review_evidence") {
		t.Fatal("expected one paged assignment for the guide")
	}
}
