package agents

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stage 1, part 3, sprint B (LB4 in the Agents part): the project lead starts a team lead, which
// gets the tools of a lead, a worktree on a team branch, and its own team. The team lead starts a
// builder from its own worktree, and cannot start a team lead. A team lead's level is at most the
// project lead's. The builder's changes go to the team lead, and the team lead's to the project
// lead. A resumed team lead keeps the tools of a lead.
func TestTeamLeadStart(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	var changes []WorkerChange
	f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
		changes = append(changes, change)
		return nil
	})

	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
		Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("The project lead could not start a team lead: %v", err)
	}
	branch := "lgtm/team-1-" + started.ID[len(started.ID)-6:]
	if started.Name != "Team lead 1" || started.Branch == nil || *started.Branch != branch {
		t.Fatalf("The team lead was named %q on the branch %v, want Team lead 1 on %s.", started.Name, started.Branch, branch)
	}
	start := f.lastStart(t)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || start.GetWorktreeBranch() != branch ||
		start.GetGoal() != workerTestTask {
		t.Fatalf("The team lead's StartAgent offered %s on %q, want the tools of a lead on its team branch.",
			start.GetToolSet(), start.GetWorktreeBranch())
	}
	record := f.record(t, started.ID)
	if record.GetRole() != webv1.AgentRole_AGENT_ROLE_TEAM_LEAD || record.GetTeamId() != started.ID ||
		record.GetStartedByAgentId() != lead.agent {
		t.Fatalf("The agents watch showed the role %s and the team %q, want a team lead of its own team.",
			record.GetRole(), record.GetTeamId())
	}
	if got := f.record(t, lead.agent).GetTeamId(); got != lead.agent {
		t.Fatalf("The project lead's team was %q, want the project lead's own team.", got)
	}
	listed, err := ListWorkers(t.Context(), f.observer, lead.agent)
	if err != nil || len(listed) != 1 || listed[0].Role != webv1.AgentRole_AGENT_ROLE_TEAM_LEAD {
		t.Fatalf("list_workers of the project lead returned %+v (%v), want the team lead.", listed, err)
	}

	// The team lead works in its worktree, and its builder starts from there.
	teamLead := f.workerReport(t, started)
	report := teamLead.started(teamLead.run)
	report.WorktreePath = proto.String("/workspace/worktrees/" + teamLead.agent)
	f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, teamLead.machine, report)
	})
	builder, err := f.start(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("The team lead could not start a builder: %v", err)
	}
	start = f.lastStart(t)
	if start.GetResolvedPath() != "/workspace/worktrees/"+teamLead.agent || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
		t.Fatalf("The builder started in %q, want the team lead's worktree.", start.GetResolvedPath())
	}
	if got := f.record(t, builder.ID); got.GetTeamId() != teamLead.agent || got.GetStartedByAgentId() != teamLead.agent {
		t.Fatalf("The builder belongs to the team %q, want the team lead's team.", got.GetTeamId())
	}

	// A project has at most two levels below its project lead.
	_, err = f.start(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
		Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)

	// A team lead's level is at most the project lead's.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET permission_level = $2 WHERE id = $1", lead.agent,
			int32(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
		return err
	})
	_, err = f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask,
		Harness: "claude", PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH)

	// The builder's turn goes to the team lead, and the team lead's turn to the project lead.
	builderReport := f.workerReport(t, builder)
	f.apply(t, builderReport.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, builderReport.machine, builderReport.started(builderReport.run))
	})
	f.turnEnd(t, builderReport, builderReport.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.turnEnd(t, teamLead, teamLead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if len(changes) != 2 || changes[0].WorkerID != builder.ID || changes[0].LeadID != teamLead.agent ||
		changes[1].WorkerID != teamLead.agent || changes[1].LeadID != lead.agent || changes[1].ProjectLead {
		t.Fatalf("The turn ends passed %+v, want the builder's to the team lead and the team lead's to the project lead.", changes)
	}

	// A resumed team lead keeps the tools of a lead, in its own worktree.
	f.endAgent(t, teamLead, false)
	if _, err := f.resume(t, teamLead.agent, "carry on"); err != nil {
		t.Fatalf("The team lead was not resumed: %v", err)
	}
	start = f.lastStart(t)
	if start.GetAgentId() != teamLead.agent || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD ||
		start.GetResolvedPath() != "/workspace/worktrees/"+teamLead.agent {
		t.Fatalf("The resumed team lead offered %s in %q, want the tools of a lead in its worktree.",
			start.GetToolSet(), start.GetResolvedPath())
	}
}
