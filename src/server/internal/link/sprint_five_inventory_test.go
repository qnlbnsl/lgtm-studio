package link

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func inventoryEvent(number uint64, starts ...*linkv1.HeldAgentStart) *linkv1.Event {
	return numberedReport(&linkv1.Event{
		Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{Starts: starts}},
	}, number)
}

func inventoryEntries(count int) []*linkv1.HeldAgentStart {
	entries := make([]*linkv1.HeldAgentStart, count)
	for i := range entries {
		entries[i] = &linkv1.HeldAgentStart{
			AgentId: fmt.Sprintf("019abcde-0010-7000-8000-%012x", i),
			StartId: fmt.Sprintf("019abcde-0020-7000-8000-%012x", i),
			RunId:   reportProducerID, ProcessAlive: i%2 == 0,
		}
	}
	return entries
}

func openInventoryPeer(t *testing.T, f *handshakeFixture, wire linkv1connect.LinkServiceClient,
	machine string, key ed25519.PrivateKey, run string, first, acknowledged, last, mark uint64,
) (*openClientStream, string) {
	t.Helper()
	// Backlog setup can outlive the ordinary handshake fixture's runner deadline.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	peer := wire.Open(ctx)
	t.Cleanup(func() {
		cancel()
		_ = peer.CloseRequest()
		_ = peer.CloseResponse()
	})
	hello := helloFrame(machine, LinkRevision, 1)
	hello.GetHello().RunId = run
	hello.GetHello().FirstEventNumber = first
	hello.GetHello().AcknowledgedEventNumber = acknowledged
	hello.GetHello().LastEventNumber = last
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	requireAdmissionWelcome(t, peer, mark)
	stream := storetest.Scalar[string](t, f.obs, "SELECT stream_id FROM link_connections WHERE machine_id=$1", machine)
	awaitHeld(t, f.hub, machine, stream)
	return peer, stream
}

func inventoryWire(t *testing.T, f *handshakeFixture) linkv1connect.LinkServiceClient {
	t.Helper()
	return steadyWire(t, f, streamTestOptions{controls: newSteadyClock().controls(), timeout: time.Minute})
}

func sendInventoryEvent(t *testing.T, peer *openClientStream, event *linkv1.Event, mark uint64) {
	t.Helper()
	sendHandshake(t, peer, eventFrame(event))
	requireEventAck(t, peer, mark)
}

func requireInventoryRow(t *testing.T, f *presenceFixture, machine, stream string, cutoff uint64, ready bool) {
	t.Helper()
	var gotCutoff uint64
	var gotReady, gotRoot bool
	err := f.obs.QueryRow(t.Context(), `SELECT fresh_report_after, agent_starts_received, repository_root_received
		FROM link_connections WHERE machine_id=$1 AND stream_id=$2`, machine, stream).Scan(&gotCutoff, &gotReady, &gotRoot)
	if err != nil {
		t.Fatal("The observer could not read the current inventory fence.")
	}
	if gotCutoff != cutoff || gotReady != ready || gotRoot {
		t.Errorf("The saved cutoff, inventory bit and root bit were %d, %t and %t. Want %d, %t and false.",
			gotCutoff, gotReady, gotRoot, cutoff, ready)
	}
}

func requireInventoryReady(t *testing.T, f *presenceFixture, machine string, want bool) {
	t.Helper()
	var got bool
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine); err != nil {
			return err
		}
		var err error
		got, err = f.state.AllowAgentStart(ctx, tx, machine)
		return err
	})
	if err != nil || got != want {
		t.Errorf("The locked readiness read must return %t without an error.", want)
	}
}

func requireInventoryStartRefused(t *testing.T, f *presenceFixture, machine string, want error) {
	t.Helper()
	head := f.head(t)
	rows := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM link_commands WHERE machine_id=$1", machine)
	start := sprintFiveActionCases()[0]
	var id string
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine); err != nil {
			return err
		}
		var err error
		id, err = f.state.EnqueueCommand(ctx, tx, machine, start.action, start.ttl)
		return err
	})
	if !errors.Is(err, want) || id != "" {
		t.Error("The direct start enqueue did not return the expected refusal with an empty command identifier.")
	}
	if storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM link_commands WHERE machine_id=$1", machine) != rows {
		t.Error("A refused start changed the command ledger.")
	}
	requirePartOutboxWakes(t, f, head, machine, 0)
}

func requireInventoryWake(t *testing.T, f *presenceFixture, head int64, machine string) {
	t.Helper()
	if got := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM feed WHERE position>$1
		AND topic='machine_outbox' AND scope='' AND key=$2 AND change='saved'`, head, machine); got != 1 {
		t.Errorf("The inventory write committed %d outbox wakes. Want one.", got)
	}
}

func newInventoryJournal(t *testing.T, f *presenceFixture) {
	t.Helper()
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_inventory_journal (
		ordinal bigint GENERATED ALWAYS AS IDENTITY,
		machine_id text NOT NULL, step text NOT NULL, payload bytea, refresh boolean NOT NULL)`)
}

func recordInventoryStep(ctx context.Context, tx *store.Tx, machine, step string, payload []byte) error {
	_, err := tx.Exec(ctx, "INSERT INTO fixture_inventory_journal (machine_id, step, payload, refresh) VALUES ($1, $2, $3, $4)",
		machine, step, payload, UseFeedRefresh(ctx))
	return err
}

type inventoryHook = func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error

func journalInventoryHook(step string, next inventoryHook) inventoryHook {
	return func(ctx context.Context, tx *store.Tx, machine string, inventory *linkv1.AgentStarts) error {
		wire, err := proto.Marshal(inventory)
		if err != nil {
			return store.NewDomainError("The inventory callback received an unencodable snapshot.")
		}
		if err := recordInventoryStep(ctx, tx, machine, step, wire); err != nil {
			return err
		}
		if next != nil {
			return next(ctx, tx, machine, inventory)
		}
		return nil
	}
}

