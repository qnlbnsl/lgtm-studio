package agents

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestNewRunsUseProjectMachine(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	installStallWatch(t, f, mockStallWatch(nil))
	home, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	homeTeam := f.workerReport(t, home)
	f.apply(t, homeTeam.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, homeTeam.machine, homeTeam.started(homeTeam.run))
	})
	target, folder := f.connectedMachine(t), recordsID(t)
	f.saveChoice(t, target)
	f.apply(t, target, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyFacts(ctx, tx, target, &linkv1.Facts{Os: "Linux", AgentLimit: 8}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1`, target)
		return err
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET new_agents_machine_id = $2 WHERE id = $1`, lead.project, target)
		return err
	})
	request := WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"}
	_, err = f.start(t, request)
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)

	f.apply(t, target, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT $1, repository_id, $2, '/workspace/selected' FROM projects WHERE id = $3`, folder, target, lead.project)
		return err
	})
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD} {
		request.Role = role
		started, err := f.start(t, request)
		if err != nil {
			t.Fatalf("The %s start was refused: %v", role, err)
		}
		gotMachine := storetest.Scalar[string](t, f.observer, `SELECT machine_id FROM link_commands WHERE id = $1`, started.StartID)
		payload := storetest.Scalar[[]byte](t, f.observer, `SELECT payload FROM link_commands WHERE id = $1`, started.StartID)
		var command linkv1.Command
		if err := proto.Unmarshal(payload, &command); err != nil || gotMachine != target ||
			command.GetStartAgent().GetResolvedPath() != "/workspace/selected" || f.record(t, started.ID).GetRunnerId() != target {
			t.Fatalf("The %s started on %s with %v, want the selected machine and checkout.", role, gotMachine, command.GetStartAgent())
		}
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			worker, err := WorkerOf(ctx, tx, lead.agent, started.ID)
			if err == nil && worker.MachineID != target {
				t.Errorf("The lead looked up the %s on %q, want %q.", role, worker.MachineID, target)
			}
			return err
		}); err != nil {
			t.Fatalf("The lead could not look up its %s: %v", role, err)
		}
	}
	if got := f.record(t, lead.agent).GetRunnerId(); got != f.connected {
		t.Fatalf("The lead moved to %s.", got)
	}

	request.LeadID, request.Role = homeTeam.agent, webv1.AgentRole_AGENT_ROLE_BUILDER
	started, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	worker.machine, worker.folder = target, folder
	f.apply(t, target, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, target, worker.started(worker.run))
	})
	for _, agent := range []reportLead{homeTeam, worker} {
		f.turnEnd(t, agent, agent.run, f.record(t, agent.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	}
	f.apply(t, homeTeam.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO teams (id, project_id, number, name, sprint_ids) VALUES ($1, $2, 1, 'Team 1', '{}')`, homeTeam.agent, homeTeam.project)
		return err
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.sweepAt(t, now.Add(61*time.Minute))
	if got := storetest.Scalar[string](t, f.observer, "SELECT machine_id FROM agent_stop_intents WHERE agent_id = $1", worker.agent); got != target {
		t.Fatalf("Closing the idle team sent the worker's stop to %q, want %q.", got, target)
	}
}
