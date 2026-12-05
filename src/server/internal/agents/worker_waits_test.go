package agents

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The waits of workers, issue 1904, first part. The Requests part is replaced by a map of open
// requests that each case changes, and the sweep runs with a controlled clock.

// TestWaitTextScreensOneLine checks the screen of a request's short text: the first line with
// text, no control characters, no invalid bytes, and at most 256 bytes cut at a whole character.
func TestWaitTextScreensOneLine(t *testing.T) {
	long := strings.Repeat("é", 200)
	for _, c := range []struct{ name, in, want string }{
		{"plain", "Run make release", "Run make release"},
		{"first line with text", "\n  \n  make deploy  \nsecond line", "make deploy"},
		{"control characters", "run\tthis\x1b[31m now", "run this [31m now"},
		{"invalid bytes", "bad \xff byte", "bad � byte"},
		{"empty", " \n ", ""},
		{"cut at a whole character", long, strings.Repeat("é", 128)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := waitText(c.in); got != c.want {
				t.Fatalf("waitText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
	if got := waitText("a" + long); len(got) > waitTextBytes || !strings.HasPrefix(got, "a") || !strings.HasSuffix(got, "é") {
		t.Fatalf("A text with an odd cut is %d bytes and ends in %q.", len(got), got[len(got)-2:])
	}
}

// TestWaitNoticeSchedule checks the schedule: the first notice two minutes after the oldest wait
// began, and then one every fifteen minutes after the last notice.
func TestWaitNoticeSchedule(t *testing.T) {
	limits := Limits{WaitFirst: waitNoticeFirst, WaitRepeat: waitNoticeRepeat}
	if waitNoticeFirst != 2*time.Minute || waitNoticeRepeat != 15*time.Minute {
		t.Fatalf("The wait notices come after %s and every %s, want 2m0s and 15m0s.", waitNoticeFirst, waitNoticeRepeat)
	}
	began := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	told := began.Add(2 * time.Minute)
	for _, c := range []struct {
		name string
		told *time.Time
		at   time.Duration
		want bool
	}{
		{"before the first time", nil, 119 * time.Second, false},
		{"at the first time", nil, 2 * time.Minute, true},
		{"after the first time", nil, 9 * time.Minute, true},
		{"after a notice", &told, 16 * time.Minute, false},
		{"at the repeat", &told, 17 * time.Minute, true},
	} {
		if got := waitNoticeDue(began, c.told, began.Add(c.at), limits); got != c.want {
			t.Errorf("%s: due = %v, want %v.", c.name, got, c.want)
		}
	}
}

// fakeWaits stands in for the Requests part: the open requests of each agent, oldest first.
type fakeWaits struct {
	mu    sync.Mutex
	waits map[string][]RequestWait
}

// set makes wait the agent's one open request, or closes its requests when wait is nil.
func (w *fakeWaits) set(agentID string, wait *RequestWait) {
	if wait == nil {
		w.setAll(agentID)
		return
	}
	w.setAll(agentID, *wait)
}

// setAll makes open the agent's open requests.
func (w *fakeWaits) setAll(agentID string, open ...RequestWait) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(open) == 0 {
		delete(w.waits, agentID)
		return
	}
	w.waits[agentID] = open
}

func (w *fakeWaits) hooks() RequestHooks {
	return RequestHooks{
		Waits: func(_ context.Context, _ machines.Querier, ids []string) (map[string][]RequestWait, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			found := map[string][]RequestWait{}
			for _, id := range ids {
				if open, ok := w.waits[id]; ok {
					found[id] = slices.Clone(open)
				}
			}
			return found, nil
		},
		// The stall watch skips a waiting worker, as the Requests part makes it.
		Waiting: func(_ context.Context, _ *store.Tx, id string, _ time.Time) (bool, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			_, ok := w.waits[id]
			return ok, nil
		},
	}
}

// waitNotices records the wait notices that the sweep passes to the Teams part.
type waitNotices struct {
	mu      sync.Mutex
	changes []WorkerChange
}

func (n *waitNotices) take() []WorkerChange {
	n.mu.Lock()
	defer n.mu.Unlock()
	taken := n.changes
	n.changes = nil
	return taken
}

// waitingFixture starts two builders of the fixture's lead and ends the lead's turn, so that both
// builders work and the lead is idle.
func waitingFixture(t *testing.T) (*workersFixture, *fakeWaits, *waitNotices, [2]reportLead) {
	t.Helper()
	f := newWorkersFixture(t, 4)
	waits := &fakeWaits{waits: map[string][]RequestWait{}}
	f.service.RegisterRequestHooks(waits.hooks())
	notices := new(waitNotices)
	// The recorder composes no text, so the sweep counts each wait notice as told.
	f.service.RegisterWaitNotices(func(_ context.Context, _ *store.Tx, change WorkerChange) (string, error) {
		notices.mu.Lock()
		defer notices.mu.Unlock()
		notices.changes = append(notices.changes, change)
		return "", nil
	})
	lead := f.leadReport
	var workers [2]reportLead
	for i := range workers {
		started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		workers[i] = f.workerReport(t, started)
		f.apply(t, workers[i].machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, workers[i].machine, workers[i].started(workers[i].run))
		})
	}
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	return f, waits, notices, workers
}

func (f *workersFixture) listWorkers(t *testing.T) map[string]Worker {
	t.Helper()
	listed, err := f.service.ListWorkers(t.Context(), f.observer, f.leadReport.agent)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Worker{}
	for _, worker := range listed {
		byID[worker.ID] = worker
	}
	return byID
}

// TestWorkerWaitShowsInList checks that list_workers and read_worker carry a working worker's
// oldest open request, screened, and each of its open requests with who may answer it, and
// nothing for a worker that does not wait.
func TestWorkerWaitShowsInList(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	asked := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	lead := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	waits.setAll(workers[0].agent,
		RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release\nsecond line", AskedAt: asked},
		RequestWait{ID: "r2", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", AskedAt: asked.Add(time.Second), Answerer: lead})

	listed := f.listWorkers(t)
	wait := listed[workers[0].agent].Wait
	if wait == nil {
		t.Fatal("The waiting worker is listed without its wait.")
	}
	want := RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: asked, Open: 2,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}
	if *wait != want {
		t.Fatalf("The wait is %+v, want %+v.", *wait, want)
	}
	if open := listed[workers[0].agent].Requests; len(open) != 2 || open[0] != want || open[1].ID != "r2" ||
		open[1].Answerer != lead || open[1].Open != 2 {
		t.Fatalf("The open requests are %+v, want both with their answerers.", open)
	}
	if listed[workers[1].agent].Wait != nil {
		t.Fatal("A worker without an open request is listed as waiting.")
	}
	read, err := f.service.ReadWorker(t.Context(), f.observer, f.leadReport.agent, workers[0].agent)
	if err != nil || read.Wait == nil || read.Wait.Text != "make release" {
		t.Fatalf("read_worker returned %+v, %v, want the wait.", read.Wait, err)
	}

	// The wait ends with the request.
	waits.set(workers[0].agent, nil)
	if f.listWorkers(t)[workers[0].agent].Wait != nil {
		t.Fatal("A worker whose request closed is still listed as waiting.")
	}
}

// TestWaitNoticesBatchAndRepeat checks the schedule in the sweep: nothing before two minutes, one
// notice that names every waiting worker, nothing until fifteen minutes after it, then one notice
// with the current set, and no notice once no worker waits. A later wait starts a new run.
func TestWaitNoticesBatchAndRepeat(t *testing.T) {
	f, waits, notices, workers := waitingFixture(t)
	lead := f.leadReport
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	lead2 := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: now, Answerer: lead2})
	waits.set(workers[1].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_READ, Text: "Read notes.md", AskedAt: now.Add(30 * time.Second), Answerer: lead2})
	told := func() int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM lead_wait_notices WHERE lead_id = $1", lead.agent)
	}
	names := func(change WorkerChange) []string {
		var ids []string
		for _, worker := range change.Waiting.Workers {
			ids = append(ids, worker.ID)
		}
		return ids
	}

	f.sweepAt(t, now.Add(time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("The lead was told after 1 minute: %d notices.", len(got))
	}
	f.sweepAt(t, now.Add(2*time.Minute))
	got := notices.take()
	if len(got) != 1 {
		t.Fatalf("The sweep at 2 minutes passed %d wait notices, want 1.", len(got))
	}
	if change := got[0]; change.LeadID != lead.agent || change.WorkerID != workers[0].agent ||
		strings.Join(names(change), ",") != workers[0].agent+","+workers[1].agent {
		t.Fatalf("The notice is for %s about %v, want the lead about both workers.", change.LeadID, names(change))
	}
	if wait := got[0].Waiting.Workers[1]; wait.Wait.Action != linkv1.RequestAction_REQUEST_ACTION_READ || wait.Wait.Text != "Read notes.md" ||
		wait.Name == "" || wait.Wait.Answerer != lead2 {
		t.Fatalf("The second waiting worker is %+v.", wait)
	}

	f.sweepAt(t, now.Add(16*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("The lead was told again 14 minutes after its notice: %d notices.", len(got))
	}
	// One worker's wait ends. The next notice names only the other.
	waits.set(workers[0].agent, nil)
	f.sweepAt(t, now.Add(17*time.Minute))
	got = notices.take()
	if len(got) != 1 || strings.Join(names(got[0]), ",") != workers[1].agent || got[0].WorkerID != workers[1].agent {
		t.Fatalf("The repeat names %d notices, want 1 about the second worker alone.", len(got))
	}

	// No worker waits: the run of waits ends without a notice.
	waits.set(workers[1].agent, nil)
	f.sweepAt(t, now.Add(40*time.Minute))
	if got := notices.take(); len(got) != 0 || told() != 0 {
		t.Fatalf("A lead without waiting workers got %d notices, and %d records of a run remain.", len(got), told())
	}

	// A wait answered within two minutes sends nothing, and a new wait starts its own run.
	later := now.Add(41 * time.Minute)
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "edit", AskedAt: later, Answerer: lead2})
	f.sweepAt(t, later.Add(time.Minute))
	waits.set(workers[0].agent, nil)
	f.sweepAt(t, later.Add(3*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("A wait answered within two minutes sent %d notices.", len(got))
	}
	waits.set(workers[1].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, AskedAt: later.Add(4 * time.Minute), Answerer: lead2})
	f.sweepAt(t, later.Add(5*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatal("A new wait was told before its own two minutes.")
	}
	f.sweepAt(t, later.Add(6*time.Minute))
	if got := notices.take(); len(got) != 1 {
		t.Fatalf("A new wait passed %d notices after two minutes, want 1.", len(got))
	}
}