func registerInventoryJournal(t *testing.T, f *handshakeFixture, provider func(context.Context, *store.Tx, string) (bool, error)) {
	t.Helper()
	newInventoryJournal(t, f.presenceFixture)
	registerFolderPart(t, f, PartHooks{AllowAgentStart: provider, InventoryRole: InventoryAgents, AgentStartsApplied: journalInventoryHook("agents", nil)})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: journalInventoryHook("projects", nil)})
}

func requireInventorySteps(t *testing.T, f *presenceFixture, machine string, want ...string) {
	t.Helper()
	got := storetest.Rows[string](t, f.obs,
		"SELECT step FROM fixture_inventory_journal WHERE machine_id=$1 ORDER BY ordinal", machine)
	if !slices.Equal(got, want) {
		t.Errorf("The fixture observed steps %v. Want %v.", got, want)
	}
}

func TestSprintFiveInventoryCommit(t *testing.T) {
	t.Parallel()
	t.Run("UnreportedEnqueue", testInventoryUnreportedEnqueue)
	t.Run("HelloCutoffAndOrdering", testInventoryHelloCutoff)
	t.Run("WelcomeCutoff", testInventoryWelcomeCutoff)
	t.Run("ValidationAndApproval", testInventoryValidation)
	t.Run("HookRollback", testInventoryHookRollback)
	t.Run("CommitSeam", testInventoryCommitSeam)
	t.Run("CleanupProvider", testInventoryCleanupProvider)
	t.Run("CoveredSettlementRollback", testInventoryCoveredSettlementRollback)
	t.Run("IdentifierOrders", testInventoryIdentifierOrders)
}

func testInventoryUnreportedEnqueue(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "start before inventory")
	f.approve(t, m.ID)
	var calls atomic.Int32
	registerInventoryJournal(t, f, func(context.Context, *store.Tx, string) (bool, error) {
		calls.Add(1)
		return true, nil
	})
	openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	if calls.Load() != 0 {
		t.Error("The readiness checks called the cleanup provider before fresh inventory.")
	}
}

func testInventoryHelloCutoff(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory Hello cutoff")
	f.approve(t, m.ID)
	newInventoryJournal(t, f.presenceFixture)
	prompt := sprintFiveActionCases()[1]
	newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{
		AllowAgentStart: sprintFiveCleanupClear,
		RunChanged: func(ctx context.Context, tx *store.Tx, change RunChange) error {
			return recordInventoryStep(ctx, tx, change.MachineID, "promotion", nil)
		},
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: journalInventoryHook("agents", nil),
	}, func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		return recordInventoryStep(ctx, tx, settlement.MachineID, "result", nil)
	})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: journalInventoryHook("projects", inventoryBitAlreadyOpen)})
	wire := inventoryWire(t, f)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, fixtureStreamID(t), 2, 0, 1, 0)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, false)

	// This report is contiguous and promotes the run, but its number is still retained.
	head := f.head(t)
	sendInventoryEvent(t, peer, inventoryEvent(1, inventoryEntries(1)...), 1)
	requireInventorySteps(t, f.presenceFixture, m.ID, "promotion")
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, false)
	f.requireSaved(t, head, m.ID)

	row := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, prompt, 2)
	head = f.head(t)
	report := inventoryEvent(2)
	sendInventoryEvent(t, peer, report, 2)
	requireInventorySteps(t, f.presenceFixture, m.ID, "promotion", "agents", "projects", "result")
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	mark := uint64(2)
	requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id,
		sprintFiveHistoryEffect{outcome: prompt.outcome, refresh: true, mark: mark}, &mark)
	requireInventoryWake(t, f.presenceFixture, head, m.ID)
	head = f.head(t)
	sendInventoryEvent(t, peer, report, 2)
	f.requireSaved(t, head)
	sendInventoryEvent(t, peer, inventoryEvent(3, inventoryEntries(1)...), 3)
	requireInventorySteps(t, f.presenceFixture, m.ID, "promotion", "agents", "projects", "result")
	f.requireSaved(t, head, m.ID)
}

// inventoryBitAlreadyOpen checks the survival design's order: the inventory's write opens the start
// gate before the inventory hooks, so that a hook may enqueue the automatic resumes of its agents.
func inventoryBitAlreadyOpen(ctx context.Context, tx *store.Tx, machine string, _ *linkv1.AgentStarts) error {
	var ready bool
	if err := tx.QueryRow(ctx, "SELECT agent_starts_received FROM link_connections WHERE machine_id=$1", machine).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return store.NewDomainError("The inventory bit was still closed when the Projects callback ran.")
	}
	return nil
}

func testInventoryWelcomeCutoff(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory Welcome cutoff")
	f.approve(t, m.ID)
	registerInventoryJournal(t, f, sprintFiveCleanupClear)
	seedAdmissionMark(t, f, m.ID, 3)
	wire := inventoryWire(t, f)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, fixtureStreamID(t), 1, 0, 1, 3)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 3, false)
	sendInventoryEvent(t, peer, inventoryEvent(3), 3)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	sendInventoryEvent(t, peer, inventoryEvent(4), 4)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 3, true)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
}

