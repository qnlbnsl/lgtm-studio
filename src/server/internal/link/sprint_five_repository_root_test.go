package link

import (
	"context"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"google.golang.org/protobuf/proto"
)

const fixtureRepositoryRoot = "/fixture/repositories"

func TestSprintFiveCurrentRepositoryRoot(t *testing.T) {
	t.Parallel()
	t.Run("MachinesInput", testRepositoryRootMachinesInput)
	t.Run("Waiting", testWaitingRepositoryRoot)
	t.Run("RetainedThroughCutoff", testRetainedRepositoryRoot)
	t.Run("FreshPresent", testFreshRepositoryRoot)
	t.Run("FreshAbsentAfterPresent", func(t *testing.T) {
		t.Parallel()
		testReplaceRepositoryRoot(t, nil)
	})
	t.Run("FreshInvalidAfterPresent", func(t *testing.T) {
		t.Parallel()
		testReplaceRepositoryRoot(t, proto.String("/fixture/../repositories"))
	})
	t.Run("Rollback", testRepositoryRootRollback)
	t.Run("ExactWelcomedHandle", testRepositoryRootExactHandle)
	t.Run("EndedHandleAndSuccessor", testRepositoryRootSuccessor)
}

func fixtureRepositoryFacts(cores uint32, root *string) *linkv1.Facts {
	return &linkv1.Facts{
		Os: "Linux", Cores: cores, MemoryBytes: 8192, ClientVersion: "fixture-version",
		Workspace: "/display/workspace", AgentLimit: 3, RepositoryRoot: root,
	}
}

func fixtureRepositoryFactsEvent(number uint64, cores uint32, root *string) *linkv1.Event {
	return numberedReport(&linkv1.Event{
		Report: &linkv1.Event_Facts{Facts: fixtureRepositoryFacts(cores, root)},
	}, number)
}

func requireRepositoryFacts(t *testing.T, got *linkv1.Facts, cores uint32, root *string) {
	t.Helper()
	if got == nil {
		t.Error("The Machines input is missing the ordinary Facts.")
		return
	}
	if (got.RepositoryRoot == nil) != (root == nil) || (root != nil && got.GetRepositoryRoot() != *root) {
		t.Error("The Machines input does not have the exact expected optional repository root.")
	}
	if !proto.Equal(fixtureRepositoryFacts(cores, got.RepositoryRoot), got) {
		t.Error("The ordinary Facts fields differ from the reported values.")
	}
}

func testRepositoryRootMachinesInput(t *testing.T) {
	t.Parallel()
	valid := proto.String(fixtureRepositoryRoot)
	atLimit := "/" + strings.Repeat("é", 4095) + "x"
	for _, tc := range []struct {
		name           string
		root, want     *string
		approval       machines.Approval
		number, cutoff uint64
	}{
		{"Fresh", valid, valid, machines.ApprovalApproved, 4, 3},
		{"Waiting", valid, nil, machines.ApprovalWaiting, 4, 3},
		{"AtCutoff", valid, nil, machines.ApprovalApproved, 3, 3},
		{"BelowCutoff", valid, nil, machines.ApprovalApproved, 2, 3},
		{"Absent", nil, nil, machines.ApprovalApproved, 4, 3},
		{"Empty", proto.String(""), nil, machines.ApprovalApproved, 4, 3},
		{"Relative", proto.String("fixture/repositories"), nil, machines.ApprovalApproved, 4, 3},
		{"Unclean", proto.String("/fixture/../repositories"), nil, machines.ApprovalApproved, 4, 3},
		{"InvalidText", proto.String("/fixture/\x00"), nil, machines.ApprovalApproved, 4, 3},
		{"InvalidEncoding", proto.String("/fixture/\xff"), nil, machines.ApprovalApproved, 4, 3},
		{"AtByteLimit", proto.String(atLimit), proto.String(atLimit), machines.ApprovalApproved, 4, 3},
		{"OverByteLimit", proto.String(atLimit + "x"), nil, machines.ApprovalApproved, 4, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := prepareRepositoryRootFacts(fixtureRepositoryFacts(7, tc.root), tc.approval, tc.number, tc.cutoff)
			requireRepositoryFacts(t, got, 7, tc.want)
		})
	}
}

func savedRepositoryFacts(t *testing.T, f *presenceFixture, machine string) *linkv1.Facts {
	t.Helper()
	data := storetest.Scalar[[]byte](t, f.obs, "SELECT facts FROM machines WHERE id=$1", machine)
	facts := new(linkv1.Facts)
	if err := proto.Unmarshal(data, facts); err != nil {
		t.Fatal("The saved Facts could not be decoded.")
	}
	return facts
}

