package agents

import (
	"context"
	"strings"
	"sync"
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

// fakeWaits stands in for the Requests part: the open requests of each agent.
type fakeWaits struct {
	mu    sync.Mutex
	waits map[string]RequestWait
}

func (w *fakeWaits) set(agentID string, wait *RequestWait) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if wait == nil {
		delete(w.waits, agentID)
		return
	}
	w.waits[agentID] = *wait
}

func (w *fakeWaits) hooks() RequestHooks {
	return RequestHooks{
		Waits: func(_ context.Context, _ machines.Querier, ids []string) (map[string]RequestWait, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			found := map[string]RequestWait{}
			for _, id := range ids {
				if wait, ok := w.waits[id]; ok {
					found[id] = wait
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
	waits := &fakeWaits{waits: map[string]RequestWait{}}
	f.service.RegisterRequestHooks(waits.hooks())
	notices := new(waitNotices)
	f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
		notices.mu.Lock()
		defer notices.mu.Unlock()
		if change.Kind == WorkerWaiting {
			notices.changes = append(notices.changes, change)
		}
		return nil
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
// oldest open request, screened, with the owner as the one who must answer, and nothing for a
// worker that does not wait.
func TestWorkerWaitShowsInList(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	asked := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
		Text: "make release\nsecond line", AskedAt: asked, Open: 2})

	listed := f.listWorkers(t)
	wait := listed[workers[0].agent].Wait
	if wait == nil {
		t.Fatal("The waiting worker is listed without its wait.")
	}
	want := RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: asked, Open: 2,
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}
	if *wait != want {
		t.Fatalf("The wait is %+v, want %+v.", *wait, want)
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
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: now, Open: 1})
	waits.set(workers[1].agent, &RequestWait{Question: true, Text: "Which branch?", AskedAt: now.Add(30 * time.Second), Open: 1})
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
	if wait := got[0].Waiting.Workers[1]; !wait.Wait.Question || wait.Wait.Text != "Which branch?" || wait.Name == "" ||
		wait.Wait.Answerer != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER {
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
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "edit", AskedAt: later, Open: 1})
	f.sweepAt(t, later.Add(time.Minute))
	waits.set(workers[0].agent, nil)
	f.sweepAt(t, later.Add(3*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("A wait answered within two minutes sent %d notices.", len(got))
	}
	waits.set(workers[1].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, AskedAt: later.Add(4 * time.Minute), Open: 1})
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
	waits.set(workers[0].agent, &RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, AskedAt: now, Open: 1})
	storetest.Exec(t, f.observer, "UPDATE agents SET state = 'stopped' WHERE id = $1", f.leadReport.agent)
	f.sweepAt(t, now.Add(3*time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("A stopped lead got %d wait notices.", len(got))
	}
}
