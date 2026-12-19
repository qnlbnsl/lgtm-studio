package roles

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3, sprint B: a team lead composes its own shipped file, which lists the tools of a
// lead that it has, names the tools that the project lead keeps, and keeps it off the services.
func TestShippedTeamLeadInstructions(t *testing.T) {
	library := Library{}
	got, err := library.Compose(webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, "Team lead 1")
	if err != nil {
		t.Fatalf("The shipped instructions of a team lead did not compose: %v", err)
	}
	if got.Role != webv1.AgentRole_AGENT_ROLE_TEAM_LEAD || !strings.HasPrefix(got.Text, "LGTM Studio calls you Team lead 1.\n\n# Team lead\n") {
		t.Fatalf("The team lead's instructions start with %q, want its own file.", got.Text[:min(len(got.Text), 80)])
	}
	for _, tool := range []string{
		"read_design_record", "start_worker", "message_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
		"update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task",
		"list_tasks", "read_task", "post", "read_posts",
	} {
		if !strings.Contains(got.Text, "| `"+tool+"` |") {
			t.Errorf("The team lead's instructions do not list the tool %s in their table.", tool)
		}
	}
	for _, part := range []string{"| `plan_sprint` |", "| `claim_task` |"} {
		if strings.Contains(got.Text, part) {
			t.Errorf("The team lead's instructions list %s, which a team lead does not have.", part)
		}
	}
	for _, part := range []string{"Leads channel", "`plan_sprint`, `write_end_result` and `move_project`",
		"Never install, update, restart or stop them", "`deploy/stack-service.sh`"} {
		if !strings.Contains(got.Text, part) {
			t.Errorf("The team lead's instructions do not say %q.", part)
		}
	}
}
