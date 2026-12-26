package agents

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestStopProjectAgents checks that the stop of a project's agents records the owner's stop of
// every living agent of the project, on each of their machines, and of no other agent. The removal
// of a repository stops the agents of the repository's own project with it (issue 1537).
func TestStopProjectAgents(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "idle", true)
	worker := f.lead(t, f.machine(t), "working", true)
	ended := f.lead(t, lead.machine, "stopped", false)
	other := f.lead(t, lead.machine, "idle", true)
	// The worker and the ended agent are workers of the lead's project. The other agent keeps its own.
	storetest.Exec(t, f.observer, `
UPDATE agents SET project_id = $1, role = 'builder', started_by_agent_id = $2, task = 'Sample task', name = 'Builder ' || id
WHERE id = ANY($3)`, lead.project, lead.agent, []string{worker.agent, ended.agent})

	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopProjectAgents(ctx, tx, lead.project)
	}); err != nil {
		t.Fatalf("The stop of the project's agents did not commit: %v", err)
	}
	stopped := func(agent reportLead) bool {
		return storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents
               WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3 AND owner_requested_by = 'owner'
 AND EXISTS(SELECT 1 FROM agents WHERE id=$2 AND owner_stopped_start=$3))`,
			agent.machine, agent.agent, agent.start)
	}
	if !stopped(lead) || !stopped(worker) {
		t.Error("Every living agent of the project must carry the owner's stop, on each machine.")
	}
	if stopped(ended) || stopped(other) {
		t.Error("An agent that ended, and an agent of another project, must carry no stop.")
	}
}
