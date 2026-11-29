package link

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type settlementHook = func(context.Context, *store.Tx, Settlement) error

func sprintFiveRegistrationParts() (agents, projects PartHooks) {
	settle := func(context.Context, *store.Tx, Settlement) error { return nil }
	report := func(context.Context, *store.Tx, string, *linkv1.Event) error { return nil }
	agents = PartHooks{
		CommandSettled: map[CommandKind]settlementHook{
			CommandStartAgent: settle, CommandPrompt: settle, CommandCancelTurn: settle,
			CommandStopAgent: settle, CommandDescribeHarness: settle,
		},
		ReportApplied: map[ReportKind]reportHook{
			ReportAgentStarted: report, ReportAgentStartFailed: report, ReportThreadOutput: report,
			ReportTurnEnded: report, ReportAgentEnded: report, ReportHarnessDescribed: report,
			ReportHarnessesFound: report,
		},
		AgentStartsApplied: sprintFiveAgentsInventory,
		AllowAgentStart:    sprintFiveCleanupClear,
	}
	projects = PartHooks{
		CommandSettled: map[CommandKind]settlementHook{
			CommandMakeRepository: settle, CommandLookAtFolder: settle,
		},
		ReportApplied:      map[ReportKind]reportHook{ReportRepositoryMade: report, ReportFolderSeen: report},
		AgentStartsApplied: sprintFiveProjectsInventory,
	}
	return agents, projects
}

func registerSprintFiveTestParts(t *testing.T, state *State, parts ...PartHooks) {
	t.Helper()
	for _, part := range parts {
		if err := state.RegisterPart(part); err != nil {
			t.Fatal("The fixture could not register its part.")
		}
	}
}

func TestSprintFivePartRegistration(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind CommandKind
	}{
		{"StartAgent", CommandStartAgent}, {"Prompt", CommandPrompt}, {"CancelTurn", CommandCancelTurn},
		{"StopAgent", CommandStopAgent}, {"DescribeHarness", CommandDescribeHarness},
		{"MakeRepository", CommandMakeRepository}, {"LookAtFolder", CommandLookAtFolder},
	} {
		t.Run("MissingSettlement/"+tc.name, func(t *testing.T) {
			agents, projects := sprintFiveRegistrationParts()
			delete(agents.CommandSettled, tc.kind)
			delete(projects.CommandSettled, tc.kind)
			requireSprintFiveSealRefused(t, agents, projects)
		})
	}
	for _, tc := range []struct {
		name string
		kind ReportKind
	}{
		{"AgentStarted", ReportAgentStarted}, {"AgentStartFailed", ReportAgentStartFailed},
		{"ThreadOutput", ReportThreadOutput}, {"TurnEnded", ReportTurnEnded}, {"AgentEnded", ReportAgentEnded},
		{"HarnessDescribed", ReportHarnessDescribed}, {"RepositoryMade", ReportRepositoryMade},
		{"FolderSeen", ReportFolderSeen}, {"HarnessesFound", ReportHarnessesFound},
	} {
		t.Run("MissingReport/"+tc.name, func(t *testing.T) {
			agents, projects := sprintFiveRegistrationParts()
			delete(agents.ReportApplied, tc.kind)
			delete(projects.ReportApplied, tc.kind)
			requireSprintFiveSealRefused(t, agents, projects)
		})
	}
	for _, tc := range []struct {
		name   string
		change func(agents, projects *PartHooks)
	}{
		{"NilSettlement", func(agents, _ *PartHooks) { agents.CommandSettled[CommandPrompt] = nil }},
		{"NilReport", func(_, projects *PartHooks) { projects.ReportApplied[ReportRepositoryMade] = nil }},
		{"MissingAgentsInventory", func(agents, _ *PartHooks) { agents.AgentStartsApplied = nil }},
		{"MissingProjectsInventory", func(_, projects *PartHooks) { projects.AgentStartsApplied = nil }},
		{"MissingCleanupProvider", func(agents, _ *PartHooks) { agents.AllowAgentStart = nil }},
		{"ProjectsProvidesCleanup", func(agents, projects *PartHooks) {
			projects.AllowAgentStart, agents.AllowAgentStart = agents.AllowAgentStart, nil
		}},
		{"ProjectsOwnsAgentReport", func(agents, projects *PartHooks) {
			projects.ReportApplied[ReportAgentEnded] = agents.ReportApplied[ReportAgentEnded]
			delete(agents.ReportApplied, ReportAgentEnded)
		}},
		{"AgentsOwnsCreationSettlement", func(agents, projects *PartHooks) {
			agents.CommandSettled[CommandMakeRepository] = projects.CommandSettled[CommandMakeRepository]
			delete(projects.CommandSettled, CommandMakeRepository)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agents, projects := sprintFiveRegistrationParts()
			tc.change(&agents, &projects)
			requireSprintFiveSealRefused(t, agents, projects)
		})
	}
	t.Run("ReversedParticipants", func(t *testing.T) {
		agents, projects := sprintFiveRegistrationParts()
		requireSprintFiveSealRefused(t, projects, agents)
	})
	t.Run("ExtraInventoryParticipant", func(t *testing.T) {
		agents, projects := sprintFiveRegistrationParts()
		requireSprintFiveSealRefused(t, agents, projects, PartHooks{AgentStartsApplied: sprintFiveProjectsInventory})
	})
	t.Run("CompleteThenFrozen", testSprintFiveSealedRegistration)
	t.Run("FailedRegistrationIsAtomic", testSprintFiveFailedRegistrationAtomic)
}

