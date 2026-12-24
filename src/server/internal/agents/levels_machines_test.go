package agents

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// splitTeam is a Claude Code project lead on the fixture's machine, with a Codex team lead and its
// Claude Code builder on a second machine where the project places new agents, all at
// Automatic review.
type splitTeam struct {
	f                 *workersFixture
	second            string
	teamLead, builder reportLead
}

func newSplitTeam(t *testing.T) splitTeam {
	t.Helper()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	second, folder := f.connectedMachine(t), recordsID(t)
	f.saveChoice(t, second)
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	f.selectionDescriptionOn(t, second, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	// Only the second machine describes Codex, so its levels can come only from there.
	f.selectionDescriptionOn(t, second, "codex", map[string][]string{"gpt": {"medium"}}, "gpt")
	for _, machine := range []string{f.connected, second} {
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			if err := f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: 8}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1`, machine); err != nil {
				return err
			}
			return f.registry.ApplyIsolation(ctx, tx, machine, &linkv1.Isolation{
				Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
				NestedHarnesses: []string{"codex"}}, time.Now())
		})
	}
	f.apply(t, second, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT $1, repository_id, $2, '/workspace/second' FROM projects WHERE id = $3`, folder, second, lead.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET new_agents_machine_id = $2 WHERE id = $1`, lead.project, second)
		return err
	})
	requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.setAgentLevel(ctx, tx, lead.agent, levelAutomatic)
	}))
	started := func(leadID string, request WorkerStart, caller string) reportLead {
		t.Helper()
		request.LeadID, request.Task, request.PermissionLevel = leadID, workerTestTask, levelAutomatic
		var worker StartedWorker
		if err := f.write(t, caller, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			var err error
			worker, err = f.service.StartWorker(ctx, tx, caller, request)
			return err
		}); err != nil {
			t.Fatalf("The %s could not be started: %v", request.Role, err)
		}
		report := f.workerReport(t, worker)
		report.machine, report.folder = second, folder
		reported := report.started(report.run)
		if request.Role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD {
			reported.WorktreePath = proto.String("/workspace/worktrees/" + report.agent)
		}
		f.apply(t, second, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, second, reported)
		})
		if got := f.record(t, report.agent).GetRunnerId(); got != second {
			t.Fatalf("The %s runs on %s, want the second machine.", request.Role, got)
		}
		return report
	}
	teamLead := started(lead.agent, WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Harness: "codex"}, f.connected)
	builder := started(teamLead.agent, WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Harness: "claude"}, second)
	return splitTeam{f: f, second: second, teamLead: teamLead, builder: builder}
}

// TestLoweringReachesWorkersOnAnotherMachine holds review B1 of issue 272: lowering a project lead
// reaches its team lead and builder on a second machine. Each descendant's levels are read for its
// own machine and harness, its SetLevel is queued on its own machine, and the settlement there
// applies it.
func TestLoweringReachesWorkersOnAnotherMachine(t *testing.T) {
	t.Parallel()
	team := newSplitTeam(t)
	f, lead := team.f, team.f.leadReport
	requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.setAgentLevel(ctx, tx, lead.agent, levelAsk)
	}))
	home, remote := f.levelCommandsOn(t, f.connected), f.levelCommandsOn(t, team.second)
	for _, agent := range []string{team.teamLead.agent, team.builder.agent} {
		if home[agent] != nil {
			t.Errorf("The SetLevel of agent %s was queued on the project lead's machine.", agent)
		}
		if sent := remote[agent].GetSetLevel().GetLevel(); sent != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			t.Errorf("Agent %s on the second machine was sent %v, want Read only.", agent, sent)
		}
		if record := f.record(t, agent); record.GetRequestedLevel() != levelReadOnly {
			t.Errorf("Agent %s requests %v, want Read only.", agent, record.RequestedLevel)
		}
	}
	for _, agent := range []string{team.builder.agent, team.teamLead.agent} {
		f.settleLevelOn(t, team.second, remote[agent], link.OutcomeDone)
		if record := f.record(t, agent); record.GetPermissionLevel() != levelReadOnly || record.RequestedLevel != nil {
			t.Errorf("After its settlement on the second machine, agent %s is at %v requesting %v, want Read only.",
				agent, record.GetPermissionLevel(), record.RequestedLevel)
		}
	}
}
