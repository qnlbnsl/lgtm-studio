package roles

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3: the shipped instructions describe the tools of each role's set. A lead plans on
// the board and gives tasks; a worker reads its task, posts its questions, and finishes its task.
func TestShippedInstructionsListTheBoardTools(t *testing.T) {
	library := New("", nil)
	leadTools := []string{
		"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers",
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
