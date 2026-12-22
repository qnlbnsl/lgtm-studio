package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestCodexIsNeverAtAskBeforeEveryChange holds issue 272: Codex has no setting that asks before
// every change, so the owner decided on 2026-12-05 that Codex does not offer the level. A Codex
// worker at that level is refused with the statement, and so is a change of a Codex agent to it.
// A lead lowered to that level lowers a Codex worker to Read only, the next level that Codex
// offers, so no agent runs above its lead's level. Claude Code keeps the level.
func TestCodexIsNeverAtAskBeforeEveryChange(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 32)
	lead := f.leadReport
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	f.selectionDescription(t, "codex", map[string][]string{"gpt": {"medium"}}, "gpt")
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		// Codex's own sandbox nests, so a Codex worker may start below "Full access".
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
			NestedHarnesses: []string{"codex"}}, time.Now())
	})
	start := func(harness string, level webv1.PermissionLevel) (StartedWorker, error) {
		return f.start(t, WorkerStart{LeadID: lead.agent, Harness: harness, Task: workerTestTask,
			Role: webv1.AgentRole_AGENT_ROLE_BUILDER, PermissionLevel: level})
	}
	setLevel := func(agentID string, level webv1.PermissionLevel) error {
		t.Helper()
		err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.setAgentLevel(ctx, tx, agentID, level)
		})
		if err != nil {
			return levelWriteError(err)
		}
		return nil
	}
	target := func(agentID string) webv1.PermissionLevel {
		t.Helper()
		record := f.record(t, agentID)
		if record.RequestedLevel != nil {
			return record.GetRequestedLevel()
		}
		return record.GetPermissionLevel()
	}

	before := f.levelCommandCount(t)
	if _, err := start("codex", levelAsk); !errors.Is(err, errWorkerLevelNotOffered) {
		t.Fatalf("A Codex worker at Ask before every change got %v, want the refusal of the level.", err)
	}
	if refusal := (*WorkerRefusal)(nil); !errors.As(errWorkerLevelNotOffered, &refusal) ||
		refusal.Sentence != "This harness does not offer that permission level." {
		t.Fatalf("The refusal of the level says %v.", errWorkerLevelNotOffered)
	}
	claude, err := start("claude", levelAsk)
	if err != nil {
		t.Fatalf("A Claude Code worker at Ask before every change was refused: %v", err)
	}
	codex, err := start("codex", levelAutomatic)
	if err != nil {
		t.Fatalf("A Codex worker at Automatic review was refused: %v", err)
	}

	requireActionRefusal(t, setLevel(codex.ID, levelAsk), connect.CodeFailedPrecondition,
		"This harness does not offer that permission level.")
	if after := f.levelCommandCount(t); after != before {
		t.Fatalf("A refused level queued %d SetLevel commands.", after-before)
	}

	requireActionReply(t, setLevel(lead.agent, levelAsk))
	if got := target(codex.ID); got != levelReadOnly {
		t.Errorf("Lowering the lead to Ask before every change left the Codex worker at %v, want Read only.", got)
	}
	if got := target(claude.ID); got != levelAsk {
		t.Errorf("Lowering the lead changed the Claude Code worker to %v.", got)
	}
}

