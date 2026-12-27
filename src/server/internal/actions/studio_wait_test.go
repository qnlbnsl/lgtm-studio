package actions

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type deliveryMachines struct {
	mu            sync.Mutex
	base          studioMachines
	other         *fakeLink
	started       chan struct{}
	release       chan struct{}
	offline       map[string]bool
	lost          map[string]bool // commits nobody has
	empty         bool
	missingDigest bool
	calls         int
}

func (z *deliveryMachines) Online(m string) bool { return !z.offline[m] }
func (z *deliveryMachines) Call(ctx context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	z.mu.Lock()
	z.calls++
	off := z.offline[machine]
	z.mu.Unlock()

	if off {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	scan := req.Call.GetRepositoryScan()
	if scan == nil {
		if z.other != nil {
			return z.other.Call(ctx, machine, req)
		}
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	if z.started != nil && machine == laptop {
		select {
		case z.started <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
		case <-z.release:
		}
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	r, err := z.base.Call(ctx, machine, req)
	if z.empty {
		*r.Reply.GetRepositoryScan() = web.RepositoryInventory{}
	}
	if z.missingDigest {
		r.Reply.GetRepositoryScan().StudioWorkflows = nil
	}
	if z.lost[scan.TriggerCommit] {
		r.Reply.GetRepositoryScan().Head = ""
	}
	return r, err
}

func (f *fixture) deliveryExec(q string, a ...any) {
	f.t.Helper()
	f.step(f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, q, a...); return err }))
}
func (f *fixture) deliveryCount(q string) (n int) {
	f.t.Helper()
	f.step(f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error { return tx.QueryRow(ctx, q).Scan(&n) }))
	return
}
func (f *fixture) subscribe(event string) {
	f.t.Helper()
	f.deliveryExec(`INSERT INTO studio_action_triggers VALUES($1,'r1','f1','main',$2,$2,$1,$3,$4)`, event, headOne, checkYml, fixtureDigest)
}
func (f *fixture) deliverMerge(commit string) {
	f.t.Helper()
	f.step(f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error { return f.part.MergeFinished(ctx, tx, "p1", commit) }))
}

const pendingCount = "SELECT count(*) FROM studio_deliveries"
const studioCount = "SELECT count(*) FROM action_runs WHERE subscription_id<>''"

func TestStudioLate(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{offline: map[string]bool{laptop: true}}
	f.part.SetMachines(z)
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	if z.calls != 0 || f.deliveryCount(pendingCount) != 1 {
		t.Fatal("probed offline approval or lost pending delivery")
	}
	f.now = f.now.Add(30 * 24 * time.Hour)
	z.offline = nil
	f.step(f.part.fireStudio(t.Context()))
	runs := f.runs(place{repositoryID: "r1"})
	if z.calls != 0 || f.deliveryCount(pendingCount) != 0 || len(runs) != 1 || runs[0].State != web.RunState_RUN_STATE_SKIPPED || runs[0].Reason != studioLifetime {
		t.Fatalf("expired: %v", runs)
	}
}

func TestStudioGrow(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{lost: map[string]bool{}}
	f.part.SetMachines(z)
	f.subscribe(studioevents.MergeFinished)
	for i := range 100 {
		c := fmt.Sprintf("%040x", i+1)
		z.lost[c] = true
		f.now = f.now.Add(time.Second)
		f.deliverMerge(c)
	}
	if f.deliveryCount(pendingCount) != studioCapacity || f.deliveryCount("SELECT count(*) FROM action_runs WHERE state=7 AND reason<>''") != 100-studioCapacity || f.deliveryCount("SELECT count(*) FROM action_runs WHERE commit='"+fmt.Sprintf("%040x", 1)+"'") != 1 {
		t.Fatal("missing visible oldest overflow")
	}
	for range studioCapacity / studioBatch {
		z.calls = 0
		f.step(f.part.fireStudio(t.Context()))
		if z.calls != 1+2*studioBatch {
			t.Fatalf("wanted one main read and two commit probes per delivery, got %d", z.calls)
		}
	}
	z.calls = 0
	f.step(f.part.fireStudio(t.Context()))
	if z.calls != 0 {
		t.Fatal("retried before pause")
	}
	f.now = f.now.Add(2 * time.Second)
	f.step(f.part.fireStudio(t.Context()))
	if z.calls == 0 || f.deliveryCount("SELECT count(*) FROM studio_deliveries WHERE attempts=2 AND retry_at="+fmt.Sprint(f.now.Add(4*time.Second).UnixMilli())) != studioBatch {
		t.Fatal("pause did not grow")
	}
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(studioCount+" AND state=1") != 1 {
		t.Fatal("new delivery starved")
	}
}