func testInventoryValidation(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "waiting inventory")
	registerInventoryJournal(t, f, sprintFiveCleanupClear)
	wire := inventoryWire(t, f)
	// Preload the flags so a waiting replacement proves both are cleared.
	run := fixtureStreamID(t)
	_, previous := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 0, 0)
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET agent_starts_received=true, repository_root_received=true WHERE machine_id=$1", m.ID)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 1, 0)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, false)
	head := f.head(t)
	sendInventoryEvent(t, peer, inventoryEvent(1), 1)
	sendInventoryEvent(t, peer, inventoryEvent(2), 2)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	f.requireSaved(t, head, m.ID, m.ID)
	f.approve(t, m.ID)
	stale, err := f.state.ApplyEvent(t.Context(), m.ID, previous, inventoryEvent(3))
	if !errors.Is(err, ErrNotCurrent) || stale.Applied || eventMark(t, f.presenceFixture, m.ID) != 2 {
		t.Error("A stale inventory advanced the event mark or escaped the current-stream check.")
	}

	cases := []struct {
		name   string
		change func([]*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart
	}{
		{"nil entry", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { s[0] = nil; return s }},
		{"bad agent", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { s[0].AgentId = ""; return s }},
		{"bad start", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart {
			s[0].StartId = strings.ToUpper(s[0].StartId)
			return s
		}},
		{"bad producing run", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { s[0].RunId = "unknown"; return s }},
		{"unsorted", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { slices.Reverse(s); return s }},
		{"duplicate start", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { s[1].StartId = s[0].StartId; return s }},
		{"duplicate agent", func(s []*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart { s[1].AgentId = s[0].AgentId; return s }},
		{"too many entries", func([]*linkv1.HeldAgentStart) []*linkv1.HeldAgentStart {
			return inventoryEntries(agentcapacity.Max + 1)
		}},
	}
	mark := uint64(2)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the machine fixture and its state.
			mark++
			event := inventoryEvent(mark, tc.change(inventoryEntries(2))...)
			// A nil entry is represented as an empty entry on the wire.
			if tc.name == "nil entry" || tc.name == "too many entries" {
				applySprintFiveHistoryEvent(t, f.presenceFixture, m.ID, stream, event)
			} else {
				sendInventoryEvent(t, peer, event, mark)
			}
			requireInventorySteps(t, f.presenceFixture, m.ID)
			requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, false)
		})
	}

	mark++
	applySprintFiveHistoryEvent(t, f.presenceFixture, m.ID, stream, paddedInventory(t, mark, agentcapacity.InventoryEventBytes+1))
	requireInventorySteps(t, f.presenceFixture, m.ID)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, false)
	mark++
	valid := paddedInventory(t, mark, agentcapacity.InventoryEventBytes)
	applySprintFiveHistoryEvent(t, f.presenceFixture, m.ID, stream, valid)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	for _, step := range []string{"agents", "projects"} {
		payloads := storetest.Rows[[]byte](t, f.obs, "SELECT payload FROM fixture_inventory_journal WHERE step=$1", step)
		got := new(linkv1.AgentStarts)
		if len(payloads) != 1 || proto.Unmarshal(payloads[0], got) != nil || !proto.Equal(got, valid.GetAgentStarts()) {
			t.Errorf("The %s callback did not receive all held entries in order with their producing runs and liveness.", step)
		}
	}
}

func paddedInventory(t *testing.T, number uint64, size int) *linkv1.Event {
	t.Helper()
	report := inventoryEvent(number, inventoryEntries(agentcapacity.Max)...)
	tag := protowire.AppendTag(nil, 250, protowire.BytesType)
	// Both padded lengths are encoded in three bytes.
	padding := make([]byte, size-proto.Size(report)-len(tag)-3)
	report.ProtoReflect().SetUnknown(protowire.AppendBytes(tag, padding))
	if proto.Size(report) != size {
		t.Fatal("The inventory fixture did not reach its intended complete Event size.")
	}
	return report
}

func testInventoryHookRollback(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory hook rollback")
	f.approve(t, m.ID)
	newInventoryJournal(t, f.presenceFixture)
	entered := make(chan bool, 2)
	unblock, release := storetest.Signal(t)
	defer release()
	var fail atomic.Bool
	fail.Store(true)
	registerFolderPart(t, f, PartHooks{AllowAgentStart: sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: journalInventoryHook("agents", nil)})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: journalInventoryHook("projects",
		func(ctx context.Context, tx *store.Tx, machine string, report *linkv1.AgentStarts) error {
			err := inventoryBitAlreadyOpen(ctx, tx, machine, report)
			entered <- err == nil
			if !fail.CompareAndSwap(true, false) {
				return err
			}
			select {
			case <-unblock:
			case <-ctx.Done():
			}
			return store.NewDomainError("The fixture rejected the inventory after both owner writes.")
		})})
	wire := inventoryWire(t, f)
	run := fixtureStreamID(t)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 0, 0)
	head := f.head(t)
	sendHandshake(t, peer, eventFrame(inventoryEvent(1)))
	outcome := storetest.Start(t, func() openReceiveResult { return receiveOpenFrame(peer) })
	select {
	case open := <-entered:
		if !open {
			t.Error("The Projects hook observed the inventory bit still closed in the inventory's write.")
		}
	case <-outcome.Done():
		t.Fatal("The fresh inventory acknowledged before it reached the blocking Projects hook.")
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The fresh inventory did not reach the blocking Projects hook.")
	}
	// The open bit stays inside the blocked write until it commits.
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	f.requireSaved(t, head)
	release()
	if reply := outcome.Wait(t); reply.err == nil {
		t.Error("The failed inventory hook sent an acknowledgement.")
	}
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	if eventMark(t, f.presenceFixture, m.ID) != 0 {
		t.Error("The failed inventory hook advanced the event mark.")
	}
	f.requireSaved(t, head)

	replacement, next := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 1, 0)
	sendInventoryEvent(t, replacement, inventoryEvent(1), 1)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	sendInventoryEvent(t, replacement, inventoryEvent(2, inventoryEntries(1)...), 2)
	requireInventoryRow(t, f.presenceFixture, m.ID, next, 1, true)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
}

func testInventoryCommitSeam(t *testing.T) {
	t.Parallel()
	var projectsRan, seamSawProjects atomic.Bool
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: Seams{
		BeforeEventCommit: func(_ context.Context, _ string, number uint64) error {
			if number == 1 {
				seamSawProjects.Store(projectsRan.Load())
				return store.NewDomainError("The fixture rejected the applying write before commit.")
			}
			return nil
		},
	}})
	m, key := f.register(t, "inventory commit seam")
	f.approve(t, m.ID)
	newInventoryJournal(t, f.presenceFixture)
	registerFolderPart(t, f, PartHooks{AllowAgentStart: sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: journalInventoryHook("agents", nil)})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: journalInventoryHook("projects",
		func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
			projectsRan.Store(true)
			return nil
		})})
	wire := inventoryWire(t, f)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	head := f.head(t)
	sendHandshake(t, peer, eventFrame(inventoryEvent(1)))
	if _, err := peer.Receive(); err == nil {
		t.Error("The inventory write ignored the before-commit abort.")
	}
	if !seamSawProjects.Load() {
		t.Error("The before-commit seam did not run after the inventory's Projects callback.")
	}
	requireInventorySteps(t, f.presenceFixture, m.ID)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
	f.requireSaved(t, head)
	if eventMark(t, f.presenceFixture, m.ID) != 0 {
		t.Error("The inventory commit seam left an advanced mark.")
	}

	run := fixtureStreamID(t)
	next, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 1, 0)
	applySprintFiveHistoryEvent(t, f.presenceFixture, m.ID, stream, inventoryEvent(1))
	sendInventoryEvent(t, next, inventoryEvent(2), 2)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 1, true)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
}

