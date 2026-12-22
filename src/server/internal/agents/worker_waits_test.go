package agents

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The waits of workers, issue 1904, first part. The Requests part is replaced by a map of open
// requests that each case changes, and the sweep runs with a controlled clock.

// TestWaitTextScreensOneLine checks the screen of a request's short text: the first line with
// text, no control characters, no invalid bytes, and at most 256 bytes cut at a whole character.
func TestWaitTextScreensOneLine(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
			if got := waitText(c.in); got != c.want {
				t.Fatalf("waitText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
	if got := waitText("a" + long); len(got) > waitTextBytes || !strings.HasPrefix(got, "a") || !strings.HasSuffix(got, "é") {
		t.Fatalf("A text with an odd cut is %d bytes and ends in %q.", len(got), got[len(got)-2:])
	}
}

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

// waitingFixture starts two builders of the fixture's lead and ends the lead's turn, so that both
// builders work and the lead is idle.
func waitingFixture(t *testing.T) (*workersFixture, *fakeWaits, [2]reportLead) {
	t.Helper()
	f := newWorkersFixture(t, 4)
	waits := &fakeWaits{waits: map[string][]RequestWait{}}
	f.service.RegisterRequestHooks(waits.hooks())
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
	return f, waits, workers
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
	t.Parallel()
	f, waits, workers := waitingFixture(t)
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

func TestPermissionWaitIsOnePrivatePost(t *testing.T) {
	t.Parallel()
	f, waits, workers := waitingFixture(t)
	if err := f.db.Migrate(t.Context(), append(workersParts(), board.Migrations())...); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.db, f.registry, nil)
	f.service.WorkerBoard = b
	b.SetWake(f.service.WakeAgent)
	storetest.Exec(t, f.observer, "CREATE TABLE requests(id text PRIMARY KEY,open boolean);INSERT INTO requests VALUES ('permit',true)")
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	waits.set(workers[0].agent, &RequestWait{ID: "permit", Text: "private command", AskedAt: now, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD})
	waits.set(workers[1].agent, &RequestWait{ID: "owner", Text: "private prompt", AskedAt: now})
	f.commands.disconnect(f.connected)
	check := func(after time.Duration, expected int) {
		t.Helper()
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.watchWaits(ctx, tx, f.connected, now.Add(after))
		})
		if got := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM posts"); got != expected {
			t.Fatalf("after %v found %d posts", after, got)
		}
	}
	check(time.Minute, 0)
	check(3*time.Minute, 1)
	check(time.Hour, 1)
	if !storetest.Scalar[bool](t, f.observer, "SELECT count(*)=1 AND bool_and(text NOT LIKE '%private%') FROM agent_waiting_notices WHERE post_id IS NOT NULL") {
		t.Fatal("Missing, duplicated or unsafe permission handoff.")
	}
	storetest.Exec(t, f.observer, "UPDATE requests SET open=false")
	f.commands.connect(f.connected)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.sendWaitingNotices(ctx, tx, f.connected, "")
	})
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS(SELECT FROM agent_waiting_notices) OR EXISTS(SELECT FROM thread_items WHERE post_id IS NOT NULL)") {
		t.Fatal("The resolved permission survived reconnect.")
	}
}