// TestWaitNoticesSkipEndedLead checks that a lead that is no longer living gets no wait notice.
func TestWaitNoticesSkipEndedLead(t *testing.T) {
	f, waits, notices, workers := waitingFixture(t)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, AskedAt: now,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD})
	storetest.Exec(t, f.observer, "UPDATE agents SET state = 'stopped' WHERE id = $1", f.leadReport.agent)
	f.sweepAt(t, now.Add(3*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("A stopped lead got %d wait notices.", len(got))
	}
}

// TestWaitNoticesOnlyForTheLeadsAnswers checks the owner's decision of 2026-12-04 that a lead gets
// a notice only for a request that it can answer itself: a worker whose requests only the owner
// can answer sends no notice, and a worker with both kinds is told by the oldest that the lead can
// answer, with their count and from when that request was asked.
func TestWaitNoticesOnlyForTheLeadsAnswers(t *testing.T) {
	f, waits, notices, workers := waitingFixture(t)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	lead := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	owner := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER
	waits.set(workers[0].agent, &RequestWait{ID: "o1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, AskedAt: now, Answerer: owner})
	waits.set(workers[1].agent, &RequestWait{ID: "q1", Question: true, Text: "Which branch?", AskedAt: now})
	f.sweepAt(t, now.Add(30*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("Requests that only the owner can answer sent the lead %d notices.", len(got))
	}

	waits.setAll(workers[0].agent,
		RequestWait{ID: "o1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, AskedAt: now, Answerer: owner},
		RequestWait{ID: "l1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", AskedAt: now.Add(31 * time.Minute), Answerer: lead},
		RequestWait{ID: "l2", Action: linkv1.RequestAction_REQUEST_ACTION_READ, AskedAt: now.Add(32 * time.Minute), Answerer: lead})
	f.sweepAt(t, now.Add(32*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatal("A request of the lead was told before its own two minutes, counted from an older request of the owner.")
	}
	f.sweepAt(t, now.Add(33*time.Minute))
	got := notices.take()
	if len(got) != 1 || len(got[0].Waiting.Workers) != 1 {
		t.Fatalf("The sweep passed %d notices, want 1 about one worker.", len(got))
	}
	if told := got[0].Waiting.Workers[0]; told.ID != workers[0].agent || told.Wait.ID != "l1" || told.Wait.Open != 2 || told.Wait.Answerer != lead {
		t.Fatalf("The notice names %+v, want the first request that the lead can answer, of 2.", told)
	}
}

// TestWaitNoticeIsNotSentStale checks review finding 6 of issue 1904: a wait notice that the lead
// cannot receive when the sweep makes it is not kept with its text. The sweep tells the lead again
// once it can receive a notice, from the waits as they are then, and tells it nothing when no
// request that it may answer still waits.
func TestWaitNoticeIsNotSentStale(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	lead := f.leadReport
	f.service.RegisterWaitNotices(func(_ context.Context, _ *store.Tx, change WorkerChange) (string, error) {
		var ids []string
		for _, worker := range change.Waiting.Workers {
			ids = append(ids, worker.Wait.ID)
		}
		return "notice: waits " + strings.Join(ids, ","), nil
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	answerer := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	told := func() []string {
		return storetest.Rows[string](t, f.observer, `
SELECT text FROM thread_items WHERE agent_id = $1 AND origin = 'notice' AND text LIKE 'notice: waits%' ORDER BY number`, lead.agent)
	}
	// A lead whose run mode is changing cannot receive a notice.
	busy := func(on bool) {
		if on {
			storetest.Exec(t, f.observer, "UPDATE agents SET handoff_mode = 2 WHERE id = $1", lead.agent)
			return
		}
		storetest.Exec(t, f.observer, "UPDATE agents SET handoff_mode = NULL WHERE id = $1", lead.agent)
	}

	// The lead cannot receive a notice when the edit's notice is due.
	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now, Answerer: answerer})
	busy(true)
	f.sweepAt(t, now.Add(2*time.Minute))
	if queued := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", lead.agent); queued != 0 {
		t.Fatalf("The sweep kept %d wait notices for a lead that cannot receive them.", queued)
	}
	// The edit now waits for the owner, and the other worker asks something that the lead may answer.
	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER})
	waits.set(workers[1].agent, &RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_READ, AskedAt: now.Add(10 * time.Second), Answerer: answerer})
	busy(false)
	f.sweepAt(t, now.Add(3*time.Minute))
	if got := told(); len(got) != 1 || got[0] != "notice: waits r1" {
		t.Fatalf("The lead was told %q, want the read alone.", got)
	}

	// A notice that waits while no request of the lead's remains is dropped.
	waits.set(workers[0].agent, &RequestWait{ID: "e2", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now.Add(20 * time.Minute), Answerer: answerer})
	busy(true)
	f.sweepAt(t, now.Add(23*time.Minute))
	waits.set(workers[0].agent, nil)
	waits.set(workers[1].agent, nil)
	busy(false)
	f.sweepAt(t, now.Add(24*time.Minute))
	if got := told(); len(got) != 1 {
		t.Fatalf("The lead was told %q after its requests closed.", got)
	}
}

// TestWaitNoticeDoesNotJoinTheUsageQueue checks issues 1904 and 134 together: a wait notice to an
// idle lead whose account is out of usage is not stored in the queue of the account's reset, where
// its text would grow stale. The sweep after the reset tells the lead of the waits as they are then.
func TestWaitNoticeDoesNotJoinTheUsageQueue(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	lead := f.leadReport
	f.service.RegisterWaitNotices(func(_ context.Context, _ *store.Tx, change WorkerChange) (string, error) {
		var ids []string
		for _, worker := range change.Waiting.Workers {
			ids = append(ids, worker.Wait.ID)
		}
		return "notice: waits " + strings.Join(ids, ","), nil
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	// The account of every start is out of usage until the test says otherwise.
	var out atomic.Bool
	out.Store(true)
	f.service.SetUsageHold(func(context.Context, machines.Querier, string, string) (string, time.Time, bool, error) {
		if out.Load() {
			return "account", now.Add(time.Hour), true, nil
		}
		return "account", time.Time{}, true, nil
	})
	answerer := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	notices := func() []string {
		return storetest.Rows[string](t, f.observer, `
SELECT text FROM thread_items WHERE agent_id = $1 AND text LIKE 'notice: waits%' ORDER BY number`, lead.agent)
	}

	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now, Answerer: answerer})
	f.sweepAt(t, now.Add(2*time.Minute))
	if got := notices(); len(got) != 0 {
		t.Fatalf("The wait notice %q was stored for a lead whose account is out of usage.", got)
	}
	if queued := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1", lead.agent); queued != 0 {
		t.Fatalf("%d messages wait in the lead's queue of the reset, want none.", queued)
	}
	// The edit now waits for the owner, and the other worker asks something that the lead may answer.
	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER})
	waits.set(workers[1].agent, &RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_READ, AskedAt: now.Add(10 * time.Second), Answerer: answerer})
	out.Store(false)
	f.sweepAt(t, now.Add(3*time.Minute))
	if got := notices(); len(got) != 1 || got[0] != "notice: waits r1" {
		t.Fatalf("After the reset the lead was told %q, want the read alone.", got)
	}
}