func testInventoryCleanupProvider(t *testing.T) {
	t.Parallel()
	providerFailure := store.NewDomainError("The fixture could not read the cleanup intent.")
	for _, tc := range []struct {
		name     string
		provider func(context.Context, *store.Tx, string) (bool, error)
		want     error
	}{
		{"Missing", nil, ErrAgentStartsNotReady},
		{"False", func(context.Context, *store.Tx, string) (bool, error) { return false, nil }, ErrAgentStartsNotReady},
		{"Error", func(context.Context, *store.Tx, string) (bool, error) { return false, providerFailure }, providerFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newServerStreamFixture(t, handshakeFixtureOptions{})
			m, key := f.register(t, "inventory cleanup provider")
			f.approve(t, m.ID)
			registerInventoryJournal(t, f, tc.provider)
			peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
			sendInventoryEvent(t, peer, inventoryEvent(1), 1)
			requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, true)
			requireInventoryStartRefused(t, f.presenceFixture, m.ID, tc.want)
		})
	}
}

// testInventoryCoveredSettlementRollback fails a covered settlement once, after both inventory
// hooks ran in the fresh inventory's write (issue 1776). The write rolls back as a whole: the hooks'
// rows, the inventory bit, the mark and the wake. The prompt stays staged, and the retry settles it once.
func testInventoryCoveredSettlementRollback(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory covered settlement rollback")
	f.approve(t, m.ID)
	newInventoryJournal(t, f.presenceFixture)
	prompt := sprintFiveActionCases()[1]
	var failOnce, failed atomic.Bool
	failOnce.Store(true)
	newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{
		AllowAgentStart:    sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: journalInventoryHook("agents", nil),
	}, func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		if err := recordInventoryStep(ctx, tx, settlement.MachineID, "result", nil); err != nil {
			return err
		}
		var steps int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM fixture_inventory_journal WHERE machine_id=$1 AND step IN ('agents', 'projects')",
			settlement.MachineID).Scan(&steps); err != nil {
			return err
		}
		if steps == 2 && failOnce.CompareAndSwap(true, false) {
			failed.Store(true)
			return store.NewDomainError("The fixture's owner refused the covered settlement after both inventory hooks.")
		}
		return nil
	})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: journalInventoryHook("projects", nil)})
	wire := inventoryWire(t, f)
	run := fixtureStreamID(t)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 0, 0)
	row := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, prompt, 1)

	head := f.head(t)
	sendHandshake(t, peer, eventFrame(inventoryEvent(1, inventoryEntries(1)...)))
	if _, err := peer.Receive(); err == nil {
		t.Error("The fresh inventory acknowledged although its covered settlement failed.")
	}
	if !failed.Load() {
		t.Fatal("The covered settlement did not run after both inventory hooks.")
	}
	requireInventorySteps(t, f.presenceFixture, m.ID)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
	if eventMark(t, f.presenceFixture, m.ID) != 0 {
		t.Error("The failed covered settlement advanced the event mark.")
	}
	f.requireSaved(t, head)
	if !hasSettlementStage(t, f.presenceFixture, row.id, string(prompt.outcome), 1) {
		t.Error("The refused settlement left the prompt terminal instead of staged.")
	}
	if storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_history_effects WHERE command_id=$1", row.id) != 0 {
		t.Error("The refused settlement kept its owner's effect.")
	}

	// The retry replays number 1 on a new stream, which settles the prompt once; a later fresh
	// inventory then runs both hooks once.
	next, nextStream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 1, 0)
	sendInventoryEvent(t, next, inventoryEvent(1, inventoryEntries(1)...), 1)
	mark := uint64(1)
	requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id,
		sprintFiveHistoryEffect{outcome: prompt.outcome, mark: mark}, &mark)
	requireSettlementTerminal(t, f.presenceFixture, row.id, string(prompt.outcome))
	sendInventoryEvent(t, next, inventoryEvent(2, inventoryEntries(1)...), 2)
	requireInventorySteps(t, f.presenceFixture, m.ID, "result", "agents", "projects")
	requireInventoryRow(t, f.presenceFixture, m.ID, nextStream, 1, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
}

// testInventoryIdentifierOrders sends a valid inventory whose start identifiers ascend while its
// agent identifiers descend (issue 1776). Only the start identifiers must ascend, so the link applies
// it, and both hooks receive the entries in their original order.
func testInventoryIdentifierOrders(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory identifier orders")
	f.approve(t, m.ID)
	registerInventoryJournal(t, f, sprintFiveCleanupClear)
	entries := inventoryEntries(3)
	agents := make([]string, len(entries))
	for i, held := range entries {
		agents[len(entries)-1-i] = held.AgentId
	}
	for i := range entries {
		entries[i].AgentId = agents[i]
	}
	if entries[0].AgentId <= entries[1].AgentId || entries[0].StartId >= entries[1].StartId {
		t.Fatal("The fixture did not give the two identifiers opposite orders.")
	}
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	event := inventoryEvent(1, entries...)
	sendInventoryEvent(t, peer, event, 1)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	for _, step := range []string{"agents", "projects"} {
		payloads := storetest.Rows[[]byte](t, f.obs, "SELECT payload FROM fixture_inventory_journal WHERE step=$1", step)
		got := new(linkv1.AgentStarts)
		if len(payloads) != 1 || proto.Unmarshal(payloads[0], got) != nil || !proto.Equal(got, event.GetAgentStarts()) {
			t.Errorf("The %s callback did not receive the entries in their original order.", step)
		}
	}
}