func requireSprintFiveSealRefused(t *testing.T, parts ...PartHooks) {
	t.Helper()
	state := NewState(nil, nil, nil)
	registerSprintFiveTestParts(t, state, parts...)
	if err := state.SealSprintFiveParts(); err == nil {
		t.Error("The startup seal accepted an incomplete or misassigned owner set.")
	}
}

func testSprintFiveSealedRegistration(t *testing.T) {
	state := NewState(nil, nil, nil)
	agents, projects := sprintFiveRegistrationParts()
	registerSprintFiveTestParts(t, state, agents, projects)
	if err := state.SealSprintFiveParts(); err != nil {
		t.Fatal("The startup seal refused the complete ordered owner set.")
	}
	called := false
	extra := PartHooks{StreamAdmitted: func(context.Context, *store.Tx, Admission) error {
		called = true
		return nil
	}}
	if err := NewState(nil, nil, nil).RegisterPart(extra); err != nil {
		t.Fatal("The same lifecycle hook could not register on an unsealed state.")
	}
	if err := state.RegisterPart(extra); err == nil {
		t.Error("Link accepted new routes after sealing the owner set.")
	}
	if err := state.dispatchAdmission(t.Context(), nil, Admission{}); err != nil || called {
		t.Error("The attempted registration changed a sealed owner set.")
	}
}

func testSprintFiveFailedRegistrationAtomic(t *testing.T) {
	for _, conflict := range []string{"Settlement", "Report", "Provider"} {
		t.Run(conflict, func(t *testing.T) {
			state := NewState(nil, nil, nil)
			agents, projects := sprintFiveRegistrationParts()
			registerSprintFiveTestParts(t, state, agents)
			rejected := projects
			rejected.CommandSettled = maps.Clone(projects.CommandSettled)
			rejected.ReportApplied = maps.Clone(projects.ReportApplied)
			called := false
			rejected.StreamAdmitted = func(context.Context, *store.Tx, Admission) error {
				called = true
				return nil
			}
			switch conflict {
			case "Settlement":
				rejected.CommandSettled[CommandPrompt] = agents.CommandSettled[CommandPrompt]
			case "Report":
				rejected.ReportApplied[ReportAgentEnded] = agents.ReportApplied[ReportAgentEnded]
			case "Provider":
				rejected.AllowAgentStart = sprintFiveCleanupClear
			}
			if err := state.RegisterPart(rejected); err == nil {
				t.Error("The registration accepted a duplicate owner.")
			}
			if err := state.dispatchAdmission(t.Context(), nil, Admission{}); err != nil || called {
				t.Error("The rejected registration installed part of its new routes.")
			}
			registerSprintFiveTestParts(t, state, projects)
			if err := state.SealSprintFiveParts(); err != nil {
				t.Error("A rejected duplicate prevented the complete owner set from sealing.")
			}
		})
	}
}