// TestEachLeadsLevelBoundsItsOwnWorkers holds review M2 of issue 272: each parent's level,
// adjusted to what its harness offers, bounds its own children on every level of a team. A Claude
// Code project lead lowered to "Ask before every change" lowers its Codex team lead to Read only,
// and the Claude Code builders of that team lead go to Read only too, also a builder that was
// already at "Ask before every change". No agent is above its immediate lead in its stored or
// requested level, in its effective level, or in the level that SetLevel sends to its harness.
func TestEachLeadsLevelBoundsItsOwnWorkers(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	f.selectionDescription(t, "codex", map[string][]string{"gpt": {"medium"}}, "gpt")
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
			NestedHarnesses: []string{"codex"}}, time.Now())
	})
	setLevel := func(agentID string, level webv1.PermissionLevel) {
		t.Helper()
		requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.setAgentLevel(ctx, tx, agentID, level)
		}))
	}
	setLevel(lead.agent, levelAutomatic)
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask,
		Harness: "codex", PermissionLevel: levelAutomatic})
	if err != nil {
		t.Fatalf("The project lead could not start a Codex team lead: %v", err)
	}
	teamLead := f.workerReport(t, started)
	report := teamLead.started(teamLead.run)
	report.WorktreePath = proto.String("/workspace/worktrees/" + teamLead.agent)
	f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, teamLead.machine, report)
	})
	builder := f.startedWorker(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", PermissionLevel: levelAutomatic})
	asking := f.startedWorker(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", PermissionLevel: levelAsk})

	setLevel(lead.agent, levelAsk)
	commands := f.levelCommands(t)
	for agent, want := range map[string]webv1.PermissionLevel{
		lead.agent: levelAsk, teamLead.agent: levelReadOnly, builder.agent: levelReadOnly, asking.agent: levelReadOnly,
	} {
		if sent := commands[agent].GetSetLevel().GetLevel(); sent != linkv1.PermissionLevel(want) {
			t.Errorf("Agent %s was sent the level %v, want %v.", agent, sent, want)
		}
		if record := f.record(t, agent); record.RequestedLevel == nil || record.GetRequestedLevel() != want {
			t.Errorf("Agent %s shows the requested level %v, want %v.", agent, record.RequestedLevel, want)
		}
		if got := f.effectiveLevel(t, agent); got != want {
			t.Errorf("The effective level of agent %s is %v, want %v.", agent, got, want)
		}
	}
}

// TestALeadSettlesItsLoweringAfterItsWorkers holds review M1 of issue 272: a lead's lowering is
// settled only after the lower levels of its own workers are applied, so no worker is stored above
// its lead while the commands settle. A worker whose lower level is not confirmed before its
// command expires is stopped. A later raising of the project lead does not cancel a worker's
// outstanding lowering, and no worker widens without its own request.
func TestALeadSettlesItsLoweringAfterItsWorkers(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	f.selectionDescription(t, "codex", map[string][]string{"gpt": {"medium"}}, "gpt")
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
			NestedHarnesses: []string{"codex"}}, time.Now())
	})
	setLevel := func(agentID string, level webv1.PermissionLevel) {
		t.Helper()
		requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.setAgentLevel(ctx, tx, agentID, level)
		}))
	}
	stored := func(agentID string, permission webv1.PermissionLevel, requested *webv1.PermissionLevel, why string) {
		t.Helper()
		record := f.record(t, agentID)
		if record.GetPermissionLevel() != permission || (record.RequestedLevel == nil) != (requested == nil) ||
			requested != nil && record.GetRequestedLevel() != *requested {
			t.Fatalf("%s: agent %s is at %v requesting %v, want %v requesting %v.", why, agentID,
				record.GetPermissionLevel(), record.RequestedLevel, permission, requested)
		}
	}
	readOnly, ask, automatic := levelReadOnly, levelAsk, levelAutomatic
	setLevel(lead.agent, levelAutomatic)
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask,
		Harness: "codex", PermissionLevel: levelAutomatic})
	if err != nil {
		t.Fatalf("The project lead could not start a Codex team lead: %v", err)
	}
	teamLead := f.workerReport(t, started)
	report := teamLead.started(teamLead.run)
	report.WorktreePath = proto.String("/workspace/worktrees/" + teamLead.agent)
	f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, teamLead.machine, report)
	})
	builder := func() reportLead {
		return f.startedWorker(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
			Harness: "claude", PermissionLevel: levelAutomatic})
	}
	prompt, slow := builder(), builder()

	setLevel(lead.agent, levelAsk)
	lowering := f.levelCommands(t)
	// Codex confirms first, then the project lead: both wait for the builders.
	f.settleLevel(t, lowering[teamLead.agent], link.OutcomeDone)
	stored(teamLead.agent, automatic, &readOnly, "the team lead confirmed while its builders wait")
	f.settleLevel(t, lowering[lead.agent], link.OutcomeDone)
	stored(lead.agent, automatic, &ask, "the project lead confirmed while its team lead waits")
	f.settleLevel(t, lowering[prompt.agent], link.OutcomeDone)
	stored(prompt.agent, readOnly, nil, "the prompt builder confirmed")
	stored(teamLead.agent, automatic, &readOnly, "one builder still waits")

	// The owner raises the project lead again: the slow builder's lowering stays outstanding.
	setLevel(lead.agent, levelAutomatic)
	if f.levelCommands(t)[slow.agent].GetId() != lowering[slow.agent].GetId() {
		t.Fatal("Raising the project lead replaced the slow builder's lowering.")
	}
	stored(slow.agent, automatic, &readOnly, "the slow builder after the raise")
	stored(teamLead.agent, automatic, &readOnly, "the team lead after the raise")

	// The slow builder's lowering expires unconfirmed: it is stopped, and its team lead settles.
	f.settleLevel(t, lowering[slow.agent], link.OutcomeExpired)
	stored(slow.agent, readOnly, nil, "the slow builder whose lowering expired")
	f.requireLevelNote(t, slow.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED)
	f.ownerIntent(t, slow)
	stored(teamLead.agent, readOnly, nil, "the team lead after its builders settled")

	// The raise of the project lead settles; no worker widens without its own request.
	f.settleLevel(t, f.levelCommands(t)[lead.agent], link.OutcomeDone)
	stored(lead.agent, automatic, nil, "the raised project lead")
	stored(teamLead.agent, readOnly, nil, "the team lead after the raise settled")
	stored(prompt.agent, readOnly, nil, "the prompt builder after the raise settled")
}