func TestSprintFiveDisconnectedReadiness(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "disconnected inventory")
	f.approve(t, m.ID)
	registerInventoryJournal(t, f, sprintFiveCleanupClear)
	wire := inventoryWire(t, f)
	run := fixtureStreamID(t)
	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 0, 0)
	sendInventoryEvent(t, peer, inventoryEvent(1), 1)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, true)
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)

	// Leave the disconnect lane parked after the service enqueues deletion.
	if err := peer.CloseRequest(); err != nil {
		t.Fatal("The scripted machine could not end its ready stream.")
	}
	if _, err := peer.Receive(); err == nil {
		t.Error("The ended stream returned another frame.")
	}
	queue := &f.svc.streaming.cleanup
	storetest.Poll(t, "unregistration and queued deletion of the current stream", func() bool {
		queue.mu.Lock()
		_, pending := queue.pending[disconnectRequest{machineID: m.ID, streamID: stream}]
		queue.mu.Unlock()
		return pending && !f.hub.Holds(m.ID, stream)
	})
	if !storetest.Scalar[bool](t, f.obs, `SELECT agent_starts_received AND repository_root_received
		FROM link_connections WHERE machine_id=$1 AND stream_id=$2`, m.ID, stream) {
		t.Error("The ended stream did not leave a row with both previously open flags.")
	}
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)

	successor, next := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 1, 1, 1)
	requireInventoryRow(t, f.presenceFixture, m.ID, next, 1, false)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	sendInventoryEvent(t, successor, inventoryEvent(1), 1)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects")
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	sendInventoryEvent(t, successor, inventoryEvent(2), 2)
	requireInventoryRow(t, f.presenceFixture, m.ID, next, 1, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	requireInventorySteps(t, f.presenceFixture, m.ID, "agents", "projects", "agents", "projects")
}

func inventoryLostWelcome(t *testing.T, seams *Seams) (arm func(), discard func(*openClientStream)) {
	t.Helper()
	var armed atomic.Bool
	arrived := make(chan struct{}, 1)
	hold, release := storetest.Signal(t)
	seams.AfterAdmission = func(ctx context.Context, _ string) {
		if armed.CompareAndSwap(true, false) {
			arrived <- struct{}{}
			select {
			case <-hold:
			case <-ctx.Done():
			}
		}
	}
	return func() { armed.Store(true) }, func(peer *openClientStream) {
		defer release()
		storetest.Receive(t, "committed admission with Welcome still held", arrived)
		if err := peer.CloseResponse(); err != nil {
			t.Fatal("The scripted machine could not discard the held Welcome.")
		}
	}
}

func TestSprintFiveDeferredEffectsAtFreshInventory(t *testing.T) {
	t.Parallel()
	var seams Seams
	arm, discard := inventoryLostWelcome(t, &seams)
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: seams})
	m, key := f.register(t, "deferred effects at inventory")
	f.approve(t, m.ID)
	newInventoryJournal(t, f.presenceFixture)
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_inventory_deferred (
		id text PRIMARY KEY, machine_id text NOT NULL, action text NOT NULL, resolution text)`)
	prompt, creation := sprintFiveActionCases()[1], sprintFiveActionCases()[5]
	newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{
		AllowAgentStart:    sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: journalInventoryHook("liveness", nil),
		ReportApplied: map[ReportKind]reportHook{
			ReportTurnEnded: func(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
				report, target := event.GetTurnEnded(), prompt.action.GetPrompt()
				if report.GetAgentId() != target.GetAgentId() || report.GetStartId() != target.GetStartId() || report.GetTurn() != target.GetTurn() {
					return nil
				}
				_, err := tx.Exec(ctx, `UPDATE fixture_inventory_deferred SET resolution='retained report'
					WHERE machine_id=$1 AND action='prompt' AND resolution IS NULL`, machine)
				return err
			},
		},
	}, func(ctx context.Context, tx *store.Tx, result Settlement) error {
		if !result.DeferForAgentStarts {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO fixture_inventory_deferred (id, machine_id, action)
			SELECT id, machine_id, action FROM link_commands WHERE id=$1`, result.Command.GetId())
		return err
	})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: func(ctx context.Context, tx *store.Tx, machine string, _ *linkv1.AgentStarts) error {
		tag, err := tx.Exec(ctx, `UPDATE fixture_inventory_deferred SET resolution='fresh inventory'
			WHERE machine_id=$1 AND action='make_repository' AND resolution IS NULL`, machine)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return recordInventoryStep(ctx, tx, machine, "unresolved creation", nil)
	}})
	wire := inventoryWire(t, f)
	_, incumbent := openInventoryPeer(t, f, wire, m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	promptRow := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, incumbent, prompt, 1)
	creationRow := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, incumbent, creation, 2)
	run := fixtureStreamID(t)
	arm()
	discard(submitHistoryAdmission(t, f, wire, m.ID, key, run, 1, 0, 0, nil))

	rows := []claimFixtureRow{promptRow, creationRow}
	actions := []sprintFiveActionCase{prompt, creation}
	finished := make([]time.Time, len(rows))
	for i, row := range rows {
		mark := uint64(i + 1)
		requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id,
			sprintFiveHistoryEffect{outcome: actions[i].outcome, deferred: true, refresh: true}, &mark)
		finished[i] = requireSettlementTerminal(t, f.presenceFixture, row.id, string(actions[i].outcome))
	}
	if count := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_inventory_deferred WHERE resolution IS NULL"); count != 2 {
		t.Error("The repair did not save both deferred records before the lost Welcome.")
	}

	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 2, 0)
	target := prompt.action.GetPrompt()
	turn := numberedReport(&linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		AgentId: target.GetAgentId(), StartId: target.GetStartId(), RunId: reportProducerID, Turn: target.GetTurn(),
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
	}}}, 1)
	sendInventoryEvent(t, peer, turn, 1)
	sendInventoryEvent(t, peer, inventoryEvent(2), 2)
	requireInventorySteps(t, f.presenceFixture, m.ID)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 2, false)
	requireDeferredInventoryResolution(t, f, promptRow.id, "retained report")
	requireDeferredInventoryResolution(t, f, creationRow.id, "")

	sendInventoryEvent(t, peer, inventoryEvent(3), 3)
	requireInventorySteps(t, f.presenceFixture, m.ID, "liveness", "unresolved creation")
	requireDeferredInventoryResolution(t, f, promptRow.id, "retained report")
	requireDeferredInventoryResolution(t, f, creationRow.id, "fresh inventory")

	peer, _ = openInventoryPeer(t, f, wire, m.ID, key, run, 1, 3, 3, 3)
	sendInventoryEvent(t, peer, inventoryEvent(4), 4)
	requireInventorySteps(t, f.presenceFixture, m.ID, "liveness", "unresolved creation", "liveness")
	requireDeferredInventoryResolution(t, f, promptRow.id, "retained report")
	requireDeferredInventoryResolution(t, f, creationRow.id, "fresh inventory")
	for i, row := range rows {
		if got := requireSettlementTerminal(t, f.presenceFixture, row.id, string(actions[i].outcome)); !got.Equal(finished[i]) {
			t.Error("Replay or fresh inventory changed the original ledger settlement time.")
		}
	}
}