func TestStudioDispatchBlocked(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{}
	f.part.SetMachines(z)
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	z.offline = map[string]bool{laptop: true}
	z.other = f.link
	f.list(place{projectID: "p1"})
	ordinary := f.run("p1", checkYml).GetId()
	z.calls = 0
	for range 5 {
		f.now = f.now.Add(time.Hour)
		f.step(f.part.fireStudio(t.Context()))
		f.step(f.part.dispatch(t.Context()))
	}
	sent := runActions(f.link.sent())
	if len(sent) != 1 || sent[0].RunId != ordinary || z.calls != 0 {
		t.Fatalf("offline approval blocked ordinary runs: %v, calls %d", sent, z.calls)
	}
	f.deliveryExec("UPDATE action_runs SET state=3,ended_at=clock_timestamp() WHERE id=$1", ordinary)
	z.offline = nil
	f.now = f.now.Add(19 * time.Hour)
	f.step(f.part.fireStudio(t.Context()))
	if len(f.link.sent()) != 1 || f.deliveryCount(studioCount+" AND state=7 AND reason<>''") != 1 {
		t.Fatal("expired queued event ran or did not explain expiry")
	}
}

func TestStudioGitFailureKeepsApproval(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{empty: true} // empty inventory: what a failed rev-parse gives
	f.part.SetMachines(z)
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount("SELECT count(*) FROM studio_action_triggers") != 1 || f.deliveryCount(pendingCount) != 1 {
		t.Fatal("failed read removed approval")
	}
	z.empty = false
	z.missingDigest = true
	f.now = f.now.Add(time.Minute)
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(pendingCount) != 1 {
		t.Fatal("missing workflow digest retired the approval")
	}
	z.missingDigest = false
	f.now = f.now.Add(time.Minute)
	f.step(f.part.fireStudio(t.Context()))
	z.empty = true
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(studioCount+" AND state=1") != 1 || len(f.link.sent()) != 0 {
		t.Fatal("empty recheck did not wait")
	}
	z.empty = false
	z.missingDigest = true
	f.now = f.now.Add(time.Minute)
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(studioCount+" AND state=1") != 1 || len(f.link.sent()) != 0 {
		t.Fatal("missing workflow digest on recheck did not wait")
	}
	z.missingDigest = false
	f.now = f.now.Add(time.Minute)
	f.step(f.part.fireStudio(t.Context()))
	if len(f.link.sent()) != 1 {
		t.Fatal("missing delivery after successful read")
	}
}

func TestStudioNoFolderTask(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{}
	f.part.SetMachines(z)
	f.subscribe(studioevents.TaskCompleted)
	f.deliveryExec(`ALTER TABLE tasks ADD COLUMN project_id text, ADD COLUMN last_event_number int, ADD COLUMN commit text, ADD COLUMN state text`)
	f.deliveryExec(`INSERT INTO tasks(id,number,project_id,last_event_number) VALUES('t',1,'p1',1)`)
	f.deliveryExec(`UPDATE agents SET worktree_path=NULL`)
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return f.part.TaskCompleted(ctx, tx, "t", "") }))
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(pendingCount) != 1 || f.deliveryCount(studioCount) != 0 {
		t.Fatal("task used unrelated checkout")
	}
	f.deliveryExec("UPDATE repositories SET main_branch='trunk'")
	f.now = f.now.Add(triggerHorizon)
	f.step(f.part.fireStudio(t.Context()))
	if f.deliveryCount(pendingCount) != 0 || f.deliveryCount("SELECT count(*) FROM action_runs WHERE state=7 AND commit='' AND reason<>''") != 1 {
		t.Fatal("hidden delivery did not expire")
	}
}

func TestStudioWithdrawRace(t *testing.T) {
	f := newFixture(t)
	z := &deliveryMachines{}
	f.part.SetMachines(z)

	for i := range 60 {
		f.subscribe(studioevents.MergeFinished)
		f.deliverMerge(fmt.Sprintf("%040x", i+1))
		sent := len(f.link.sent())
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				if err := f.part.studioPass().deliverPending(t.Context()); err != nil {
					t.Error("fire", err)
				}
			})
		}
		wg.Go(func() {
			time.Sleep(time.Duration(i%12) * time.Millisecond)
			if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE repository_id='r1'")
				return err
			}); err != nil {
				t.Error("withdraw", err)
			}
		})
		wg.Wait()
		n := f.deliveryCount(studioCount + " AND state=1")
		if n > 1 {
			t.Fatalf("round %d made duplicate runs", i)
		}
		f.step(f.part.fireStudio(t.Context()))
		if len(f.link.sent()) != sent || f.deliveryCount(studioCount+" AND state=1") != 0 || f.deliveryCount(pendingCount) != 0 {
			t.Fatalf("round %d: a withdrawn trigger was sent or stayed", i)
		}
	}
}

