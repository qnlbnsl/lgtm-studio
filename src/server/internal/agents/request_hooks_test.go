package agents

import (
	"context"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// requestHookCall records one call of a registered request hook.
type requestHookCall struct {
	hook, agent, start, reason string
	turn                       int64
	open                       []uint64
}

// TestRequestAgentAndHooks covers what the Agents part gives the Requests part: the agent that
// asks, with its effective level, project, lead and folder, only for the agent's own start and
// run; the card of a request at the end of the thread; and the calls of the registered hooks at a
// turn's end, at a start's end with the reason, and for a kept start.
func TestRequestAgentAndHooks(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	var calls []requestHookCall
	f.service.RegisterRequestHooks(RequestHooks{
		TurnEnded: func(_ context.Context, _ *store.Tx, agentID, startID string, turn int64) error {
			calls = append(calls, requestHookCall{hook: "turn", agent: agentID, start: startID, turn: turn})
			return nil
		},
		StartEnded: func(_ context.Context, _ *store.Tx, agentID, startID, reason string) error {
			calls = append(calls, requestHookCall{hook: "start", agent: agentID, start: startID, reason: reason})
			return nil
		},
		StartAdopted: func(_ context.Context, _ *store.Tx, agentID, startID string, open []uint64) error {
			calls = append(calls, requestHookCall{hook: "adopted", agent: agentID, start: startID, open: open})
			return nil
		},
	})

	branch := "worker-branch"
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", Branch: &branch, PermissionLevel: levelEdit})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	report := worker.started(worker.run)
	report.WorktreePath = proto.String("/worktrees/worker-branch")
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, report)
	})

	read := func(agent reportLead, run string) (RequestAgent, bool) {
		t.Helper()
		var found RequestAgent
		var ok bool
		f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
			var err error
			found, ok, err = ReadRequestAgent(ctx, tx, agent.machine, agent.agent, agent.start, run)
			return err
		})
		return found, ok
	}
	if got, ok := read(lead, lead.run); !ok || got != (RequestAgent{
		ID: lead.agent, ProjectID: lead.project, MachineID: lead.machine, StartID: lead.start,
		ActiveTurn: 1, Level: levelAutomatic, Folder: "/checkout/" + lead.folder,
	}) {
		t.Errorf("The lead of a request reads as %+v (found %v).", got, ok)
	}
	if got, ok := read(worker, worker.run); !ok || got != (RequestAgent{
		ID: worker.agent, ProjectID: lead.project, MachineID: lead.machine, StartID: worker.start, LeadID: lead.agent,
		ActiveTurn: 1, Level: levelEdit, Folder: "/worktrees/worker-branch",
	}) {
		t.Errorf("The worker of a request reads as %+v (found %v).", got, ok)
	}
	if _, ok := read(worker, recordsID(t)); ok {
		t.Error("A request of another run found the worker.")
	}

	// The card of a request takes the next number of the thread, in the asked turn.
	var number int64
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		number, err = AppendRequestItem(ctx, tx, lead.agent, 1, "request-one")
		return err
	})
	item, err := scanDetailedThreadItem(f.observer.QueryRow(t.Context(),
		"SELECT "+detailedThreadItemColumns+" FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, number))
	if err != nil {
		t.Fatalf("The request's item could not be read: %v", err)
	}
	if item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_REQUEST || item.GetRequestId() != "request-one" || item.GetTurn() != 1 ||
		number != storetest.Scalar[int64](t, f.observer, "SELECT last_item_number FROM agents WHERE id = $1", lead.agent) {
		t.Errorf("The request's item is %v, want the request kind with its identifier at the end of turn 1.", item)
	}

	// A turn's end and a start's end call their hooks with the exact start.
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_RESTARTED))
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.keepAdoptedRequests(ctx, tx, lead.agent, lead.start, []uint64{2, 5})
	})
	want := []requestHookCall{
		{hook: "turn", agent: lead.agent, start: lead.start, turn: 1},
		{hook: "start", agent: worker.agent, start: worker.start, reason: "client_restarted"},
		{hook: "adopted", agent: lead.agent, start: lead.start, open: []uint64{2, 5}},
	}
	if !slices.EqualFunc(calls, want, func(a, b requestHookCall) bool {
		return a.hook == b.hook && a.agent == b.agent && a.start == b.start && a.reason == b.reason && a.turn == b.turn &&
			slices.Equal(a.open, b.open)
	}) {
		t.Errorf("The request hooks were called as %+v, want %+v.", calls, want)
	}
}

// TestStallSkipsWaitingWorker checks that the sweep does not call a worker stalled while it waits
// for a request, and does once the worker no longer waits. The sweep asks about a wait within the
// stall, so that a request answered within it counts as a wait too.
func TestStallSkipsWaitingWorker(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	stalls := 0
	f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
		if change.Kind == WorkerStalled {
			stalls++
		}
		return nil
	})
	waiting := true
	var asked []string
	var since []time.Time
	f.service.RegisterRequestHooks(RequestHooks{
		Waiting: func(_ context.Context, _ *store.Tx, agentID string, from time.Time) (bool, error) {
			asked = append(asked, agentID)
			since = append(since, from)
			return waiting, nil
		},
	})
	worker := f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

	if err := f.service.Sweep(t.Context(), now.Add(workerStallAfter+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if stalls != 0 || !slices.Contains(asked, worker.agent) {
		t.Fatalf("The sweep called a waiting worker stalled %d times (asked about %v).", stalls, asked)
	}
	if want := now.Add(workerStallAfter + time.Minute - f.service.WorkerStall()); len(since) == 0 || !since[0].Equal(want) {
		t.Fatalf("The sweep asked about a wait since %v, want the beginning of the stall, %v.", since, want)
	}
	waiting = false
	if err := f.service.Sweep(t.Context(), now.Add(workerStallAfter+2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if stalls != 1 {
		t.Fatalf("The sweep called a worker that no longer waits stalled %d times, want 1.", stalls)
	}
}

func TestOwnerAnswerKeepsItsRequestCard(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	asker := f.idleLead(t, f.connected)
	other := f.idleLead(t, f.connected)
	requestID := recordsID(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := AppendRequestItem(ctx, tx, asker.agent, 1, requestID); err != nil {
			return err
		}
		if err := f.service.SendOwnerAnswer(ctx, tx, f.connected, other.agent, requestID, "Yes."); err != errActionNoAgent {
			t.Fatalf("An answer to another agent's question returned %v.", err)
		}
		return f.service.SendOwnerAnswer(ctx, tx, f.connected, asker.agent, requestID, "Yes.")
	})
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		page, err := readThreadPage(ctx, tx, asker.agent, ^uint64(0))
		if err != nil {
			return err
		}
		items := page.GetItems()
		if len(items) < 2 {
			t.Fatal("The thread is missing the request or the reply.")
		}
		card, reply := items[len(items)-2], items[len(items)-1]
		if card.GetRequestId() != requestID || card.AnsweredRequestId != nil ||
			reply.GetAnsweredRequestId() != requestID || reply.RequestId != nil ||
			reply.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || reply.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER ||
			reply.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_SENT || reply.GetText() != "Yes." {
			t.Fatalf("The thread did not link the answer to its request: %v, %v", card, reply)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
