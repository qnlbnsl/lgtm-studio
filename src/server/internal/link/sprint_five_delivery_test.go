package link

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The tests of item 6 of the Sprint 5 server link plan: queue order and the handoff fences.

// deliveryRow names one stored command for the delivery assertions.
type deliveryRow struct {
	id, label string
}

type deliveryRows []deliveryRow

func (rows deliveryRows) name(command *linkv1.Command) string {
	for _, row := range rows {
		if row.id == command.GetId() {
			return "the " + row.label
		}
	}
	return "a command of another row"
}

func receiveDelivery(t *testing.T, peer *openClientStream, what string) *linkv1.OpenResponse {
	t.Helper()
	frame, err := peer.Receive()
	if err != nil {
		t.Fatalf("The stream ended before %s. Receive code: %s.", what, connect.CodeOf(err))
	}
	return frame
}

// requireAck reads the next frame and requires the acknowledgement of one event number.
func (rows deliveryRows) requireAck(t *testing.T, peer *openClientStream, through uint64) {
	t.Helper()
	frame := receiveDelivery(t, peer, fmt.Sprintf("the acknowledgement of event %d", through))
	if command := frame.GetCommand(); command != nil {
		t.Fatalf("The writer sent %s before the acknowledgement of event %d.", rows.name(command), through)
	}
	if frame.GetEventAck() == nil || frame.GetEventAck().GetThrough() != through {
		t.Fatalf("The next frame was not the acknowledgement of event %d.", through)
	}
}

// requireHeartbeatAck reads the next frame and requires the heartbeat acknowledgement.
func (rows deliveryRows) requireHeartbeatAck(t *testing.T, peer *openClientStream) {
	t.Helper()
	frame := receiveDelivery(t, peer, "the heartbeat acknowledgement")
	if command := frame.GetCommand(); command != nil {
		t.Fatalf("The writer sent %s before the heartbeat acknowledgement.", rows.name(command))
	}
	if frame.GetHeartbeatAck() == nil {
		t.Fatal("The next frame was not the heartbeat acknowledgement.")
	}
}

// requireHeartbeat sends one heartbeat. Its acknowledgement follows the writer turn of the frame before it.
func (rows deliveryRows) requireHeartbeat(t *testing.T, peer *openClientStream) {
	t.Helper()
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	rows.requireHeartbeatAck(t, peer)
}

// requireCommand reads the next frame and requires the named command at the given attempt.
func (rows deliveryRows) requireCommand(t *testing.T, peer *openClientStream, want deliveryRow, attempt uint32) *linkv1.Command {
	t.Helper()
	frame := receiveDelivery(t, peer, "the "+want.label)
	command := frame.GetCommand()
	if command == nil {
		t.Fatalf("The stream sent another kind of frame where the %s was expected.", want.label)
	}
	if command.GetId() != want.id {
		t.Fatalf("The writer sent %s where the %s was expected.", rows.name(command), want.label)
	}
	if command.GetAttempt() != attempt {
		t.Errorf("The %s went out as attempt %d. Want attempt %d.", want.label, command.GetAttempt(), attempt)
	}
	return command
}

// requireEnded reads a replaced stream to its end and refuses any command frame on it.
func (rows deliveryRows) requireEnded(t *testing.T, peer *openClientStream) {
	t.Helper()
	for {
		frame, err := peer.Receive()
		if err != nil {
			return
		}
		if command := frame.GetCommand(); command != nil {
			t.Fatalf("The replaced stream received %s.", rows.name(command))
		}
	}
}