func seedRepositoryFacts(t *testing.T, f *presenceFixture, machine string, root *string) {
	t.Helper()
	data, err := proto.Marshal(fixtureRepositoryFacts(2, root))
	if err != nil {
		t.Fatal("The fixture could not encode its saved Facts.")
	}
	outboxFixtureExec(t, f.obs, "UPDATE machines SET facts=$2 WHERE id=$1", machine, data)
}

func requireRepositoryRootRow(t *testing.T, f *presenceFixture, machine, stream string, root, inventory, facts bool) {
	t.Helper()
	var gotRoot, gotInventory, gotFacts bool
	err := f.obs.QueryRow(t.Context(), `SELECT repository_root_received, agent_starts_received, facts_received
		FROM link_connections WHERE machine_id=$1 AND stream_id=$2`, machine, stream).Scan(&gotRoot, &gotInventory, &gotFacts)
	if err != nil {
		t.Fatal("The observer could not read the three flags for the expected connection.")
	}
	if gotRoot != root || gotInventory != inventory || gotFacts != facts {
		t.Errorf("The root, inventory and ordinary Facts flags were %t, %t and %t. Want %t, %t and %t.",
			gotRoot, gotInventory, gotFacts, root, inventory, facts)
	}
}

func requireCurrentRepositoryRoot(t *testing.T, f *presenceFixture, machine, want string) {
	t.Helper()
	var got string
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine); err != nil {
			return err
		}
		var err error
		got, err = f.state.CurrentRepositoryRoot(ctx, tx, machine)
		return err
	})
	if err != nil || got != want {
		t.Errorf("The locked root lookup did not return the expected value (available=%t) without an error.", want != "")
	}
}

func testWaitingRepositoryRoot(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "waiting root")
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	sendInventoryEvent(t, peer, fixtureRepositoryFactsEvent(1, 7, proto.String(fixtureRepositoryRoot)), 1)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 7, nil)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, false, false, false)

	// Give the lookup both stored evidence fields to isolate its approval check.
	seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(fixtureRepositoryRoot))
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
}

func testRetainedRepositoryRoot(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "retained root")
	f.approve(t, m.ID)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 2, 0)
	for number := uint64(1); number <= 2; number++ {
		sendInventoryEvent(t, peer, fixtureRepositoryFactsEvent(number, uint32(number)+5, proto.String(fixtureRepositoryRoot)), number)
		requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), uint32(number)+5, nil)
		requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, false, false, true)
	}
	seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(fixtureRepositoryRoot))
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
}

func testFreshRepositoryRoot(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "fresh root")
	f.approve(t, m.ID)
	registerFolderPart(t, f, PartHooks{AllowAgentStart: sprintFiveCleanupClear})
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	root := proto.String(fixtureRepositoryRoot)
	sendInventoryEvent(t, peer, fixtureRepositoryFactsEvent(1, 7, root), 1)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 7, root)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, true, false, true)

	// Seed the getter's storage through the observer, independently of the Machines writer.
	seedRepositoryFacts(t, f.presenceFixture, m.ID, root)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)

	seedRepositoryFacts(t, f.presenceFixture, m.ID, nil)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
}

func testReplaceRepositoryRoot(t *testing.T, replacement *string) {
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "replace root")
	f.approve(t, m.ID)
	registerInventoryJournal(t, f, sprintFiveCleanupClear)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	sendInventoryEvent(t, peer, inventoryEvent(1), 1)

	seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(fixtureRepositoryRoot))
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)
	sendInventoryEvent(t, peer, fixtureRepositoryFactsEvent(2, 7, replacement), 2)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 7, nil)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, false, true, true)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
	requireInventoryReady(t, f.presenceFixture, m.ID, true)
}

func testRepositoryRootRollback(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "root rollback")
	f.approve(t, m.ID)
	peer, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)
	previous := proto.String(fixtureRepositoryRoot)
	seedRepositoryFacts(t, f.presenceFixture, m.ID, previous)
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)
	abort := store.NewDomainError("The fixture aborted the root replacement.")
	beforeAbort := false
	head := f.head(t)
	_, err := f.state.applyEvent(t.Context(), m.ID, stream, fixtureRepositoryFactsEvent(1, 7, nil),
		func(ctx context.Context, machine string, number uint64) error {
			// The seam runs after report handling. The observer must still see the committed root.
			beforeAbort = machine == m.ID && number == 1
			requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, true, false, false)
			requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 2, previous)
			return abort
		})
	if !errors.Is(err, abort) || !beforeAbort {
		t.Fatal("The Facts write did not reach its explicit abort before commit.")
	}
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, true, false, false)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 2, previous)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)
	if eventMark(t, f.presenceFixture, m.ID) != 0 {
		t.Error("The aborted root replacement advanced the event mark.")
	}
	f.requireSaved(t, head)
	sendInventoryEvent(t, peer, fixtureRepositoryFactsEvent(1, 7, nil), 1)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream, false, false, true)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 7, nil)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
}