func requireDeferredInventoryResolution(t *testing.T, f *handshakeFixture, id, want string) {
	t.Helper()
	got := storetest.Scalar[string](t, f.obs, "SELECT COALESCE(resolution, '') FROM fixture_inventory_deferred WHERE id=$1", id)
	if got != want {
		t.Errorf("The deferred result resolved as %q. Want %q.", got, want)
	}
}

// inventoryTestOffers enables the real claim and handoff on demand. Item 6 owns
// testing the production writer's behavior before the inventory is accepted.
type inventoryTestOffers struct {
	*State
	open atomic.Bool
}

func (offers *inventoryTestOffers) SendNext(ctx context.Context, machine, stream string, send func(*linkv1.Command) error) (bool, error) {
	if !offers.open.Load() {
		return false, nil
	}
	command, _, err := offers.claimNext(ctx, machine, stream, &commandCursor{})
	if err != nil || command == nil {
		return false, err
	}
	return offers.sendClaimed(ctx, machine, stream, command, func(context.Context) error { return send(command) })
}

func TestSprintFiveRestoredServerStartGate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		result  linkv1.CommandOutcome
		outcome SettlementOutcome
	}{
		{"Done", linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, OutcomeDone},
		{"Expired", linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED, OutcomeExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testRestoredServerStartGate(t, tc.result, tc.outcome)
		})
	}
}

func testRestoredServerStartGate(t *testing.T, outcome linkv1.CommandOutcome, terminal SettlementOutcome) {
	var seams Seams
	arm, discard := inventoryLostWelcome(t, &seams)
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: seams})
	m, key := f.register(t, "restored server")
	other, otherKey := f.register(t, "other authenticated machine")
	f.approve(t, m.ID)
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.r.SetApproved(ctx, tx, other.ID, "Other approved machine")
	}); err != nil {
		t.Fatal("The other scripted machine could not be approved.")
	}
	offers := &inventoryTestOffers{State: f.state}
	f.svc.streaming.options.Commands = offers
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_inventory_cleanup (
		machine_id text NOT NULL, agent_id text NOT NULL, start_id text NOT NULL, command_id text NOT NULL,
		PRIMARY KEY (machine_id, start_id))`)
	held := &linkv1.HeldAgentStart{AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID}
	registerFolderPart(t, f, PartHooks{
		AllowAgentStart: func(ctx context.Context, tx *store.Tx, machine string) (bool, error) {
			var clear bool
			err := tx.QueryRow(ctx, "SELECT NOT EXISTS (SELECT FROM fixture_inventory_cleanup WHERE machine_id=$1)", machine).Scan(&clear)
			return clear, err
		},
		InventoryRole: InventoryAgents,
		AgentStartsApplied: func(ctx context.Context, tx *store.Tx, machine string, inventory *linkv1.AgentStarts) error {
			for _, entry := range inventory.GetStarts() {
				id, err := enqueueInventoryCleanup(ctx, tx, f.state, machine, entry)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO fixture_inventory_cleanup VALUES ($1, $2, $3, $4)",
					machine, entry.GetAgentId(), entry.GetStartId(), id); err != nil {
					return err
				}
			}
			return nil
		},
		CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
			CommandStopAgent: func(context.Context, *store.Tx, Settlement) error { return nil },
		},
		ReportApplied: map[ReportKind]reportHook{
			ReportAgentEnded: func(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
				report := event.GetAgentEnded()
				_, err := tx.Exec(ctx, `DELETE FROM fixture_inventory_cleanup
					WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`, machine, report.GetAgentId(), report.GetStartId())
				return err
			},
		},
	})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: sprintFiveProjectsInventory})
	seedAdmissionMark(t, f, m.ID, 1)
	wire := inventoryWire(t, f)
	run := fixtureStreamID(t)
	open := func() *openClientStream { return submitHistoryAdmission(t, f, wire, m.ID, key, run, 1, 3, 4, nil) }
	arm()
	discard(open())
	if eventMark(t, f.presenceFixture, m.ID) != 3 {
		t.Error("The lost Welcome did not leave the raised mark committed.")
	}
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)

	peer, stream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 3, 4, 3)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 4, false)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	head := f.head(t)
	sendInventoryEvent(t, peer, inventoryEvent(4, held), 4)
	if count := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_inventory_cleanup"); count != 0 {
		t.Error("Retained inventory created a cleanup intent before the fresh cutoff.")
	}
	f.requireSaved(t, head, m.ID)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	if count := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM link_commands WHERE machine_id=$1", m.ID); count != 0 {
		t.Error("The pre-inventory barriers left a stored command or claimed attempt.")
	}

	// This row represents a queued start recovered from the restored database.
	start := sprintFiveActionCases()[0]
	now := storetest.Scalar[time.Time](t, f.obs, "SELECT clock_timestamp()")
	queued := seedClaimRow(t, f.presenceFixture, m.ID, start.action, now.Add(start.ttl))
	head = f.head(t)
	sendInventoryEvent(t, peer, inventoryEvent(5, held), 5)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 4, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
	requireInventoryWake(t, f.presenceFixture, head, m.ID)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=2 AND bool_and(sent_stream_id IS NULL AND NOT handoff_started)
		FROM link_commands WHERE machine_id=$1`, m.ID) {
		t.Error("Fresh inventory did not leave the recovered start and exact cleanup stop unoffered.")
	}
	stopID := storetest.Scalar[string](t, f.obs, `SELECT command_id FROM fixture_inventory_cleanup
		WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`, m.ID, held.GetAgentId(), held.GetStartId())

	offers.open.Store(true)
	f.hub.Wake(m.ID)
	queued.requireFrame(t, requireInventoryCommand(t, peer), 1)
	stop := requireInventoryCommand(t, peer)
	if stop.GetId() != stopID || stop.GetAttempt() != 1 ||
		stop.GetStopAgent().GetAgentId() != held.GetAgentId() || stop.GetStopAgent().GetStartId() != held.GetStartId() {
		t.Error("The next frame did not deliver the committed stop for the exact held start.")
	}
	sendHandshake(t, peer, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{
		CommandResult: settlementFrame(stopID, 1, outcome, 5),
	}})
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	requireSettlementTerminal(t, f.presenceFixture, stopID, string(terminal))
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)

	ended := func(number uint64, startID string) *linkv1.Event {
		return numberedReport(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: held.GetAgentId(), StartId: startID, RunId: run,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}}, number)
	}
	sendInventoryEvent(t, peer, ended(6, fixtureStreamID(t)), 6)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)
	foreign, _ := openInventoryPeer(t, f, wire, other.ID, otherKey, fixtureStreamID(t), 1, 0, 0, 0)
	sendInventoryEvent(t, foreign, ended(1, held.GetStartId()), 1)
	requireInventoryStartRefused(t, f.presenceFixture, m.ID, ErrAgentStartsNotReady)

	sendInventoryEvent(t, peer, ended(7, held.GetStartId()), 7)
	if count := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_inventory_cleanup WHERE machine_id=$1", m.ID); count != 0 {
		t.Error("The matching cleanup acknowledgement preceded removal of the exact intent.")
	}
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	head = f.head(t)
	id := enqueueSprintFiveAction(t, f, m.ID, start)
	requirePartOutboxWakes(t, f.presenceFixture, head, m.ID, 1)
	f.hub.Wake(m.ID)
	got := requireInventoryCommand(t, peer)
	if got.GetId() != id || got.GetAttempt() != 1 || !proto.Equal(got.GetStartAgent(), start.action.GetStartAgent()) {
		t.Error("The first start after confirmed cleanup did not deliver its committed identifier and action.")
	}
}