// TestWaitNoticeKeepsOtherNotices checks review round 2 of issue 1904: a wait notice that the
// lead cannot receive never removes another notice. A worker's notice of its finished turn that
// arrives from another machine while the sweep runs reaches the lead once it can receive it.
func TestWaitNoticeKeepsOtherNotices(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	lead := f.leadReport
	arrived := false
	f.service.RegisterWaitNotices(func(ctx context.Context, tx *store.Tx, change WorkerChange) (string, error) {
		if !arrived {
			arrived = true
			// The notice of another machine commits while the sweep of the lead's machine runs.
			if err := f.service.SendNotice(ctx, tx, "elsewhere", change.LeadID, workers[1].agent, "notice: the second builder finished"); err != nil {
				return "", err
			}
		}
		return "notice: waits", nil
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD})
	storetest.Exec(t, f.observer, "UPDATE agents SET handoff_mode = 2 WHERE id = $1", lead.agent)
	f.sweepAt(t, now.Add(2*time.Minute))
	storetest.Exec(t, f.observer, "UPDATE agents SET handoff_mode = NULL WHERE id = $1", lead.agent)
	f.sweepAt(t, now.Add(3*time.Minute))
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND origin = 'notice' AND text = 'notice: the second builder finished')`, lead.agent) {
		t.Fatal("The notice of the second builder's finished turn did not reach the lead.")
	}
}

// TestWaitNoticeFollowsStoredNoticesInOneSweep checks review round 2 of issue 1904: a sweep first
// delivers the stored notices of a lead that can receive them, and then its wait notice, so that a
// stored notice ahead does not hold the wait notice back until the next sweep.
func TestWaitNoticeFollowsStoredNoticesInOneSweep(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	lead := f.leadReport
	f.service.RegisterWaitNotices(func(context.Context, *store.Tx, WorkerChange) (string, error) {
		return "notice: waits", nil
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	waits.set(workers[0].agent, &RequestWait{ID: "e1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, AskedAt: now,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD})
	// A notice from another machine waits for the sweep of the lead's machine.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SendNotice(ctx, tx, "elsewhere", lead.agent, workers[1].agent, "notice: the second builder finished")
	})
	f.sweepAt(t, now.Add(2*time.Minute))
	got := storetest.Rows[string](t, f.observer, `
SELECT text FROM thread_items WHERE agent_id = $1 AND origin = 'notice' ORDER BY number`, lead.agent)
	if len(got) != 2 || got[0] != "notice: the second builder finished" || got[1] != "notice: waits" {
		t.Fatalf("One sweep delivered %q, want the stored notice and then the wait notice.", got)
	}
}