func testRepositoryRootExactHandle(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, _ := f.register(t, "exact welcomed root handle")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(fixtureRepositoryRoot))
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	handle := f.hub.Track(m.ID, stream.ID, ctx, cancel)
	defer f.hub.Unregister(handle)
	publishHubStream(t, f.hub, handle, stream.Generation)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
	finishHubWelcome(t, f.hub, handle)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)

	// The admitted row and the live handle must name the same stream.
	different := fixtureStreamID(t)
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET stream_id=$2 WHERE machine_id=$1", m.ID, different)
	if !f.hub.Holds(m.ID, stream.ID) {
		t.Fatal("The original welcomed handle ended before the identity check.")
	}
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, different, true, false, false)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
}

func testRepositoryRootSuccessor(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "root successor")
	f.approve(t, m.ID)
	wire := inventoryWire(t, f)
	run := fixtureStreamID(t)
	peer, old := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 0, 0)
	root := proto.String(fixtureRepositoryRoot)
	seedRepositoryFacts(t, f.presenceFixture, m.ID, root)
	outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)

	if err := peer.CloseRequest(); err != nil {
		t.Fatal("The scripted peer could not end its stream.")
	}
	if _, err := peer.Receive(); err == nil {
		t.Error("The ended stream returned another frame.")
	}
	storetest.Poll(t, "the end of the welcomed root handle", func() bool {
		return !f.hub.Holds(m.ID, old)
	})
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, old, true, false, false)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")

	successor, next := openInventoryPeer(t, f, wire, m.ID, key, run, 1, 0, 1, 0)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, next, false, false, false)
	requireRepositoryFacts(t, savedRepositoryFacts(t, f.presenceFixture, m.ID), 2, root)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")

	sendInventoryEvent(t, successor, fixtureRepositoryFactsEvent(1, 7, root), 1)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, next, false, false, true)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
	newRoot := proto.String("/fixture/successor")
	sendInventoryEvent(t, successor, fixtureRepositoryFactsEvent(2, 8, newRoot), 2)
	requireRepositoryRootRow(t, f.presenceFixture, m.ID, next, true, false, true)
	requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, *newRoot)
}

// TestSprintFiveRepositoryRootStoredInvalid is minor 3 of the review post-build-item-8-9 of the link
// plan. The lookup screens the stored root itself: with approval, the flag and the exact welcomed
// handle all in place, an invalid stored path still gives an empty result.
func TestSprintFiveRepositoryRootStoredInvalid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, root string }{
		{"Empty", ""},
		{"Relative", "fixture/repositories"},
		{"Unclean", "/fixture/../repositories"},
		{"TrailingSeparator", fixtureRepositoryRoot + "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newServerStreamFixture(t, handshakeFixtureOptions{})
			m, _ := f.register(t, "stored invalid root")
			f.approve(t, m.ID)
			stream := f.admit(t, m.ID, 1)
			seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(fixtureRepositoryRoot))
			outboxFixtureExec(t, f.obs, "UPDATE link_connections SET repository_root_received=true WHERE machine_id=$1", m.ID)

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			handle := f.hub.Track(m.ID, stream.ID, ctx, cancel)
			defer f.hub.Unregister(handle)
			publishHubStream(t, f.hub, handle, stream.Generation)
			finishHubWelcome(t, f.hub, handle)
			// The control proves that approval, the flag and the live handle admit a valid root.
			requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, fixtureRepositoryRoot)

			seedRepositoryFacts(t, f.presenceFixture, m.ID, proto.String(tc.root))
			if !f.hub.Holds(m.ID, stream.ID) {
				t.Fatal("The welcomed handle ended before the stored root was checked.")
			}
			requireRepositoryRootRow(t, f.presenceFixture, m.ID, stream.ID, true, false, false)
			requireCurrentRepositoryRoot(t, f.presenceFixture, m.ID, "")
		})
	}
}