func enqueueInventoryCleanup(ctx context.Context, tx *store.Tx, state *State, machine string, held *linkv1.HeldAgentStart) (string, error) {
	action := &linkv1.Command{Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: held.GetAgentId(), StartId: held.GetStartId(),
	}}}
	return state.EnqueueCommand(ctx, tx, machine, action, 2*time.Minute)
}

func requireInventoryCommand(t *testing.T, peer *openClientStream) *linkv1.Command {
	t.Helper()
	response, err := peer.Receive()
	if err != nil || response.GetCommand() == nil {
		t.Fatalf("The scripted machine did not receive an expected command frame. Receive code: %s.", connect.CodeOf(err))
	}
	return response.GetCommand()
}

func TestSprintFiveInventoryFeedBudget(t *testing.T) {
	t.Parallel()
	t.Run("InventoryAlone", func(t *testing.T) {
		t.Parallel()
		testInventoryFeedBudget(t, false)
	})
	t.Run("CoveredBacklog", func(t *testing.T) {
		t.Parallel()
		testInventoryFeedBudget(t, true)
	})
}

func testInventoryFeedBudget(t *testing.T, coverResults bool) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "inventory feed budget")
	f.approve(t, m.ID)
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_inventory_known (start_id text PRIMARY KEY, reconciled boolean NOT NULL DEFAULT false);
		CREATE TABLE fixture_inventory_effects (step text NOT NULL, subject text NOT NULL, PRIMARY KEY (step, subject));
		CREATE TABLE fixture_inventory_pending (id text PRIMARY KEY, applied boolean NOT NULL DEFAULT false)`)
	entries := inventoryEntries(64)
	for i := range entries {
		outboxFixtureExec(t, f.obs, "INSERT INTO fixture_inventory_known (start_id) VALUES ($1)",
			fmt.Sprintf("019abcde-0030-7000-8000-%012x", i))
	}
	for range 10 {
		outboxFixtureExec(t, f.obs, "INSERT INTO fixture_inventory_pending (id) VALUES ($1)", fixtureStreamID(t))
	}
	newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{
		AllowAgentStart: sprintFiveCleanupClear,
		InventoryRole:   InventoryAgents,
		AgentStartsApplied: func(ctx context.Context, tx *store.Tx, machine string, inventory *linkv1.AgentStarts) error {
			return applyInventoryBudgetAgents(ctx, tx, f.state, machine, inventory)
		},
	}, publishSprintFiveHistoryEffect)
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: applyInventoryBudgetProjects})
	_, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	var results []string
	if coverResults {
		results = seedSprintFiveCoveredResults(t, f.presenceFixture, m.ID, stream, 1)
	}
	head := f.head(t)
	abort := store.NewDomainError("The fixture rolled back the combined inventory write.")
	inventory := inventoryEvent(1, entries...)
	result, err := f.state.applyEvent(t.Context(), m.ID, stream, inventory, func(context.Context, string, uint64) error {
		return abort
	})
	if !errors.Is(err, abort) || result.Applied {
		t.Error("The combined inventory write did not reach its deliberate rollback.")
	}
	if eventMark(t, f.presenceFixture, m.ID) != 0 || !storetest.Scalar[bool](t, f.obs, `SELECT
		(SELECT count(*) FROM fixture_inventory_effects)=0
		AND (SELECT count(*) FROM fixture_history_effects)=0
		AND (SELECT count(*) FROM fixture_inventory_known WHERE reconciled)=0
		AND (SELECT count(*) FROM fixture_inventory_pending WHERE applied)=0
		AND (SELECT count(*) FROM link_commands WHERE action='stop_agent')=0
		AND (SELECT count(*) FROM link_commands WHERE staged_event_number=1)=$1`, len(results)) {
		t.Error("Rolling back inventory changed the mark, owner effects, pending stops or covered results.")
	}
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, false)
	f.requireSaved(t, head)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)

	result, err = f.state.ApplyEvent(t.Context(), m.ID, stream, inventory)
	if err != nil || !result.Applied || result.Mark != 1 {
		t.Fatal("The combined inventory write did not commit within the feed budget.")
	}
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 0, true)
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
	if eventMark(t, f.presenceFixture, m.ID) != 1 || !storetest.Scalar[bool](t, f.obs, `SELECT
		(SELECT count(*) FROM fixture_inventory_effects WHERE step='unknown')=64
		AND (SELECT count(*) FROM fixture_inventory_effects WHERE step='missing')=64
		AND (SELECT count(*) FROM fixture_inventory_effects WHERE step='deferred')=10
		AND (SELECT count(*) FROM fixture_inventory_known WHERE reconciled)=64
		AND (SELECT count(*) FROM fixture_inventory_pending WHERE applied)=10
		AND (SELECT count(*) FROM link_commands WHERE action='stop_agent' AND sent_stream_id IS NULL AND NOT handoff_started)=64`) {
		t.Error("The fresh mark did not commit with every unknown cleanup, missing liveness effect and deferred effect.")
	}
	payloads := storetest.Rows[[]byte](t, f.obs, "SELECT payload FROM link_commands WHERE action='stop_agent' ORDER BY seq")
	for i, payload := range payloads {
		stop := new(linkv1.Command)
		if i >= len(entries) || proto.Unmarshal(payload, stop) != nil ||
			stop.GetStopAgent().GetStartId() != entries[i].GetStartId() || stop.GetStopAgent().GetAgentId() != entries[i].GetAgentId() {
			t.Fatal("A cleanup command did not name its exact reported hold in order.")
		}
	}
	gotResults := storetest.Rows[string](t, f.obs, `SELECT c.id FROM fixture_history_effects e JOIN link_commands c ON c.id=e.command_id
		WHERE c.outcome='done' AND c.finished_at IS NOT NULL AND c.payload IS NULL AND c.staged_outcome IS NULL
			AND c.staged_event_number IS NULL AND e.outcome='done' AND e.watermark=1 AND e.event_mark=1 AND e.refresh AND NOT e.deferred
		ORDER BY e.ordinal`)
	if !slices.Equal(gotResults, results) {
		t.Error("Inventory did not settle every newly covered result exactly once in queue order with its original outcome.")
	}
	for _, ref := range sprintFiveHistoryRefreshRefs {
		if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 AND COALESCE(bool_and(scope='' AND key=$3 AND change='saved'), false)
			FROM feed WHERE position>$1 AND topic=$2`, head, ref.Topic, ref.Key) {
			t.Errorf("The %s topic did not publish exactly one global saved refresh.", ref.Topic)
		}
	}
	requireInventoryWake(t, f.presenceFixture, head, m.ID)
	if refs := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM feed WHERE position>$1", head); refs > 7 {
		t.Error("The combined inventory write exceeded seven feed references.")
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 FROM feed WHERE position>$1
		AND topic='machines' AND scope='' AND key=$2 AND change='saved'`, head, m.ID) {
		t.Error("The combined inventory write did not publish one saved reference for its machine.")
	}
	head = f.head(t)
	replay, err := f.state.ApplyEvent(t.Context(), m.ID, stream, inventory)
	if err != nil || replay.Applied || replay.Mark != 1 || f.head(t) != head {
		t.Error("Replay of accepted inventory repeated its effects or advanced the mark.")
	}
}

func applyInventoryBudgetAgents(ctx context.Context, tx *store.Tx, state *State, machine string, inventory *linkv1.AgentStarts) error {
	for _, held := range inventory.GetStarts() {
		if _, err := enqueueInventoryCleanup(ctx, tx, state, machine, held); err != nil {
			return err
		}
		if err := recordInventoryBudgetEffect(ctx, tx, "unknown", held.GetStartId(), sprintFiveHistoryRefreshRefs[:3]); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, "UPDATE fixture_inventory_known SET reconciled=true WHERE NOT reconciled RETURNING start_id")
	if err != nil {
		return err
	}
	return publishInventoryRows(ctx, tx, rows, "missing", sprintFiveHistoryRefreshRefs[:3])
}

func applyInventoryBudgetProjects(ctx context.Context, tx *store.Tx, _ string, _ *linkv1.AgentStarts) error {
	rows, err := tx.Query(ctx, "UPDATE fixture_inventory_pending SET applied=true WHERE NOT applied RETURNING id")
	if err != nil {
		return err
	}
	return publishInventoryRows(ctx, tx, rows, "deferred", sprintFiveHistoryRefreshRefs[3:])
}

func publishInventoryRows(ctx context.Context, tx *store.Tx, rows pgx.Rows, step string, refs []store.ChangeRef) error {
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := recordInventoryBudgetEffect(ctx, tx, step, id, refs); err != nil {
			return err
		}
	}
	return nil
}

func recordInventoryBudgetEffect(ctx context.Context, tx *store.Tx, step, id string, refs []store.ChangeRef) error {
	if _, err := tx.Exec(ctx, "INSERT INTO fixture_inventory_effects VALUES ($1, $2)", step, id); err != nil {
		return err
	}
	for _, ref := range refs {
		if UseFeedRefresh(ctx) {
			if err := tx.RecordOnce(ref); err != nil {
				return err
			}
			continue
		}
		ref.Key = id
		if err := tx.Record(ref); err != nil {
			return err
		}
	}
	return nil
}
