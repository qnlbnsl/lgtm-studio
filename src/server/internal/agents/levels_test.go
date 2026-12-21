package agents

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	levelReadOnly  = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	levelAsk       = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	levelEdit      = webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
	levelAutomatic = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	levelFull      = webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
)

// TestAgentLevels covers SetAgentLevel. A worker's level stays at most its lead's. Lowering a
// living lead stores the requested level, sends SetLevel, and lowers in the same write each living
// worker whose level is above the new one, and the effective level follows at once. A done
// SetLevel applies the level with its note. A lowering that fails stops the agent with its note,
// and a raising that fails keeps the old level with its note. Only the newest command of an agent
// settles its level. A final agent stores the level at once, also while its machine is away, and
// a living agent on a machine that is away is refused.
func TestAgentLevels(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	// The test runs the call's write and maps its error as the call does. TestSetAgentLevelRoute
	// covers the call through the router.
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

	builder := f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	reviewer := f.startedWorker(t, WorkerStart{
		LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: "claude", PermissionLevel: levelReadOnly,
	})

	requireActionRefusal(t, setLevel(builder.agent, levelFull), connect.CodeFailedPrecondition, "The level is above the lead's.")
	if commands := f.levelCommands(t); len(commands) != 0 {
		t.Fatalf("A refused level queued %d SetLevel commands.", len(commands))
	}

	// Lowering the lead lowers the builder, which is above the new level, and not the reviewer.
	requireActionReply(t, setLevel(lead.agent, levelAsk))
	commands := f.levelCommands(t)
	if len(commands) != 2 || commands[lead.agent] == nil || commands[builder.agent] == nil {
		t.Fatalf("Lowering the lead queued SetLevel for %d agents, want the lead and the builder.", len(commands))
	}
	for agent, report := range map[string]reportLead{lead.agent: lead, builder.agent: builder} {
		command := commands[agent].GetSetLevel()
		if command.GetStartId() != report.start || command.GetLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE {
			t.Errorf("The SetLevel of agent %s names start %s and level %v.", agent, command.GetStartId(), command.GetLevel())
		}
	}
	for _, agent := range []string{lead.agent, builder.agent} {
		record := f.record(t, agent)
		if record.GetPermissionLevel() != levelAutomatic || record.RequestedLevel == nil || record.GetRequestedLevel() != levelAsk {
			t.Errorf("Agent %s shows level %v requested %v, want the applied level and the lowered one waiting.",
				agent, record.GetPermissionLevel(), record.RequestedLevel)
		}
		if level := f.effectiveLevel(t, agent); level != levelAsk {
			t.Errorf("The effective level of agent %s is %v while the lowering waits, want %v.", agent, level, levelAsk)
		}
	}
	if record := f.record(t, reviewer.agent); record.RequestedLevel != nil || record.GetPermissionLevel() != levelReadOnly {
		t.Error("Lowering the lead changed a worker that was already below the new level.")
	}
	// A new worker without a level takes the lowered level, and a level above it is refused.
	if _, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", PermissionLevel: levelEdit}); err == nil {
		t.Error("A worker above the lead's lowered level was started.")
	}

	// The lead's SetLevel is done, and the builder's fails.
	f.settleLevel(t, commands[lead.agent], link.OutcomeDone)
	f.settleLevel(t, commands[builder.agent], link.OutcomeFailed)
	if record := f.record(t, lead.agent); record.GetPermissionLevel() != levelAsk || record.RequestedLevel != nil {
		t.Error("A done SetLevel did not apply the lead's level.")
	}
	f.requireLevelNote(t, lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED)
	if record := f.record(t, builder.agent); record.GetPermissionLevel() != levelAsk || record.RequestedLevel != nil {
		t.Error("A failed lowering did not keep the lowered level for the stopping builder.")
	}
	f.requireLevelNote(t, builder.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED)
	// A failed lowering stops the builder as the owner's stop does.
	f.ownerIntent(t, builder)
	f.requireStops(t, builder, 1)

	// A raising that fails keeps the old level. A replaced command that is done applies its level,
	// because the session runs at it, and the newest request still waits.
	requireActionReply(t, setLevel(lead.agent, levelEdit))
	older := f.levelCommands(t)[lead.agent]
	requireActionReply(t, setLevel(lead.agent, levelAutomatic))
	newer := f.levelCommands(t)[lead.agent]
	f.settleLevel(t, older, link.OutcomeDone)
	if record := f.record(t, lead.agent); record.GetPermissionLevel() != levelEdit || record.GetRequestedLevel() != levelAutomatic {
		t.Error("The done settlement of a replaced SetLevel did not apply its level beside the waiting request.")
	}
	f.settleLevel(t, newer, link.OutcomeExpired)
	if record := f.record(t, lead.agent); record.GetPermissionLevel() != levelEdit || record.RequestedLevel != nil {
		t.Error("A failed raising did not keep the lead's old level.")
	}
	f.requireLevelNote(t, lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_RAISED)

	// A lowering that waits when the agent ends becomes its stored level.
	requireActionReply(t, setLevel(reviewer.agent, levelReadOnly))
	requireActionReply(t, setLevel(lead.agent, levelReadOnly))
	if record := f.record(t, reviewer.agent); record.RequestedLevel != nil {
		t.Error("Setting a worker to its own level queued a change.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	if record := f.record(t, lead.agent); record.GetPermissionLevel() != levelReadOnly || record.RequestedLevel != nil {
		t.Errorf("The ended lead keeps level %v and requested %v, want the lowering stored.", record.GetPermissionLevel(), record.RequestedLevel)
	}

	// A final agent stores the level at once, without a command, also while its machine is away.
	// A living agent on a machine that is away is refused.
	f.commands.disconnect(f.connected)
	before := f.levelCommandCount(t)
	requireActionRefusal(t, setLevel(reviewer.agent, levelReadOnly), connect.CodeUnavailable, "The machine is not connected.")
	requireActionReply(t, setLevel(lead.agent, levelAsk))
	if record := f.record(t, lead.agent); record.GetPermissionLevel() != levelAsk || record.RequestedLevel != nil {
		t.Error("A final lead did not store its new level at once.")
	}
	f.requireLevelNote(t, lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED)
	if after := f.levelCommandCount(t); after != before {
		t.Error("A final agent's level queued a SetLevel command.")
	}
}

