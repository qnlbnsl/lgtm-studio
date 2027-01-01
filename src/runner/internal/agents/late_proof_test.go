//go:build !windows

package agents

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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
			child := exec.Command("sleep", "3600")
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			end := func() { _ = child.Process.Kill(); _ = child.Wait(); close(ended) }
			var stop *time.Timer
			t.Cleanup(func() {
				if stop == nil || stop.Stop() {
					end()
				}
				<-ended
			})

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
				identity, err := nativeGuardIdentity(child.Process.Pid)
				if err != nil {
					return nil, err
				}
				record.Phase = guardGuarded
				// The supervisor is gone: no process has this number.
				record.SupervisorPID, record.SupervisorStartTime = 1<<30, 1
				record.GuardPID, record.GroupID = child.Process.Pid, identity.GroupID
				record.GuardStartTime, record.BootIdentity = identity.StartTime, identity.BootIdentity
				if err := writeGuardJournal(spec.JournalPath, record); err != nil {
					return nil, err
				}
				if test.ends == 0 {
					end()
				} else {
					stop = time.AfterFunc(test.ends, end)
				}
				var pipes [3]guardPipe
				if err := openGuardPipes(&pipes[0], &pipes[1], &pipes[2]); err != nil {
					return nil, err
				}
				closeGuardFiles(pipes[0].read, pipes[1].read, pipes[2].write)
				process := &guardProcess{control: pipes[0].write, Input: pipes[1].write, Output: pipes[2].read, done: make(chan struct{}), result: errGuardUnproved}
				close(process.done)
				return process, nil
			}}
			if test.ends == 0 {
				stop = time.NewTimer(0)
				<-stop.C
			}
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