func TestStudioHungSource(t *testing.T) {
	f := newFixture(t)
	f.deliveryExec("UPDATE projects SET nightly_full_run=false")
	z := &deliveryMachines{other: f.link, started: make(chan struct{}, 1), release: make(chan struct{})}
	f.part.SetMachines(z)
	f.list(place{projectID: "p1"})
	f.subscribe(studioevents.MergeFinished)
	for i := range 5 {
		f.deliverMerge(fmt.Sprintf("%040x", i+1))
	}
	f.part.limits.Tick = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.part.RunLoop(ctx) }()
	defer func() { close(z.release); cancel(); <-done }()
	select {
	case <-z.started:
	case <-time.After(3 * time.Second):
		t.Fatal("source never probed")
	}
	ordinary := f.run("p1", checkYml).GetId()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, r := range runActions(f.link.sent()) {
			if r.RunId == ordinary {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("ordinary run waited on unrelated source")
}

func TestStudioOutboxExpiry(t *testing.T) {
	f := newFixture(t)
	f.now = time.Now().UTC()
	f.part.SetMachines(&studioMachines{})
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	f.step(f.part.fireStudio(t.Context()))
	sent := f.link.sent()
	if len(sent) != 1 {
		t.Fatal("expected one stored command")
	}
	command := sent[0].command
	run := command.GetRunAction()
	check := func(want bool) {
		t.Helper()
		f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			ok, err := CheckCommandWorkflow(ctx, tx, desk, run)
			if err == nil && ok != want {
				t.Errorf("outbox allowed=%v, want %v", ok, want)
			}
			return err
		}))
	}
	check(true)
	f.deliveryExec("UPDATE action_triggers SET handled_at=$1", f.now.Add(-triggerHorizon-time.Minute))
	check(false)
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.part.settleRun(ctx, tx, link.Settlement{MachineID: desk, Command: command, Outcome: link.OutcomeExpired})
	}))
	if got := f.one(run.RunId); got.State != web.RunState_RUN_STATE_SKIPPED || got.Reason != studioLifetime {
		t.Fatal(got)
	}
}

func TestStudioQueuedOverflow(t *testing.T) {
	f := newFixture(t)
	f.part.SetMachines(&studioMachines{})
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(t.Context()))
	for i := range studioCapacity {
		f.now = f.now.Add(time.Second)
		f.deliverMerge(fmt.Sprintf("%040x", i+1))
	}
	if f.deliveryCount(pendingCount) != studioCapacity || f.deliveryCount(studioCount+" AND state=7 AND reason<>''") != 1 {
		t.Fatal("oldest queued delivery did not expire first")
	}
}

func TestStudioOfflinePause(t *testing.T) {
	for _, away := range []time.Duration{time.Minute, 10 * time.Minute, time.Hour} {
		t.Run(away.String(), func(t *testing.T) {
			f := newFixture(t)
			z := &deliveryMachines{offline: map[string]bool{laptop: true}}
			f.part.SetMachines(z)
			f.subscribe(studioevents.MergeFinished)
			f.deliverMerge(merged)
			// Visit the same number of passes at the beginning and near the end
			// of the outage without making the test wait on a wall clock.
			back := f.now.Add(away)
			for _, start := range []time.Time{f.now, back.Add(-20 * time.Second)} {
				f.now = start
				for range 20 {
					f.step(f.part.fireStudio(t.Context()))
					f.now = f.now.Add(time.Second)
				}
			}
			if z.calls != 0 || f.deliveryCount(pendingCount+" WHERE attempts=0") != 1 {
				t.Error("offline checks counted as failed probes")
			}
			z.offline = nil
			f.step(f.part.fireStudio(t.Context()))
			if f.deliveryCount(studioCount+" AND state=1") != 1 {
				t.Fatal("first pass after reconnect missed the delivery")
			}
		})
	}
}

func TestStudioOfflineTaskBackoff(t *testing.T) {
	f := newFixture(t)
	f.subscribe(studioevents.TaskCompleted)
	f.deliveryExec("UPDATE agents SET branch='project-branch'")
	f.deliveryExec(`ALTER TABLE tasks ADD COLUMN project_id text, ADD COLUMN last_event_number int, ADD COLUMN commit text, ADD COLUMN state text`)
	f.deliveryExec(`INSERT INTO tasks(id,number,project_id,last_event_number) VALUES('t',1,'p1',1)`)
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return f.part.TaskCompleted(ctx, tx, "t", "") }))
	checkOfflineTask(f, desk)
}

func checkOfflineTask(f *fixture, machine string) {
	t := f.t
	z := &deliveryMachines{offline: map[string]bool{machine: true}}
	f.part.SetMachines(z)
	f.part.limits.Now = func() time.Time { return f.now }
	for range 30 {
		f.step(f.part.studioPass().deliverPending(t.Context()))
		f.now = f.now.Add(time.Second)
	}
	if z.calls != 4 || f.deliveryCount(pendingCount+" WHERE attempts=4") != 1 {
		t.Errorf("expected four main branch reads after 30 seconds, got %d", z.calls)
	}
	// The stream of machine calls can return without a new admission, so
	// even a long wait looks again about once a minute.
	for range 60 {
		f.step(f.part.studioPass().deliverPending(t.Context()))
		f.now = f.now.Add(time.Minute)
	}
	calls := z.calls
	for range 70 {
		f.step(f.part.studioPass().deliverPending(t.Context()))
		f.now = f.now.Add(time.Second)
	}
	if z.calls == calls {
		t.Error("a long wait did not look again for more than a minute")
	}
	z.offline = nil
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.part.admitActions(ctx, tx, link.Admission{MachineID: machine})
	}))
	f.step(f.part.studioPass().deliverPending(t.Context()))
	if f.deliveryCount(pendingCount) != 0 {
		t.Error("reconnected machine did not wake delivery")
	}
}