// TestReplacedLevelCommands replaces a waiting SetLevel with a newer one and lets the newer one
// fail. The runner may have applied the replaced command, so the session may run above the level
// that stays: the agent stops with the note "not lowered", whether the replaced command reported
// done or never settled. When the replaced command lowered the session and reported done, a failed
// raise keeps that lowered level without a stop.
func TestReplacedLevelCommands(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	setLevel := func(agentID string, level webv1.PermissionLevel) *linkv1.Command {
		t.Helper()
		requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.setAgentLevel(ctx, tx, agentID, level)
		}))
		return f.levelCommands(t)[agentID]
	}
	worker := func(level webv1.PermissionLevel) reportLead {
		t.Helper()
		return f.startedWorker(t, WorkerStart{
			LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", PermissionLevel: level,
		})
	}
	requireOutcome := func(t *testing.T, agent reportLead, level webv1.PermissionLevel, note webv1.ThreadNoteKind, stops int) {
		t.Helper()
		if record := f.record(t, agent.agent); record.GetPermissionLevel() != level || record.RequestedLevel != nil {
			t.Errorf("Agent %s keeps level %v and requested %v, want %v.", agent.agent, record.GetPermissionLevel(), record.RequestedLevel, level)
		}
		f.requireLevelNote(t, agent.agent, note)
		f.requireStops(t, agent, stops)
	}

	t.Run("ReplacedRaiseDone", func(t *testing.T) {
		// Serial. The cases replace commands for the same worker.
		agent := worker(levelEdit)
		raise := setLevel(agent.agent, levelAutomatic)
		back := setLevel(agent.agent, levelEdit)
		f.settleLevel(t, raise, link.OutcomeDone)
		if level := f.effectiveLevel(t, agent.agent); level != levelEdit {
			t.Errorf("The effective level is %v while the newer request waits, want %v.", level, levelEdit)
		}
		f.settleLevel(t, back, link.OutcomeExpired)
		requireOutcome(t, agent, levelEdit, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED, 1)
	})
	t.Run("ReplacedRaiseUnsettled", func(t *testing.T) {
		// Serial. The cases replace commands for the same worker.
		agent := worker(levelEdit)
		setLevel(agent.agent, levelAutomatic)
		back := setLevel(agent.agent, levelEdit)
		f.settleLevel(t, back, link.OutcomeTimedOut)
		requireOutcome(t, agent, levelEdit, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED, 1)
	})
	t.Run("ReplacedLoweringDone", func(t *testing.T) {
		// Serial. The cases replace commands for the same worker.
		agent := worker(levelAutomatic)
		lower := setLevel(agent.agent, levelReadOnly)
		raise := setLevel(agent.agent, levelEdit)
		f.settleLevel(t, lower, link.OutcomeDone)
		f.settleLevel(t, raise, link.OutcomeFailed)
		requireOutcome(t, agent, levelReadOnly, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_RAISED, 0)
	})
	t.Run("ReplacedLoweringUnsettled", func(t *testing.T) {
		// Serial. The cases replace commands for the same worker.
		agent := worker(levelAutomatic)
		setLevel(agent.agent, levelReadOnly)
		raise := setLevel(agent.agent, levelEdit)
		f.settleLevel(t, raise, link.OutcomeFailed)
		requireOutcome(t, agent, levelEdit, webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED, 1)
	})
}