func TestSprintFiveMissingOwnerRollsBack(t *testing.T) {
	t.Run("OrdinaryReport", testMissingOrdinaryReportOwner)
	t.Run("ImmediateSettlement", testMissingImmediateSettlementOwner)
	t.Run("CoveredSettlement", testMissingCoveredSettlementOwner)
	t.Run("AgentsInventory", func(t *testing.T) { testInventoryOwnerWrite(t, "agents", false) })
	t.Run("ProjectsInventory", func(t *testing.T) { testInventoryOwnerWrite(t, "projects", false) })
	t.Run("CallbackError", func(t *testing.T) { testInventoryOwnerWrite(t, "", true) })
	t.Run("CompleteOwners", func(t *testing.T) { testInventoryOwnerWrite(t, "", false) })
	t.Run("StandaloneScanObserverIsOptional", testStandaloneScanObserverOptional)
}

func testStandaloneScanObserverOptional(t *testing.T) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "standalone scan")
	f.approve(t, m.ID)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	event := numberedReport(&linkv1.Event{Report: &linkv1.Event_HarnessesFound{
		HarnessesFound: &linkv1.HarnessesFound{},
	}}, 1)
	sendInventoryEvent(t, peer, event, 1)
	if !f.current(t, m.ID).HarnessesReceived || !storetest.Scalar[bool](t, f.obs,
		"SELECT harnesses_scanned FROM machines WHERE id=$1", m.ID) {
		t.Error("The standalone scan did not update Machines and presence without a scan observer.")
	}
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
}

func requireUnacknowledgedOwnerWrite(t *testing.T, peer *openClientStream, event *linkv1.Event) {
	t.Helper()
	sendHandshake(t, peer, eventFrame(event))
	frame, err := peer.Receive()
	var status *connect.Error
	if frame != nil || !errors.As(err, &status) || status.Code() != connect.CodeUnavailable ||
		status.Message() != errDatabaseUnavailable.Error() {
		t.Error("The rejected event did not close with the fixed Link failure and no acknowledgement.")
	}
}

func testMissingOrdinaryReportOwner(t *testing.T) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "missing report owner")
	f.approve(t, m.ID)
	agents, projects := sprintFiveRegistrationParts()
	delete(agents.ReportApplied, ReportThreadOutput)
	registerSprintFiveTestParts(t, f.state, agents, projects)
	peer, _ := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	head := f.head(t)
	requireUnacknowledgedOwnerWrite(t, peer, numberedReport(threadTextReport(0, "fixture output"), 1))
	if eventMark(t, f.presenceFixture, m.ID) != 0 {
		t.Error("The report without an owner advanced the durable event mark.")
	}
	f.requireSaved(t, head)
}

func testMissingImmediateSettlementOwner(t *testing.T) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "missing immediate settlement owner")
	f.approve(t, m.ID)
	agents, projects := sprintFiveRegistrationParts()
	delete(agents.CommandSettled, CommandPrompt)
	registerSprintFiveTestParts(t, f.state, agents, projects)
	_, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	prompt := sprintFiveActionCases()[1]
	row := seedSettlementCommand(t, f.presenceFixture, m.ID, stream, prompt.action, time.Hour)
	head := f.head(t)
	result := &linkv1.CommandResult{CommandId: row.id, Attempt: 1, Outcome: prompt.result}
	if err := f.state.AcceptResult(t.Context(), m.ID, stream, result); err == nil {
		t.Error("An immediately covered command result without a settlement owner did not fail.")
	}
	if !hasSettlementStage(t, f.presenceFixture, row.id, "", 0) {
		t.Error("The rejected result changed the live ledger row.")
	}
	f.requireSaved(t, head)
}

func testMissingCoveredSettlementOwner(t *testing.T) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "missing covered settlement owner")
	f.approve(t, m.ID)
	agents, projects := sprintFiveRegistrationParts()
	delete(agents.CommandSettled, CommandPrompt)
	newInventoryJournal(t, f.presenceFixture)
	agents.AgentStartsApplied = journalInventoryHook("agents", nil)
	projects.AgentStartsApplied = journalInventoryHook("projects", nil)
	registerSprintFiveTestParts(t, f.state, agents, projects)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	prompt := sprintFiveActionCases()[1]
	row := seedSettlementCommand(t, f.presenceFixture, m.ID, stream, prompt.action, time.Hour)
	result := &linkv1.CommandResult{CommandId: row.id, Attempt: 1, Outcome: prompt.result, LastEventNumber: 1}
	if err := f.state.AcceptResult(t.Context(), m.ID, stream, result); err != nil ||
		!hasSettlementStage(t, f.presenceFixture, row.id, string(prompt.outcome), 1) {
		t.Fatal("The fixture could not stage the result before its covering event.")
	}

	head := f.head(t)
	requireUnacknowledgedOwnerWrite(t, peer, inventoryEvent(1))
	if !hasSettlementStage(t, f.presenceFixture, row.id, string(prompt.outcome), 1) {
		t.Error("The covering event settled a result without its owner.")
	}
	requireRejectedInventoryWrite(t, f.presenceFixture, m.ID, stream, head)
}