func newDeliveryAudit(t *testing.T, f *presenceFixture) {
	t.Helper()
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_delivery_settlements (
		command_id text PRIMARY KEY, outcome text NOT NULL, deferred boolean NOT NULL)`)
}

// registerDeliveryParts installs stand-ins for Agents and then Projects on one Link state.
// The primary key of the audit table aborts a write that settles one command twice.
func registerDeliveryParts(t *testing.T, state *State) {
	t.Helper()
	record := func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		_, err := tx.Exec(ctx, "INSERT INTO fixture_delivery_settlements VALUES ($1, $2, $3)",
			settlement.Command.GetId(), string(settlement.Outcome), settlement.DeferForAgentStarts)
		return err
	}
	settled := map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
		"scan_harnesses": record, "restart": record, CommandLookAtFolder: record,
	}
	for _, action := range sprintFiveActionCases() {
		settled[action.kind] = record
	}
	ignore := func(context.Context, *store.Tx, string, *linkv1.Event) error { return nil }
	reports := make(map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error)
	for _, kind := range []ReportKind{
		ReportFolderSeen, ReportAgentStarted, ReportAgentStartFailed, ReportThreadOutput, ReportTurnEnded,
		ReportAgentEnded, ReportHarnessDescribed, ReportRepositoryMade, ReportHarnessesFound,
	} {
		reports[kind] = ignore
	}
	if err := state.RegisterPart(PartHooks{
		CommandSettled: settled, ReportApplied: reports,
		AllowAgentStart: sprintFiveCleanupClear, InventoryRole: InventoryAgents, AgentStartsApplied: sprintFiveAgentsInventory,
	}); err != nil {
		t.Fatal("The fixture could not register its Agents stand-in.")
	}
	if err := state.RegisterPart(PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: sprintFiveProjectsInventory}); err != nil {
		t.Fatal("The fixture could not register its Projects stand-in.")
	}
}

func requireDeliverySettlement(t *testing.T, f *presenceFixture, row deliveryRow, outcome SettlementOutcome) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, `SELECT count(*) = 1 AND COALESCE(bool_and(outcome = $2), false)
		FROM fixture_delivery_settlements WHERE command_id = $1`, row.id, string(outcome)) {
		t.Errorf("The %s did not settle exactly once as %s.", row.label, outcome)
	}
}

// enableDeliveryWriter gives the wires made after it the production command writer, as commandListener does.
func enableDeliveryWriter(f *handshakeFixture) {
	previous := f.svc.streaming
	options := previous.options
	options.Commands = f.state
	f.svc = NewStreamingService(previous.life, f.s, f.tokens, f.r, f.state, f.hub, previous.key, options)
}

// restartDeliveryServer runs the restart cleanup and then replaces the hub, Link state and service
// on the same database. The caller closes its streams first.
func restartDeliveryServer(t *testing.T, f *handshakeFixture) linkv1connect.LinkServiceClient {
	t.Helper()
	// The cleanup skips a locked machine with an error while a closed stream's handler still ends.
	storetest.Poll(t, "the restart cleanup clearing the saved connections", func() bool {
		return f.state.ClearConnections(t.Context()) == nil
	})
	f.hub = NewHub()
	f.state = NewState(f.s, f.r, f.hub)
	registerDeliveryParts(t, f.state)
	enableDeliveryWriter(f)
	return inventoryWire(t, f)
}

func enqueueDelivery(t *testing.T, f *handshakeFixture, machineID, label string, action *linkv1.Command, ttl time.Duration) deliveryRow {
	t.Helper()
	var id string
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machineID); err != nil {
			return err
		}
		var err error
		id, err = f.state.EnqueueCommand(ctx, tx, machineID, action, ttl)
		return err
	})
	if err != nil {
		t.Fatalf("The outbox refused the %s.", label)
	}
	return deliveryRow{id: id, label: label}
}

// openReadyDelivery admits a run and applies a fresh empty inventory as event 1.
func openReadyDelivery(t *testing.T, f *handshakeFixture, wire linkv1connect.LinkServiceClient, machineID string, key ed25519.PrivateKey, run string) (*openClientStream, string) {
	t.Helper()
	peer, stream := openInventoryPeer(t, f, wire, machineID, key, run, 1, 0, 0, 0)
	sendInventoryEvent(t, peer, inventoryEvent(1), 1)
	requireInventoryReady(t, f.presenceFixture, machineID, true)
	return peer, stream
}

// requireDeliveryUnoffered requires rows that no stream claimed and that carry no handoff marker.
func requireDeliveryUnoffered(t *testing.T, f *presenceFixture, when string, rows ...deliveryRow) {
	t.Helper()
	for _, row := range rows {
		if !storetest.Scalar[bool](t, f.obs, `SELECT sent_stream_id IS NULL AND attempt = 1 AND NOT handoff_started
			AND NOT dispatched AND outcome IS NULL FROM link_commands WHERE id = $1`, row.id) {
			t.Errorf("The %s was claimed or marked for handoff %s.", row.label, when)
		}
	}
}

func requireDeliveryClaim(t *testing.T, f *presenceFixture, row deliveryRow, stream string, attempt int64, dispatched bool) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, `SELECT COALESCE(sent_stream_id, '') = $2 AND attempt = $3 AND dispatched = $4
		AND outcome IS NULL FROM link_commands WHERE id = $1`, row.id, stream, attempt, dispatched) {
		t.Errorf("The %s did not have the expected stream, attempt %d and dispatched=%t.", row.label, attempt, dispatched)
	}
}

func requireFirstFramePending(t *testing.T, f *presenceFixture, machineID string, want bool, when string) {
	t.Helper()
	got := storetest.Scalar[bool](t, f.obs,
		"SELECT history_first_frame_pending FROM link_machines WHERE machine_id = $1", machineID)
	if got != want {
		t.Errorf("The stored first-frame wait was %t %s. Want %t.", got, when, want)
	}
}

// deliveryPermits reads the shared command permits of one service.
func deliveryPermits(svc *Service, machineID string) (used int, waiting bool) {
	slots := &svc.commandSlots
	slots.mu.Lock()
	defer slots.mu.Unlock()
	for element := slots.waiters.Front(); element != nil; element = element.Next() {
		if element.Value.(*commandSession).handle.machineID == machineID {
			waiting = true
		}
	}
	return slots.used, waiting
}

// invalidDeliveryReport decodes but breaks the report shape, so Link consumes its number without an effect.
func invalidDeliveryReport(number uint64) *linkv1.Event {
	return numberedReport(&linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
		AgentId: "not an agent", StartId: reportStartID, RunId: reportProducerID, SessionId: "fixture-session",
	}}}, number)
}

func claimedDelivery(action *linkv1.Command, id string, attempt uint32) *linkv1.Command {
	command := proto.CloneOf(action)
	command.Id, command.Attempt = id, attempt
	return command
}

func TestSprintFiveQueuedStartOrder(t *testing.T) {
	t.Parallel()
	t.Run("Order", testQueuedStartOrder)
	t.Run("DirectSendBeforeInventory", testQueuedStartDirectSend)
	t.Run("ClaimBarrier", testQueuedStartClaimBarrier)
	// The start case also needs the successor's inventory. In the prompt case the stream check alone fences the send.
	t.Run("HandoffBarrier", func(t *testing.T) {
		t.Parallel()
		testQueuedHandoffBarrier(t, sprintFiveActionCases()[0], "queued start", true)
	})
	t.Run("HandoffBarrierOrdinary", func(t *testing.T) {
		t.Parallel()
		testQueuedHandoffBarrier(t, sprintFiveActionCases()[1], "queued prompt", false)
	})
}

func testQueuedStartOrder(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "queued start order")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	run := fixtureStreamID(t)
	openReadyDelivery(t, f, idle, m.ID, key, run)
	actions := sprintFiveActionCases()
	start := enqueueDelivery(t, f, m.ID, "queued start", actions[0].action, actions[0].ttl)
	prompt := enqueueDelivery(t, f, m.ID, "following prompt", actions[1].action, actions[1].ttl)
	notice := deliveryRow{seedClaimRow(t, f.presenceFixture, m.ID, standingAction(), time.Now().Add(time.Minute)).id, "standing notice"}
	rows := deliveryRows{start, prompt, notice}

	// The client still holds event 2, so its inventory there is retained and the fresh cutoff is 2.
	enableDeliveryWriter(f)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, run, 1, 1, 2, 1)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 2, false)
	rows.requireCommand(t, peer, notice, 1)
	requireDeliveryUnoffered(t, f.presenceFixture, "before the successor's fresh inventory", start, prompt)

	// Each acknowledgement below follows the writer turn of the frame before it.
	sendHandshake(t, peer, eventFrame(inventoryEvent(2, inventoryEntries(1)...)))
	rows.requireAck(t, peer, 2)
	rows.requireHeartbeat(t, peer)
	rows.requireHeartbeat(t, peer)
	requireDeliveryUnoffered(t, f.presenceFixture, "after the retained inventory and heartbeats", start, prompt)
	requireInventoryRow(t, f.presenceFixture, m.ID, stream, 2, false)

	sendHandshake(t, peer, eventFrame(inventoryEvent(3)))
	rows.requireAck(t, peer, 3)
	rows.requireCommand(t, peer, start, 1)
	rows.requireCommand(t, peer, prompt, 1)
	requireDeliveryClaim(t, f.presenceFixture, start, stream, 1, true)
	requireHandoff(t, f.presenceFixture, start.id, true, true)
	rows.requireHeartbeat(t, peer)
	rows.requireHeartbeat(t, peer)
}

func testQueuedStartDirectSend(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "direct start send")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	run := fixtureStreamID(t)
	openReadyDelivery(t, f, idle, m.ID, key, run)
	action := sprintFiveActionCases()[0]
	start := enqueueDelivery(t, f, m.ID, "queued start", action.action, action.ttl)
	peer, stream := openInventoryPeer(t, f, idle, m.ID, key, run, 1, 1, 1, 1)

	// The row stands for a claim that reached this stream before its fresh inventory.
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id = $2 WHERE id = $1", start.id, stream)
	command := claimedDelivery(action.action, start.id, 1)
	writes := 0
	send := func(context.Context) error {
		writes++
		return nil
	}
	if sent, _ := f.state.sendClaimed(t.Context(), m.ID, stream, command, send); sent || writes != 0 {
		t.Error("A start claimed before the stream's fresh inventory reached the transport.")
	}
	requireHandoff(t, f.presenceFixture, start.id, false, false)

	sendInventoryEvent(t, peer, inventoryEvent(2), 2)
	if sent, err := f.state.sendClaimed(t.Context(), m.ID, stream, command, send); err != nil || !sent || writes != 1 {
		t.Error("The claimed start did not go out once after the stream's fresh inventory.")
	}
	requireHandoff(t, f.presenceFixture, start.id, true, true)
}

func testQueuedStartClaimBarrier(t *testing.T) {
	t.Parallel()
	var target atomic.Value
	target.Store("")
	var inventorySent, early atomic.Bool
	arrived := make(chan struct{}, 1)
	hold, release := storetest.Signal(t)
	defer release()
	seams := Seams{BeforeCommandSend: func(ctx context.Context, _, command string) error {
		if id := target.Load().(string); id == "" || id != command {
			return nil
		}
		if !inventorySent.Load() {
			early.Store(true)
			return errors.New("The fixture refused a start claimed before fresh inventory.")
		}
		if !target.CompareAndSwap(command, "") {
			return nil
		}
		arrived <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil
	}}
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: seams})
	t.Cleanup(func() {
		if early.Load() {
			t.Error("The writer claimed the queued start before the stream's fresh inventory.")
		}
	})
	m, key := f.register(t, "claim barrier")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	run := fixtureStreamID(t)
	openReadyDelivery(t, f, idle, m.ID, key, run)
	actions := sprintFiveActionCases()
	start := enqueueDelivery(t, f, m.ID, "queued start", actions[0].action, actions[0].ttl)
	prompt := enqueueDelivery(t, f, m.ID, "following prompt", actions[1].action, actions[1].ttl)
	rows := deliveryRows{start, prompt}
	target.Store(start.id)

	enableDeliveryWriter(f)
	wire := inventoryWire(t, f)
	first, firstStream := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 1, 1, 1)
	rows.requireHeartbeat(t, first)
	rows.requireHeartbeat(t, first)
	inventorySent.Store(true)
	sendHandshake(t, first, eventFrame(inventoryEvent(2)))
	rows.requireAck(t, first, 2)
	storetest.Receive(t, "the claimed start pausing before its send", arrived)
	// A claim by itself is not a handoff.
	requireDeliveryClaim(t, f.presenceFixture, start, firstStream, 1, false)
	requireHandoff(t, f.presenceFixture, start.id, false, false)

	second, _ := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 2, 2, 2)
	release()
	rows.requireEnded(t, first)
	requireDeliveryClaim(t, f.presenceFixture, start, firstStream, 1, false)
	requireHandoff(t, f.presenceFixture, start.id, false, false)

	// The successor needs its own inventory before the start goes out.
	rows.requireHeartbeat(t, second)
	rows.requireHeartbeat(t, second)
	requireDeliveryClaim(t, f.presenceFixture, start, firstStream, 1, false)
	requireDeliveryUnoffered(t, f.presenceFixture, "before the successor's fresh inventory", prompt)
	sendHandshake(t, second, eventFrame(inventoryEvent(3)))
	rows.requireAck(t, second, 3)
	rows.requireCommand(t, second, start, 2)
	rows.requireCommand(t, second, prompt, 1)
}

func testQueuedHandoffBarrier(t *testing.T, action sprintFiveActionCase, label string, gated bool) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "handoff barrier")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	run := fixtureStreamID(t)
	_, firstStream := openReadyDelivery(t, f, idle, m.ID, key, run)
	queued := enqueueDelivery(t, f, m.ID, label, action.action, action.ttl)
	rows := deliveryRows{queued}
	command := claimAt(t, f.presenceFixture, m.ID, firstStream, &commandCursor{})
	if command.GetId() != queued.id || command.GetAttempt() != 1 {
		t.Fatalf("The ready stream did not claim the %s as its first attempt.", label)
	}

	arrived := make(chan struct{}, 1)
	hold, release := storetest.Signal(t)
	defer release()
	// The direct sender's context is the test's own, so replacement cannot cancel it.
	ctx := context.WithValue(t.Context(), afterCommandHandoffKey{}, func(ctx context.Context, got *linkv1.Command) error {
		if got.GetId() == queued.id {
			arrived <- struct{}{}
			select {
			case <-hold:
			case <-ctx.Done():
			}
		}
		return nil
	})
	type sendResult struct {
		sent bool
		err  error
	}
	var writes atomic.Int32
	done := make(chan sendResult, 1)
	go func() {
		sent, err := f.state.sendClaimed(ctx, m.ID, firstStream, command, func(context.Context) error {
			writes.Add(1)
			return nil
		})
		done <- sendResult{sent, err}
	}()
	select {
	case <-arrived:
	case result := <-done:
		t.Fatalf("The direct sender finished without pausing after its handoff commit. It reported sent=%t after %d transport writes.",
			result.sent, writes.Load())
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The direct sender did not reach the pause after its handoff commit.")
	}
	requireHandoff(t, f.presenceFixture, queued.id, true, false)
	// A direct admission keeps the pause well inside the two-second send budget.
	if _, err := f.state.BecomeCurrent(t.Context(), m.ID, fixtureStreamID(t), presenceAddress, RunAnnouncement{
		ID: run, FirstEventNumber: 1, AcknowledgedEventNumber: 1, LastEventNumber: 1,
	}); err != nil {
		t.Fatal("The fixture could not replace the stream during the pause.")
	}
	release()
	result := storetest.Receive(t, "the direct sender's second turn", done)
	if result.sent || writes.Load() != 0 {
		t.Errorf("The old sender wrote the %s to its transport after replacement.", label)
	}
	if !errors.Is(result.err, ErrNotCurrent) {
		t.Error("The old sender's second turn did not refuse the replaced stream.")
	}
	requireHandoff(t, f.presenceFixture, queued.id, true, false)
	requireDeliveryClaim(t, f.presenceFixture, queued, firstStream, 1, false)

	peer, stream := openInventoryPeer(t, f, idle, m.ID, key, run, 1, 1, 1, 1)
	cursor := &commandCursor{}
	if gated {
		if got := claimAt(t, f.presenceFixture, m.ID, stream, cursor); got != nil {
			t.Errorf("The successor claimed %s before its own fresh inventory.", rows.name(got))
		}
		requireDeliveryClaim(t, f.presenceFixture, queued, firstStream, 1, false)
	}
	sendInventoryEvent(t, peer, inventoryEvent(2), 2)
	if got := claimAt(t, f.presenceFixture, m.ID, stream, cursor); got.GetId() != queued.id || got.GetAttempt() != 2 {
		t.Fatalf("The successor did not reassign the %s as attempt 2.", label)
	}
	// The marker stays across the reassignment, because the first attempt may have reached the client.
	requireHandoff(t, f.presenceFixture, queued.id, true, false)

	reset := fixtureStreamID(t)
	openInventoryPeer(t, f, idle, m.ID, key, reset, 1, 0, 0, 2)
	finished := requireSettlementTerminal(t, f.presenceFixture, queued.id, string(OutcomeHistoryRestored))
	requireDeliverySettlement(t, f.presenceFixture, queued, OutcomeHistoryRestored)
	openInventoryPeer(t, f, idle, m.ID, key, reset, 1, 0, 0, 2)
	if again := requireSettlementTerminal(t, f.presenceFixture, queued.id, string(OutcomeHistoryRestored)); !again.Equal(finished) {
		t.Errorf("A later admission changed the settled %s.", label)
	}
	requireDeliverySettlement(t, f.presenceFixture, queued, OutcomeHistoryRestored)
}

func TestSprintFiveInventoryWhilePermitsBusy(t *testing.T) {
	t.Parallel()
	t.Run("SaturatedReplay", testInventoryPermitsSaturated)
	t.Run("DirectBlockedClaim", testInventoryDirectBlockedClaim)
}

func testInventoryPermitsSaturated(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	holds := make(map[string]chan struct{})
	arrived := make(chan string, commandSlotLimit)
	seams := Seams{BeforeCommandSend: func(ctx context.Context, machine, _ string) error {
		mu.Lock()
		gate := holds[machine]
		mu.Unlock()
		if gate == nil {
			return nil
		}
		arrived <- machine
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return nil
	}}
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: seams})
	target, targetKey := f.register(t, "inventory target")
	f.approve(t, target.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	openReadyDelivery(t, f, idle, target.ID, targetKey, fixtureStreamID(t))
	actions := sprintFiveActionCases()
	start := enqueueDelivery(t, f, target.ID, "queued start", actions[0].action, actions[0].ttl)
	prompt := enqueueDelivery(t, f, target.ID, "following prompt", actions[1].action, actions[1].ttl)
	rows := deliveryRows{start, prompt}

	enableDeliveryWriter(f)
	wire := inventoryWire(t, f)
	releases := make([]func(), 0, commandSlotLimit)
	for i := range commandSlotLimit {
		label := fmt.Sprintf("busy sender %d", i+1)
		other, key := f.register(t, label)
		if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.r.SetApproved(ctx, tx, other.ID, label)
		}); err != nil {
			t.Fatal("The fixture could not approve a busy sender.")
		}
		gate := make(chan struct{})
		var once sync.Once
		releaseGate := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(releaseGate)
		releases = append(releases, releaseGate)
		mu.Lock()
		holds[other.ID] = gate
		mu.Unlock()
		enqueueDelivery(t, f, other.ID, "busy restart", restartAction(), 2*time.Minute)
		openInventoryPeer(t, f, wire, other.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
		storetest.Receive(t, "a busy sender holding a writer permit", arrived)
	}
	if used, _ := deliveryPermits(f.svc, target.ID); used != commandSlotLimit {
		t.Fatalf("The busy senders held %d writer permits. Want %d.", used, commandSlotLimit)
	}

	// Events 2 and 3 belong to the previous run, event 4 is this run's retained inventory and the cutoff is 4.
	run := fixtureStreamID(t)
	peer, stream := openInventoryPeer(t, f, wire, target.ID, targetKey, run, 4, 1, 4, 1)
	requireInventoryRow(t, f.presenceFixture, target.ID, stream, 4, false)
	sendHandshake(t, peer, eventFrame(numberedReport(&linkv1.Event{}, 2)))
	rows.requireAck(t, peer, 2)
	if used, waiting := deliveryPermits(f.svc, target.ID); used != commandSlotLimit || waiting {
		t.Error("The target entered the command writer before its retained prefix was applied.")
	}
	requireDeliveryUnoffered(t, f.presenceFixture, "during replay", start, prompt)
	sendHandshake(t, peer, eventFrame(numberedReport(&linkv1.Event{}, 3)))
	rows.requireAck(t, peer, 3)
	requireAdmissionRun(t, f, target.ID, run, run, 4)
	sendHandshake(t, peer, eventFrame(inventoryEvent(4, inventoryEntries(1)...)))
	rows.requireAck(t, peer, 4)
	requireDeliveryUnoffered(t, f.presenceFixture, "after the retained inventory", start, prompt)
	sendHandshake(t, peer, eventFrame(inventoryEvent(5)))
	rows.requireAck(t, peer, 5)
	requireInventoryRow(t, f.presenceFixture, target.ID, stream, 4, true)
	requireDeliveryUnoffered(t, f.presenceFixture, "while every writer permit is busy", start, prompt)
	if used, _ := deliveryPermits(f.svc, target.ID); used != commandSlotLimit {
		t.Error("A busy sender lost its writer permit before the fixture released it.")
	}

	releases[0]()
	rows.requireCommand(t, peer, start, 1)
	rows.requireCommand(t, peer, prompt, 1)
	requireDeliveryClaim(t, f.presenceFixture, start, stream, 1, true)
}

func testInventoryDirectBlockedClaim(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "direct blocked claim")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	run := fixtureStreamID(t)
	openReadyDelivery(t, f, idle, m.ID, key, run)
	actions := sprintFiveActionCases()
	start := enqueueDelivery(t, f, m.ID, "queued start", actions[0].action, actions[0].ttl)
	prompt := enqueueDelivery(t, f, m.ID, "following prompt", actions[1].action, actions[1].ttl)
	rows := deliveryRows{start, prompt}
	peer, stream := openInventoryPeer(t, f, idle, m.ID, key, run, 1, 1, 2, 1)
	sendInventoryEvent(t, peer, inventoryEvent(2, inventoryEntries(1)...), 2)

	// One cursor serves every call, as one writer session does.
	cursor := &commandCursor{}
	for range 2 {
		if got := claimAt(t, f.presenceFixture, m.ID, stream, cursor); got != nil {
			t.Errorf("A direct claim took %s before the stream's fresh inventory.", rows.name(got))
		}
	}
	requireDeliveryUnoffered(t, f.presenceFixture, "after direct claims before the fresh inventory", start, prompt)
	sendInventoryEvent(t, peer, inventoryEvent(3), 3)
	for _, want := range rows {
		got := claimAt(t, f.presenceFixture, m.ID, stream, cursor)
		if got.GetId() != want.id || got.GetAttempt() != 1 {
			t.Fatalf("The kept cursor did not claim the %s next after the fresh inventory.", want.label)
		}
	}
}

// lostWelcomeScenario holds a machine whose reset admission lost its Welcome before any client frame.
type lostWelcomeScenario struct {
	f        *handshakeFixture
	logs     *handshakeLog
	machine  string
	key      ed25519.PrivateKey
	run      string
	wire     linkv1connect.LinkServiceClient
	ordinary deliveryRow
	start    deliveryRow
	waiting  deliveryRow
	rows     deliveryRows
	finished time.Time
}

func newLostWelcomeScenario(t *testing.T, writer bool) *lostWelcomeScenario {
	t.Helper()
	var seams Seams
	arm, discard := inventoryLostWelcome(t, &seams)
	logger, logs := historyLogger()
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: seams, logger: logger})
	m, key := f.register(t, "lost reset Welcome")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	idle := inventoryWire(t, f)
	s := &lostWelcomeScenario{f: f, logs: logs, machine: m.ID, key: key, run: fixtureStreamID(t)}
	_, firstStream := openReadyDelivery(t, f, idle, m.ID, key, s.run)
	actions := sprintFiveActionCases()
	// The ordinary action precedes the start, so the first-frame wait and the inventory wait separate.
	s.ordinary = enqueueDelivery(t, f, m.ID, "queued prompt", actions[1].action, actions[1].ttl)
	s.start = enqueueDelivery(t, f, m.ID, "queued start", actions[0].action, actions[0].ttl)
	waiting := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, firstStream, restartAction(), time.Minute))
	seedJoinedStage(t, f.presenceFixture, waiting.id, "done", 3)
	s.waiting = deliveryRow{waiting.id, "restart with a waiting result"}
	s.rows = deliveryRows{s.ordinary, s.start, s.waiting}
	if writer {
		enableDeliveryWriter(f)
	}
	s.wire = inventoryWire(t, f)

	// The result waits for event 3 while the client offers only event 1, so the admission resets history.
	arm()
	discard(submitHistoryAdmission(t, f, s.wire, m.ID, key, s.run, 1, 1, 1, nil))
	s.finished = requireSettlementTerminal(t, f.presenceFixture, s.waiting.id, string(OutcomeDone))
	requireDeliverySettlement(t, f.presenceFixture, s.waiting, OutcomeDone)
	if historyLogCount(logs, "link_history_restored", m.ID) != 1 {
		t.Fatal("The admission with a result above the offered last number did not reset history once.")
	}
	requireFirstFramePending(t, f.presenceFixture, m.ID, true, "after the reset whose Welcome was lost")
	requireDeliveryUnoffered(t, f.presenceFixture, "after the lost Welcome", s.ordinary, s.start)
	return s
}

// admit opens the same run again. The staged fence is already settled, so this admission is no reset.
func (s *lostWelcomeScenario) admit(t *testing.T, wire linkv1connect.LinkServiceClient, mark uint64) (*openClientStream, string) {
	t.Helper()
	peer := submitHistoryAdmission(t, s.f, wire, s.machine, s.key, s.run, 1, mark, mark, nil)
	requireAdmissionWelcome(t, peer, mark)
	stream := storetest.Scalar[string](t, s.f.obs, "SELECT stream_id FROM link_connections WHERE machine_id = $1", s.machine)
	awaitHeld(t, s.f.hub, s.machine, stream)
	return peer, stream
}

func (s *lostWelcomeScenario) requireOneReset(t *testing.T) {
	t.Helper()
	if got := historyLogCount(s.logs, "link_history_restored", s.machine); got != 1 {
		t.Errorf("The diagnostics reported %d history resets. Only the lost admission reset history.", got)
	}
}

func TestSprintFiveFirstFrameAfterLostWelcome(t *testing.T) {
	t.Parallel()
	t.Run("IgnoredFramesKeepWait", testFirstFrameIgnoredFrames)
	for _, tc := range []struct {
		name   string
		frame  func(*testing.T) *linkv1.OpenRequest
		answer func(*testing.T, deliveryRows, *openClientStream)
	}{
		{
			name:  "ValidHeartbeat",
			frame: func(*testing.T) *linkv1.OpenRequest { return heartbeatFrame(nil, nil) },
			answer: func(t *testing.T, rows deliveryRows, peer *openClientStream) {
				rows.requireHeartbeatAck(t, peer)
			},
		},
		{
			name:  "StructurallyValidRepeat",
			frame: func(*testing.T) *linkv1.OpenRequest { return eventFrame(inventoryEvent(1)) },
			answer: func(t *testing.T, rows deliveryRows, peer *openClientStream) {
				rows.requireAck(t, peer, 3)
			},
		},
		{
			name: "IgnoredEligibleResult",
			frame: func(t *testing.T) *linkv1.OpenRequest {
				return &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{
					CommandResult: settlementFrame(fixtureStreamID(t), 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, 0),
				}}
			},
			answer: func(*testing.T, deliveryRows, *openClientStream) {},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newLostWelcomeScenario(t, true)
			peer, _ := s.admit(t, s.wire, 1)
			// A consumed invalid report does not qualify. The second acknowledgement follows the writer turn of the first.
			sendHandshake(t, peer, eventFrame(invalidDeliveryReport(2)))
			s.rows.requireAck(t, peer, 2)
			sendHandshake(t, peer, eventFrame(invalidDeliveryReport(3)))
			s.rows.requireAck(t, peer, 3)
			requireFirstFramePending(t, s.f.presenceFixture, s.machine, true, "before the qualifying frame")
			sendHandshake(t, peer, tc.frame(t))
			tc.answer(t, s.rows, peer)
			s.rows.requireCommand(t, peer, s.ordinary, 1)
			requireFirstFramePending(t, s.f.presenceFixture, s.machine, false, "after the qualifying frame")
			s.rows.requireHeartbeat(t, peer)
			s.rows.requireHeartbeat(t, peer)
			requireDeliveryUnoffered(t, s.f.presenceFixture, "before the fresh inventory", s.start)
			s.requireOneReset(t)
		})
	}
	t.Run("DirectEntryPoints", testFirstFrameDirectEntryPoints)
	t.Run("PriorHandoffEntryPoints", testFirstFramePriorHandoff)
	t.Run("ResultsThatDoNotQualify", testFirstFrameResultsKeepWait)
}

func testFirstFrameIgnoredFrames(t *testing.T) {
	t.Parallel()
	s := newLostWelcomeScenario(t, true)
	f := s.f
	// The notice is stored after the lost stream ended, so its attempts count only the streams below.
	notice := deliveryRow{seedClaimRow(t, f.presenceFixture, s.machine, standingAction(), time.Now().Add(time.Minute)).id, "standing notice"}
	rows := append(deliveryRows{notice}, s.rows...)

	peer, _ := s.admit(t, s.wire, 1)
	rows.requireCommand(t, peer, notice, 1)
	requireDeliveryUnoffered(t, f.presenceFixture, "before the first client frame", s.ordinary, s.start)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after the admission that inherited it")

	// An empty request is ignored. Each later acknowledgement follows the writer turn of the frame before it.
	sendHandshake(t, peer, &linkv1.OpenRequest{})
	sendHandshake(t, peer, eventFrame(invalidDeliveryReport(2)))
	rows.requireAck(t, peer, 2)
	sendHandshake(t, peer, eventFrame(invalidDeliveryReport(3)))
	rows.requireAck(t, peer, 3)
	requireDeliveryUnoffered(t, f.presenceFixture, "after an ignored request and invalid reports", s.ordinary, s.start)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after frames that do not qualify")

	replacement, _ := s.admit(t, s.wire, 3)
	rows.requireCommand(t, replacement, notice, 2)
	sendHandshake(t, replacement, eventFrame(invalidDeliveryReport(4)))
	rows.requireAck(t, replacement, 4)
	requireDeliveryUnoffered(t, f.presenceFixture, "after replacement", s.ordinary, s.start)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after replacement")
	_ = replacement.CloseRequest()
	_ = replacement.CloseResponse()
	_ = peer.CloseRequest()
	_ = peer.CloseResponse()

	wire := restartDeliveryServer(t, f)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after restart")
	restarted, restartedStream := s.admit(t, wire, 4)
	rows.requireCommand(t, restarted, notice, 3)
	sendHandshake(t, restarted, eventFrame(invalidDeliveryReport(5)))
	rows.requireAck(t, restarted, 5)
	requireDeliveryUnoffered(t, f.presenceFixture, "after restart", s.ordinary, s.start)

	// A valid heartbeat qualifies. The ordinary action goes out and the start still waits for inventory.
	rows.requireHeartbeat(t, restarted)
	rows.requireCommand(t, restarted, s.ordinary, 1)
	requireFirstFramePending(t, f.presenceFixture, s.machine, false, "after a qualifying heartbeat")
	rows.requireHeartbeat(t, restarted)
	rows.requireHeartbeat(t, restarted)
	requireDeliveryUnoffered(t, f.presenceFixture, "before the fresh inventory", s.start)

	sendHandshake(t, restarted, eventFrame(inventoryEvent(6)))
	rows.requireAck(t, restarted, 6)
	rows.requireCommand(t, restarted, s.start, 1)
	// The acknowledgements follow the commit of the writer turn that sent the start.
	rows.requireHeartbeat(t, restarted)
	rows.requireHeartbeat(t, restarted)
	requireDeliveryClaim(t, f.presenceFixture, s.start, restartedStream, 1, true)

	if got := requireSettlementTerminal(t, f.presenceFixture, s.waiting.id, string(OutcomeDone)); !got.Equal(s.finished) {
		t.Error("A later admission changed the time of the single settlement.")
	}
	requireDeliverySettlement(t, f.presenceFixture, s.waiting, OutcomeDone)
	s.requireOneReset(t)
}

func testFirstFrameDirectEntryPoints(t *testing.T) {
	t.Parallel()
	s := newLostWelcomeScenario(t, false)
	f := s.f
	_, stream := s.admit(t, s.wire, 1)
	if got := claimAt(t, f.presenceFixture, s.machine, stream, &commandCursor{}); got != nil {
		t.Errorf("A direct claim took %s while the first-frame wait was stored.", s.rows.name(got))
	}
	requireDeliveryUnoffered(t, f.presenceFixture, "after a direct claim during the wait", s.ordinary, s.start)

	// The row stands for a claim that reached this stream before its first frame.
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id = $2 WHERE id = $1", s.ordinary.id, stream)
	command := claimedDelivery(sprintFiveActionCases()[1].action, s.ordinary.id, 1)
	writes := 0
	sent, _ := f.state.sendClaimed(t.Context(), s.machine, stream, command, func(context.Context) error {
		writes++
		return nil
	})
	if sent || writes != 0 {
		t.Error("A direct send reached the transport while the first-frame wait was stored.")
	}
	requireHandoff(t, f.presenceFixture, s.ordinary.id, false, false)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after the direct entry points")
}

// deliveryResultFrame wraps a command result in a client frame.
func deliveryResultFrame(result *linkv1.CommandResult) *linkv1.OpenRequest {
	return &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: result}}
}

// awaitFirstFrameCleared waits for the stream to clear the stored wait after a qualifying frame.
// The stream clears it after the frame's answer, so the answer alone does not order the read.
func awaitFirstFrameCleared(t *testing.T, f *presenceFixture, machineID, when string) {
	t.Helper()
	storetest.Poll(t, "the stored first-frame wait clearing "+when, func() bool {
		return !storetest.Scalar[bool](t, f.obs,
			"SELECT history_first_frame_pending FROM link_machines WHERE machine_id = $1", machineID)
	})
}

// testFirstFramePriorHandoff covers rows whose handoff marker an earlier stream already stored
// (issue 1786). Such a row skips the first write of a send, so only the second write's checks of
// the first-frame wait and of the fresh inventory hold it. Neither entry point may claim it or reach
// the transport under the stored wait, and the start may not before its inventory.
func testFirstFramePriorHandoff(t *testing.T) {
	t.Parallel()
	s := newLostWelcomeScenario(t, false)
	f := s.f
	actions := sprintFiveActionCases()
	// The rows stand for handoffs that an earlier stream committed before its transport write.
	earlier := fixtureStreamID(t)
	for _, row := range []deliveryRow{s.ordinary, s.start} {
		outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id = $2, handoff_started = true WHERE id = $1", row.id, earlier)
	}
	peer, stream := s.admit(t, s.wire, 1)
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after the admission under the stored wait")
	claim := func(when string) {
		t.Helper()
		if got := claimAt(t, f.presenceFixture, s.machine, stream, &commandCursor{}); got != nil {
			t.Errorf("A direct claim took %s %s.", s.rows.name(got), when)
		}
	}
	send := func(row deliveryRow, action *linkv1.Command) (bool, int) {
		t.Helper()
		// The row stands for a claim that reached this stream.
		outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id = $2 WHERE id = $1", row.id, stream)
		writes := 0
		sent, err := f.state.sendClaimed(t.Context(), s.machine, stream, claimedDelivery(action, row.id, 1), func(context.Context) error {
			writes++
			return nil
		})
		if err != nil {
			t.Fatalf("The direct send of the %s failed.", row.label)
		}
		return sent, writes
	}

	claim("under the stored wait")
	requireDeliveryClaim(t, f.presenceFixture, s.ordinary, earlier, 1, false)
	requireDeliveryClaim(t, f.presenceFixture, s.start, earlier, 1, false)
	for i, row := range []deliveryRow{s.ordinary, s.start} {
		if sent, writes := send(row, actions[1-i].action); sent || writes != 0 {
			t.Errorf("A direct send of the marked %s reached the transport under the stored wait.", row.label)
		}
		requireHandoff(t, f.presenceFixture, row.id, true, false)
	}
	requireFirstFramePending(t, f.presenceFixture, s.machine, true, "after the direct entry points")

	// A valid heartbeat qualifies. The ordinary row may now go, and the start still waits for inventory.
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	s.rows.requireHeartbeatAck(t, peer)
	awaitFirstFrameCleared(t, f.presenceFixture, s.machine, "after a valid heartbeat")
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id = $2 WHERE id = $1", s.start.id, earlier)
	claim("before the fresh inventory")
	requireDeliveryClaim(t, f.presenceFixture, s.start, earlier, 1, false)
	if sent, writes := send(s.start, actions[0].action); sent || writes != 0 {
		t.Error("A direct send of the marked start reached the transport before the fresh inventory.")
	}
	requireHandoff(t, f.presenceFixture, s.start.id, true, false)
	if sent, writes := send(s.ordinary, actions[1].action); !sent || writes != 1 {
		t.Error("The marked ordinary row did not reach the transport once after the wait cleared.")
	}
	requireHandoff(t, f.presenceFixture, s.ordinary.id, true, true)

	sendInventoryEvent(t, peer, inventoryEvent(2), 2)
	requireInventoryReady(t, f.presenceFixture, s.machine, true)
	if sent, writes := send(s.start, actions[0].action); !sent || writes != 1 {
		t.Error("The marked start did not reach the transport once after the fresh inventory.")
	}
	requireHandoff(t, f.presenceFixture, s.start.id, true, true)
	s.requireOneReset(t)
}

// testFirstFrameResultsKeepWait sends results that do not qualify as the first frame (issue 1786):
// an outcome outside 1 to 5, a watermark above the bound and a result from a waiting machine. Each
// keeps the stored wait, and an eligible result or a heartbeat afterwards clears it.
func testFirstFrameResultsKeepWait(t *testing.T) {
	t.Parallel()
	t.Run("OutcomeOutsideRange", func(t *testing.T) {
		t.Parallel()
		s := newLostWelcomeScenario(t, true)
		peer, _ := s.admit(t, s.wire, 1)
		mark := uint64(1)
		for _, outcome := range []linkv1.CommandOutcome{linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED, 6} {
			sendHandshake(t, peer, deliveryResultFrame(settlementFrame(fixtureStreamID(t), 1, outcome, 0)))
			// The acknowledgement of the next report follows the writer turn of the result.
			mark++
			sendHandshake(t, peer, eventFrame(invalidDeliveryReport(mark)))
			s.rows.requireAck(t, peer, mark)
			requireFirstFramePending(t, s.f.presenceFixture, s.machine, true, fmt.Sprintf("after a result with outcome %d", outcome))
			requireDeliveryUnoffered(t, s.f.presenceFixture, fmt.Sprintf("after a result with outcome %d", outcome), s.ordinary, s.start)
		}
		sendHandshake(t, peer, deliveryResultFrame(settlementFrame(fixtureStreamID(t), 1, linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED, 0)))
		s.rows.requireCommand(t, peer, s.ordinary, 1)
		requireFirstFramePending(t, s.f.presenceFixture, s.machine, false, "after an eligible result")
	})
	t.Run("WatermarkAboveBound", func(t *testing.T) {
		t.Parallel()
		// Without the command writer the stream does not settle results, so only the qualifying check reads the watermark.
		s := newLostWelcomeScenario(t, false)
		peer, _ := s.admit(t, s.wire, 1)
		sendHandshake(t, peer, deliveryResultFrame(settlementFrame(fixtureStreamID(t), 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, math.MaxUint64)))
		sendHandshake(t, peer, eventFrame(invalidDeliveryReport(2)))
		s.rows.requireAck(t, peer, 2)
		requireFirstFramePending(t, s.f.presenceFixture, s.machine, true, "after a result with a watermark above the bound")
		sendHandshake(t, peer, deliveryResultFrame(settlementFrame(fixtureStreamID(t), 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, math.MaxInt64)))
		awaitFirstFrameCleared(t, s.f.presenceFixture, s.machine, "after a result at the bound")
	})
	t.Run("WaitingMachine", func(t *testing.T) {
		t.Parallel()
		f := newServerStreamFixture(t, handshakeFixtureOptions{})
		m, key := f.register(t, "waiting machine first frame")
		enableDeliveryWriter(f)
		// The client offers number 1 below the stored mark 3, so the admission resets history and stores the wait.
		seedAdmissionMark(t, f, m.ID, 3)
		peer, _ := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 1, 3)
		requireFirstFramePending(t, f.presenceFixture, m.ID, true, "after the waiting machine's reset")
		sendHandshake(t, peer, deliveryResultFrame(settlementFrame(fixtureStreamID(t), 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, 0)))
		sendHandshake(t, peer, eventFrame(invalidDeliveryReport(4)))
		deliveryRows{}.requireAck(t, peer, 4)
		requireFirstFramePending(t, f.presenceFixture, m.ID, true, "after a result from a waiting machine")
		sendHandshake(t, peer, heartbeatFrame(nil, nil))
		deliveryRows{}.requireHeartbeatAck(t, peer)
		awaitFirstFrameCleared(t, f.presenceFixture, m.ID, "after a waiting machine's heartbeat")
	})
}