// TestWorkerDefaultLevel starts workers without a level. Without the settings a worker gets
// automatic review, capped by its lead. With the settings it gets their worker level, still capped
// by its lead.
func TestWorkerDefaultLevel(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	start := func() webv1.PermissionLevel {
		t.Helper()
		worker, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
		if err != nil {
			t.Fatalf("The worker could not be started: %v", err)
		}
		return f.record(t, worker.ID).GetPermissionLevel()
	}
	if level := start(); level != levelAutomatic {
		t.Errorf("A worker without settings got level %v, want automatic review.", level)
	}
	settings := levelEdit
	f.service.RegisterRequestHooks(RequestHooks{
		WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return settings, nil },
	})
	if level := start(); level != levelEdit {
		t.Errorf("A worker got level %v, want the settings' worker level %v.", level, levelEdit)
	}
	settings = levelFull
	if level := start(); level != levelAutomatic {
		t.Errorf("A worker got level %v from settings above its lead, want the lead's %v.", level, levelAutomatic)
	}
}

// A team lead used edit_without_asking for ordinary build tasks. Claude then
// asked the owner to approve even simple commands. Check both persisted
// permission and the actual command sent to the client.
func TestTeamImplementationPermissions(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 20)
	team, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	lead := f.workerReport(t, team)
	report := lead.started(lead.run)
	report.WorktreePath = proto.String("/workspace/worktrees/" + lead.agent)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, report)
	})
	const builder = webv1.AgentRole_AGENT_ROLE_BUILDER
	start := func(role webv1.AgentRole, requested, want webv1.PermissionLevel) {
		t.Helper()
		worker, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: role, Task: workerTestTask, Harness: "claude", PermissionLevel: requested})
		if err != nil {
			t.Fatal(err)
		}
		sent := f.lastStart(t)
		if got := f.record(t, worker.ID).GetPermissionLevel(); got != want || sent.GetAgentId() != worker.ID || sent.GetPermissionLevel() != linkv1.PermissionLevel(want) {
			t.Errorf("%v requested %v: stored %v, sent %v, want %v", role, requested, got, sent.GetPermissionLevel(), want)
		}
	}
	start(builder, levelEdit, levelAutomatic)
	start(builder, 0, levelAutomatic)
	start(webv1.AgentRole_AGENT_ROLE_TEST_WRITER, levelEdit, levelAutomatic)
	start(builder, levelReadOnly, levelReadOnly)
	start(builder, levelAsk, levelAsk)
	start(webv1.AgentRole_AGENT_ROLE_REVIEWER, levelReadOnly, levelReadOnly)
	setting := levelEdit
	f.service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return setting, nil }})
	start(builder, levelAutomatic, levelEdit)
	start(builder, levelEdit, levelEdit)
	setting = levelReadOnly
	start(builder, levelEdit, levelReadOnly)
	setting = levelFull
	start(builder, levelEdit, levelEdit)
	setting = levelAutomatic
	requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.setAgentLevel(ctx, tx, lead.agent, levelEdit)
	}))
	start(builder, levelEdit, levelEdit)
}

// TestSetAgentLevelRoute calls SetAgentLevel through the public router: a level that is not one
// of the five is invalid, a worker's level above its lead's is refused, a key is required, and a
// lowering is stored once for a repeated key.
func TestSetAgentLevelRoute(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	worker := f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The route fixture could not create its origin policy.")
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	call := func(agentID string, level webv1.PermissionLevel, keys ...string) error {
		t.Helper()
		_, err := callAction(t, f.actionsFixture, client.SetAgentLevel, &webv1.SetAgentLevelRequest{AgentId: agentID, Level: level}, keys...)
		return err
	}

	requireActionRefusal(t, call(lead.agent, webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED, actionKey(t)),
		connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	requireActionRefusal(t, call(worker.agent, levelFull, actionKey(t)), connect.CodeFailedPrecondition, "The level is above the lead's.")
	if err := call(lead.agent, levelAsk); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A call without a request key returned %v, want invalid_argument.", connect.CodeOf(err))
	}
	key := actionKey(t)
	requireActionReply(t, call(lead.agent, levelAsk, key))
	requireActionReply(t, call(lead.agent, levelAsk, key))
	if count := f.levelCommandCount(t); count != 2 {
		t.Errorf("The lowering and its repeat queued %d SetLevel commands, want 2: the lead's and the worker's.", count)
	}
	if record := f.record(t, lead.agent); record.GetRequestedLevel() != levelAsk {
		t.Error("The routed lowering did not store the lead's requested level.")
	}
}

