package roles

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3, sprint B: the lead's file names the tools of the end result and of the project's
// phase, and the rule that sprints are planned after the owner agreed the end result; the lead
// leaves a reviewer's harness to LGTM Studio. The builder learns that its finished task goes to
// review, and the reviewer finishes a review task with a verdict, a grade and flags.
func TestShippedReviewInstructions(t *testing.T) {
	t.Parallel()
	library := Library{}
	want := map[webv1.AgentRole][]string{
		webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD: {
			"| `write_end_result` |", "| `move_project` |", "after the owner agreed the end result",
			"team lead", "same_vendor", "tests task",
			"`proposed`", "`failure_prevented`", "`owner_work`", "`can_defer`",
			"owner's exclusions", "new proposals", "explicit approval",
		},
		webv1.AgentRole_AGENT_ROLE_BUILDER:     {"goes to review", "asks for changes", "pending proposals"},
		webv1.AgentRole_AGENT_ROLE_TEST_WRITER: {"owner's exclusions", "pending proposals"},
		webv1.AgentRole_AGENT_ROLE_REVIEWER: {
			"`pass`", "`changes`", "grade", "flags", "unverified_claim",
			"could be removed", "owner's exclusions", "`blockers_only`", "`risk_score`",
			"`scope_after`", "`next_scope_after`",
		},
	}
	for role, parts := range want {
		got, err := library.Compose(role, "Worker 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose.", role)
		}
		for _, part := range parts {
			if !strings.Contains(got.Text, part) {
				t.Errorf("The shipped instructions of %v lack %q.", role, part)
			}
		}
	}
}
