package roles

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The owner decided on 2026-12-06 (issue 1635) that work is sized low, medium or high and that a
// task has no points. The lead and the team lead learn what each size means, every role lists
// tasks with their size, and the reviewer learns what each grade means.
func TestShippedSizesAndGrades(t *testing.T) {
	t.Parallel()
	library := Library{}
	sizes := []string{
		"- Low: one file or a mechanical change, such as a rename, a setting, a text or a small fix with a plain cause. Its check is clear. No design choice.",
		"- Medium: a few files that follow an existing pattern. Tests exist or are easy to add. The approach is known.",
		"- High: many files or a boundary between parts",
		"an unknown cause; a new design; anything that touches money, sign-in, the deletion of data or concurrency.",
		"- When unsure, choose one level up.",
		"- Before you rate a unit high, try to split it into medium units with their own checks.",
	}
	grades := []string{
		"- 10: nothing to fix.", "- 9: cosmetic findings only.", "- 8: minor findings only.",
		"- 7: one or two majors, fixable in place.", "- 6: several majors.", "- 5: one blocker, fixable in place.",
		"- 4: several blockers, or a design flaw.", "- 3: the work does not meet the task.",
		"- 0 to 2: a wrong approach, gamed tests, or a false claim of verification.",
		"A first round usually grades 6 to 8. Work with the flag `unverified_claim` grades 0 to 2.",
	}
	want := map[webv1.AgentRole][]string{
		webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD: sizes,
		webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:    sizes,
		webv1.AgentRole_AGENT_ROLE_REVIEWER:     grades,
	}
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
		webv1.AgentRole_AGENT_ROLE_REVIEWER, webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_TEST_WRITER} {
		got, err := library.Compose(role, "Worker 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose.", role)
		}
		for _, part := range want[role] {
			if !strings.Contains(got.Text, part) {
				t.Errorf("The shipped instructions of %v lack %q.", role, part)
			}
		}
		if !strings.Contains(got.Text, "holder and size. |") || strings.Contains(got.Text, "its points") ||
			strings.Contains(got.Text, "holder and points") {
			t.Errorf("The shipped instructions of %v still give a task points.", role)
		}
	}
	reviewer, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_REVIEWER, "Reviewer 1")
	if ask, table := strings.Index(reviewer.Text, "2. **Grade**"), strings.Index(reviewer.Text, "- 10: nothing to fix."); ask < 0 || table < ask {
		t.Error("The reviewer's grade table does not follow the line that asks for the grade.")
	}
}
