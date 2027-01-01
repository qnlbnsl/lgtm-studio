//go:build !windows

package agents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// startLateChild starts a process in a group of its own. end kills and reaps it once.
func startLateChild(t *testing.T) (child *exec.Cmd, end func()) {
	t.Helper()
	child = exec.Command("sleep", "3600")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	end = sync.OnceFunc(func() { _ = child.Process.Kill(); _ = child.Wait() })
	t.Cleanup(end)
	return child, end
}

// leaveLateChild records child as the group of a guard whose supervisor ended without a proof.
func leaveLateChild(t *testing.T, journal string, record guardJournal, child *exec.Cmd) *guardProcess {
	t.Helper()
	identity, err := nativeGuardIdentity(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	record.Phase = guardGuarded
	// The supervisor is gone: no process has this number.
	record.SupervisorPID, record.SupervisorStartTime = 1<<30, 1
	record.GuardPID, record.GroupID = child.Process.Pid, identity.GroupID
	record.GuardStartTime, record.BootIdentity = identity.StartTime, identity.BootIdentity
	if err := writeGuardJournal(journal, record); err != nil {
		t.Fatal(err)
	}
	var pipes [3]guardPipe
	if err := openGuardPipes(&pipes[0], &pipes[1], &pipes[2]); err != nil {
		t.Fatal(err)
	}
	closeGuardFiles(pipes[0].read, pipes[1].read, pipes[2].write)
	process := &guardProcess{control: pipes[0].write, Input: pipes[1].write, Output: pipes[2].read, done: make(chan struct{}), result: errGuardUnproved}
	close(process.done)
	return process
}

// lateExitFixture is a runner with one running agent, whose processes outlive their supervisor.
type lateExitFixture struct {
	runner *Runner
	lead   *lead
	dir    *os.File
	log    *lockedBuffer
	end    func()
	close  context.CancelFunc
	events atomic.Int32
}

func newLateExitFixture(t *testing.T) *lateExitFixture {
	t.Helper()
	root := t.TempDir()
	checkout := filepath.Join(root, "checkout")
	journals := filepath.Join(root, "runner")
	for _, dir := range []string{checkout, journals} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := &lateExitFixture{dir: dir, log: new(lockedBuffer), close: cancel}
	r := &Runner{ctx: ctx, stop: cancel, dir: journals, leads: make(map[string]*lead), done: make(chan struct{})}
	r.opts = Options{StateDir: root, Limit: 1, Logger: slog.New(slog.NewJSONHandler(f.log, nil)),
		Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
			return r.CommitRelease(event, func() (uint64, error) { f.events.Add(1); return 1, nil })
		}}
	l := newLead("agent", "start", "run")
	l.held, l.keepCheckout = true, true
	l.record.CheckoutPath = checkout
	r.leads[l.id] = l
	if r.claims.claimFor(l.id, l.agent, "", checkout, dir) != 0 {
		t.Fatal("the running agent could not claim its folder")
	}
	journal := r.journalPath(l.id)
	lease, err := openGuardLease(journal, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = lease.Close()
	child, end := startLateChild(t)
	l.process = leaveLateChild(t, journal, l.record, child)
	f.runner, f.lead, f.end = r, l, end
	return f
}

func (f *lateExitFixture) stop() <-chan error {
	done := make(chan error, 1)
	go func() {
		outcome, err := f.runner.Stop(context.Background(), &linkv1.StopAgent{AgentId: f.lead.agent, StartId: f.lead.id}, nil)
		if err == nil && outcome != actionDone {
			err = fmt.Errorf("the outcome is %s", outcome)
		}
		done <- err
	}()
	return done
}

func (f *lateExitFixture) faulted() error {
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	return f.runner.fault
}

// The stop of an agent whose processes outlive their supervisor ends with the proof that they are
// gone. Until then only this agent waits: the runner has no fault, and no start takes the folder
// (issue 2948).
func TestStopTakesALateProof(t *testing.T) {
	limit := lateProofLimit
	lateProofLimit = time.Second
	t.Cleanup(func() { lateProofLimit = limit })
	waits := func(t *testing.T, done <-chan error, wait time.Duration) {
		t.Helper()
		select {
		case err := <-done:
			t.Fatalf("the stop ended before the processes: %v", err)
		case <-time.After(wait):
		}
	}
	ends := func(t *testing.T, done <-chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the stop did not end")
			return nil
		}
	}

	t.Run("the processes end late", func(t *testing.T) {
		f := newLateExitFixture(t)
		done := f.stop()
		waits(t, done, 300*time.Millisecond)
		f.end()
		if err := ends(t, done); err != nil || f.faulted() != nil || f.events.Load() != 1 {
			t.Fatalf("the stop returned %v with the fault %v and %d reports", err, f.faulted(), f.events.Load())
		}
	})
	t.Run("the processes stay for long", func(t *testing.T) {
		f := newLateExitFixture(t)
		done := f.stop()
		waits(t, done, 2*time.Second)
		f.runner.mu.Lock()
		refusal := f.runner.claims.claimFor("other-start", "other-agent", "", f.lead.record.CheckoutPath, f.dir)
		f.runner.mu.Unlock()
		if refusal != reasonChanged || f.faulted() != nil || f.events.Load() != 0 {
			t.Fatalf("the folder's second claim gave %s with the fault %v and %d reports", refusal, f.faulted(), f.events.Load())
		}
		if !strings.Contains(f.log.String(), "agent_exit_unproved") {
			t.Fatal("the log does not name the agent whose processes stay")
		}
		f.end()
		if err := ends(t, done); err != nil || f.faulted() != nil || f.events.Load() != 1 {
			t.Fatalf("the stop returned %v with the fault %v and %d reports", err, f.faulted(), f.events.Load())
		}
	})
	t.Run("the runner stops first", func(t *testing.T) {
		f := newLateExitFixture(t)
		done := f.stop()
		waits(t, done, 300*time.Millisecond)
		if err := f.runner.Shutdown(t.Context()); !errors.Is(err, errGuardUnproved) || f.events.Load() != 0 {
			t.Fatalf("the shutdown returned %v with %d reports", err, f.events.Load())
		}
		<-done
	})
	t.Run("the record is damaged", func(t *testing.T) {
		f := newLateExitFixture(t)
		if err := os.WriteFile(f.runner.journalPath(f.lead.id), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ends(t, f.stop()); !errors.Is(err, errGuardUnproved) || f.faulted() == nil {
			t.Fatalf("the stop returned %v with the fault %v", err, f.faulted())
		}
	})
}

// A stop can arrive after the connection to the keeper closed and before its reader began the release.
func TestStopWaitsForTheKeepersReader(t *testing.T) {
	f := newLateExitFixture(t)
	f.end()
	near, far := net.Pipe()
	_ = far.Close()
	f.lead.process = nil
	f.lead.keeper = newKeeperLink(newKeeperConn(near), &keeperv1.Attached{}, 0)
	f.lead.keeper.conn.close()
	run, kept := f.runner.admitKept(&linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: f.lead.agent, StartId: f.lead.id,
	}}}, nil)
	if !kept {
		t.Fatal("the keeper's agent did not take the stop")
	}
	done := make(chan error, 1)
	go func() { _, err := run(context.Background()); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("the stop ended before the release: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	f.runner.keeperLost(f.lead, f.lead.keeper)
	if err := <-done; err != nil || f.events.Load() != 1 {
		t.Fatalf("the stop returned %v with %d reports", err, f.events.Load())
	}
}

// A check whose supervisor gave no proof keeps its answer once its processes are gone, and only then.
func TestGuardedCheckTakesALateProof(t *testing.T) {
	limit := lateProofLimit
	lateProofLimit = 2 * time.Second
	t.Cleanup(func() { lateProofLimit = limit })

	for _, test := range []struct {
		name   string
		ends   time.Duration
		proved bool
	}{
		{"the processes are gone", 0, true},
		{"the processes end late", 500 * time.Millisecond, true},
		{"the processes stay", time.Hour, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(root, "runner"), 0o700); err != nil {
				t.Fatal(err)
			}
			child, end := startLateChild(t)

			d := describer{stateDir: root, filter: fixtureFilter(), start: func(_ context.Context, spec guardSpec) (*guardProcess, error) {
				lease, err := openGuardLease(spec.JournalPath, true)
				if err != nil {
					return nil, err
				}
				_ = lease.Close()
				if err := prepareGuardJournal(spec.JournalPath, spec.Directory); err != nil {
					return nil, err
				}
				record, err := readGuardJournal(spec.JournalPath)
				if err != nil {
					return nil, err
				}
				process := leaveLateChild(t, spec.JournalPath, record, child)
				if test.ends == 0 {
					end()
				} else {
					time.AfterFunc(test.ends, end)
				}
				return process, nil
			}}
			err := d.guarded(t.Context(), adapterLaunch{Harness: "stand-in"}, 5*time.Second, func(context.Context, *guardProcess, *os.File) error { return nil })
			left, _ := filepath.Glob(filepath.Join(root, "describe-*"))
			records, _ := filepath.Glob(filepath.Join(root, "runner", "*.json"))
			if test.proved && (err != nil || len(left) != 0 || len(records) != 0) {
				t.Fatalf("the check returned %v and left %d folders and %d records", err, len(left), len(records))
			}
			if !test.proved && (!errors.Is(err, errGuardUnproved) || len(left) != 1 || len(records) != 1) {
				t.Fatalf("the check of a running process returned %v and left %d folders and %d records", err, len(left), len(records))
			}
		})
	}
}
