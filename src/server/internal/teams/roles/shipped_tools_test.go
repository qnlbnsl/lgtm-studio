package roles

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3: the shipped instructions describe the tools of each role's set. A lead plans on
// the board and gives tasks; a worker reads its task, posts its questions, and finishes its task.
func TestShippedInstructionsListTheBoardTools(t *testing.T) {
	library := Library{}
	leadTools := []string{
		"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
		"plan_sprint", "update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task",
		"list_tasks", "read_task", "post", "read_posts",
	}
	workerTools := []string{"list_tasks", "read_task", "claim_task", "finish_task", "post", "read_posts"}
	for _, role := range allRoles {
		got, err := library.Compose(role, "Builder 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose.", role)
		}
		want := workerTools
		if role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
			want = leadTools
		}
		for _, tool := range want {
			if !strings.Contains(got.Text, "| `"+tool+"` |") {
				t.Errorf("The shipped instructions of %v do not list the tool %s in their table.", role, tool)
			}
		}
	}
}

func TestShippedLeadsFollowCommandsToCompletion(t *testing.T) {
	library := Library{}
	for role, recipient := range map[webv1.AgentRole]string{
		webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD: "the owner",
		webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:    "the project lead",
	} {
		got, err := library.Compose(role, "Lead 1")
		if err != nil {
			t.Fatal(err)
		}
		_, section, found := strings.Cut(got.Text, "\n## Waiting for commands\n")
		if !found {
			t.Errorf("%v has no instructions for waiting for commands", role)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for _, rule := range []string{
			"foreground", "exit code", "background shell command",
			"same job", "before ending your turn", "still running",
			"`run_tests`", "`read_test_run`", "run identifier",
			"report the result to " + recipient, "how to recheck", "another message is needed",
			"Never promise an automatic follow-up", "recheck the original job",
		} {
			if !strings.Contains(section, rule) {
				t.Errorf("%v lacks %q in its instructions for waiting for commands", role, rule)
			}
		}
	}
}

// Issue 1892: the project lead's and the team lead's shipped instructions name the two tools of a
// review round where they describe a review.
func TestShippedLeadsNameTheReviewRoundTools(t *testing.T) {
	library := Library{}
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD} {
		got, err := library.Compose(role, "Lead 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose: %v", role, err)
		}
		_, rounds, found := strings.Cut(got.Text, "\n## Review rounds\n")
		if !found {
			t.Errorf("The shipped instructions of %v have no section on review rounds.", role)
			continue
		}
		rounds, _, _ = strings.Cut(rounds, "\n## ")
		for _, rule := range []string{
			"`start_review_round`", "`close_review_round`", "one full", "unresolved blockers",
			"owner's approval before round 3", "`plan_growth_warning`", "`blockers_and_majors`",
			"`scope_after`", "`next_scope_after`",
		} {
			if !strings.Contains(rounds, rule) {
				t.Errorf("The review rounds of %v lack %q.", role, rule)
			}
		}
	}
}
