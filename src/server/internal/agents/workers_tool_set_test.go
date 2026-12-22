package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 1, part 3: a worker's start offers the tools of a worker, so the runner lists the tasks
// of the board and the posts for it.
func TestStartWorkerOffersWorkerTools(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	builder, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("The builder was refused: %v", err)
	}
	if start := f.lastStart(t); start.GetAgentId() != builder.ID || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
		t.Fatalf("The builder's StartAgent offers the tool set %s, want the set of a worker.", start.GetToolSet())
	}
}