func requireRejectedInventoryWrite(t *testing.T, f *presenceFixture, machine, stream string, head int64) {
	t.Helper()
	if eventMark(t, f, machine) != 0 {
		t.Error("The rejected inventory advanced the durable event mark.")
	}
	requireInventoryRow(t, f, machine, stream, 0, false)
	requireInventorySteps(t, f, machine)
	if f.head(t) != head {
		t.Error("The rejected inventory committed feed references or woke the outbox.")
	}
}

func testInventoryOwnerWrite(t *testing.T, missing string, callbackError bool) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory owner write")
	f.approve(t, m.ID)
	agents, projects := sprintFiveRegistrationParts()
	newInventoryJournal(t, f.presenceFixture)
	agents.AgentStartsApplied = journalInventoryHook("agents", nil)
	abort := store.NewDomainError("The fixture rejected the Projects inventory write.")
	callbackEntered := false
	projects.AgentStartsApplied = journalInventoryHook("projects", func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
		callbackEntered = true
		if callbackError {
			return abort
		}
		return nil
	})
	switch missing {
	case "agents":
		agents.AgentStartsApplied = nil
	case "projects":
		projects.AgentStartsApplied = nil
	}
	registerSprintFiveTestParts(t, f.state, agents, projects)
	_, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	start := sprintFiveActionCases()[0]
	now := storetest.Scalar[time.Time](t, f.obs, "SELECT clock_timestamp()")
	row := seedClaimRow(t, f.presenceFixture, m.ID, start.action, now.Add(time.Hour))
	pending := deliveryRow{id: row.id, label: "queued start"}
	cursor := new(commandCursor)

	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	if claimAt(t, f.presenceFixture, m.ID, stream, cursor) != nil {
		t.Error("Link claimed an existing start before valid inventory.")
	}
	requireDeliveryUnoffered(t, f.presenceFixture, "before inventory", pending)
	head := f.head(t)
	acks := 0
	// Use the service dispatcher with an acknowledgement observer so the welcomed handle stays live.
	// This allows the same cursor and storage gate to be checked after dispatch returns.
	mark, err := f.svc.dispatch(t.Context(), m.ID, stream, receivedFrame{request: eventFrame(inventoryEvent(1))},
		func(frame *linkv1.OpenResponse) error {
			if frame.GetEventAck() == nil || frame.GetEventAck().Through != 1 {
				t.Error("The inventory dispatcher offered a response other than its expected acknowledgement.")
			}
			acks++
			return nil
		})
	if missing == "" && !callbackError {
		if err != nil || mark != 1 || acks != 1 || !callbackEntered {
			t.Error("The complete owner set did not apply and acknowledge the current inventory.")
		}
		requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
		requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, true)
		requireInventoryWake(t, f.presenceFixture, head, m.ID)
		if eventMark(t, f.presenceFixture, m.ID) != 1 {
			t.Error("The inventory acknowledgement did not match the committed event mark.")
		}
		requireInventoryReady(t, f.presenceFixture, m.ID, true)
		row.requireFrame(t, claimAt(t, f.presenceFixture, m.ID, stream, cursor), 1)
		enqueueDelivery(t, f, m.ID, "fresh start after valid inventory", start.action, start.ttl)
		return
	}

	if err == nil || mark != 0 || acks != 0 {
		t.Error("The incomplete or failed inventory write did not return an error before acknowledgement.")
	}
	if callbackError && (!callbackEntered || !errors.Is(err, abort)) {
		t.Error("The Projects callback did not report its own failure after writing its marker.")
	}
	requireRejectedInventoryWrite(t, f.presenceFixture, m.ID, stream, head)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	if claimAt(t, f.presenceFixture, m.ID, stream, cursor) != nil {
		t.Error("Link claimed a queued start after rejecting the inventory write.")
	}
	requireDeliveryUnoffered(t, f.presenceFixture, "after the rejected inventory", pending)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
}