// startedWorker starts a worker and applies its start report, so that it is working.
func (f *workersFixture) startedWorker(t *testing.T, request WorkerStart) reportLead {
	t.Helper()
	started, err := f.start(t, request)
	if err != nil {
		t.Fatalf("The worker could not be started: %v", err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	return worker
}

// levelCommands returns the newest SetLevel command of each agent, with the identifier that Link
// gave it.
func (f *workersFixture) levelCommands(t *testing.T) map[string]*linkv1.Command {
	t.Helper()
	return f.levelCommandsOn(t, f.connected)
}

// levelCommandsOn returns the newest SetLevel command of each agent queued on the machine.
func (f *workersFixture) levelCommandsOn(t *testing.T, machine string) map[string]*linkv1.Command {
	t.Helper()
	const stored = `FROM link_commands WHERE machine_id = $1 AND action = 'set_level' ORDER BY seq`
	ids := storetest.Rows[string](t, f.observer, "SELECT id "+stored, machine)
	payloads := storetest.Rows[[]byte](t, f.observer, "SELECT payload "+stored, machine)
	if len(ids) != len(payloads) {
		t.Fatal("The SetLevel commands changed while the fixture read them.")
	}
	found := map[string]*linkv1.Command{}
	for i, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil || command.GetSetLevel() == nil {
			t.Fatal("A stored SetLevel command could not be decoded.")
		}
		command.Id = ids[i]
		found[command.GetSetLevel().GetAgentId()] = command
	}
	return found
}

func (f *workersFixture) levelCommandCount(t *testing.T) int {
	t.Helper()
	return storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'set_level'", f.connected)
}

// settleLevel applies the outcome of a SetLevel command, as Link's machine-locked settlement does.
func (f *workersFixture) settleLevel(t *testing.T, command *linkv1.Command, outcome link.SettlementOutcome) {
	t.Helper()
	f.settleLevelOn(t, f.connected, command, outcome)
}

// settleLevelOn applies the outcome of a SetLevel command of the machine under its lock.
func (f *workersFixture) settleLevelOn(t *testing.T, machine string, command *linkv1.Command, outcome link.SettlementOutcome) {
	t.Helper()
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleLevel(ctx, tx, link.Settlement{MachineID: machine, Command: command, Outcome: outcome})
	})
}

func (f *workersFixture) effectiveLevel(t *testing.T, agentID string) webv1.PermissionLevel {
	t.Helper()
	var level webv1.PermissionLevel
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		var err error
		level, err = EffectiveLevel(ctx, tx, agentID)
		return err
	})
	return level
}

func (f *workersFixture) requireLevelNote(t *testing.T, agentID string, note webv1.ThreadNoteKind) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT note_kind = $2 FROM thread_items WHERE agent_id = $1 ORDER BY number DESC LIMIT 1`, agentID, int32(note)) {
		t.Errorf("The last item of agent %s is not the note %v.", agentID, note)
	}
}

// TestTeamLeadWorkersFollowLevel lowers a project lead whose team lead started a builder, and
// then the team lead itself. Each lowering reaches, in the same write, every agent below the
// lowered one: the team lead's builder gets SetLevel and its effective level follows at once.
func TestTeamLeadWorkersFollowLevel(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	setLevel := func(agentID string, level webv1.PermissionLevel) {
		t.Helper()
		requireActionReply(t, f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.setAgentLevel(ctx, tx, agentID, level)
		}))
	}
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("The project lead could not start a team lead: %v", err)
	}
	teamLead := f.workerReport(t, started)
	report := teamLead.started(teamLead.run)
	report.WorktreePath = proto.String("/workspace/worktrees/" + teamLead.agent)
	f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, teamLead.machine, report)
	})
	builder := f.startedWorker(t, WorkerStart{LeadID: teamLead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	requireLowered := func(level webv1.PermissionLevel, agents ...string) {
		t.Helper()
		commands := f.levelCommands(t)
		for _, agent := range agents {
			if command := commands[agent].GetSetLevel(); command.GetLevel() != linkv1.PermissionLevel(linkv1.PermissionLevel_value[level.String()]) {
				t.Errorf("Agent %s has the SetLevel %v, want %v.", agent, command.GetLevel(), level)
			}
			if record := f.record(t, agent); record.RequestedLevel == nil || record.GetRequestedLevel() != level {
				t.Errorf("Agent %s shows requested level %v, want %v.", agent, record.RequestedLevel, level)
			}
			if got := f.effectiveLevel(t, agent); got != level {
				t.Errorf("The effective level of agent %s is %v, want %v.", agent, got, level)
			}
		}
	}

	setLevel(lead.agent, levelAsk)
	requireLowered(levelAsk, lead.agent, teamLead.agent, builder.agent)
	setLevel(teamLead.agent, levelReadOnly)
	requireLowered(levelReadOnly, teamLead.agent, builder.agent)
	if got := f.levelCommandCount(t); got != 5 {
		t.Errorf("The two lowerings queued %d SetLevel commands, want 5.", got)
	}
}
