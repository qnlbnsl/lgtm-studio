package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of finding m2 of the conformance review of full survival: a start whose record was
// still pending when the machine restarted ends with "machine restarted", so that the server
// resumes it by itself, and not with "client restarted".

// pendingRecord writes the pending record of a start, as the client leaves it before a keeper
// takes the start over. The record is written as raw JSON, so that the test reads the fields that
// the client writes, whatever the struct calls them.
func pendingRecord(t *testing.T, r *Runner, agent, start, checkout string, fields map[string]any) {
	t.Helper()
	var stat unix.Stat_t
	if unix.Stat(checkout, &stat) != nil {
		t.Fatal("read the start's folder")
	}
	record := map[string]any{
		"agent_id": agent, "start_id": start, "run_id": "client-run-before", "phase": guardPendingLaunch,
		"checkout_path": checkout, "device": uint64(stat.Dev), "inode": stat.Ino,
		"supervisor_pid": 0, "supervisor_start_time": 0, "guard_pid": 0, "group_id": 0, "guard_start_time": 0,
		"boot_identity": "", "unborn": false,
	}
	for key, value := range fields {
		record[key] = value
	}
	data, err := json.Marshal(record)
	if err != nil || os.WriteFile(r.journalPath(start), data, 0o600) != nil {
		t.Fatal("write the pending record")
	}
}

// After a restart of the machine, a start whose record was pending reports AgentStartFailed with
// "machine restarted", and a handover whose record was pending reports AgentEnded with it.
func TestPendingRecordsReportAMachineRestart(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	folders := map[string]string{}
	for _, name := range []string{"start", "handover"} {
		folders[name] = filepath.Join(root, name)
		if os.Mkdir(folders[name], 0o700) != nil {
			t.Fatal("make the start's folder")
		}
	}
	buffer := &keeperBuffer{}
	r := survivalRunner(t, root, "", buffer)
	pendingRecord(t, r, "lead-pending", "start-pending", folders["start"], map[string]any{"pending_boot": "an-earlier-boot"})
	pendingRecord(t, r, "worker-handed", "start-handed", folders["handover"], map[string]any{
		"pending_boot": "an-earlier-boot", "handover": true,
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := r.Recover(ctx); err != nil {
		t.Fatalf("the client did not recover: %v", err)
	}
	failed := buffer.wait(t, ctx, "the end of the pending start", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == "start-pending" || e.GetAgentStartFailed().GetStartId() == "start-pending"
	})
	if failed.GetAgentStartFailed().GetReason() != survivalMachineRestarted {
		t.Fatalf("the pending start was reported as %v, want AgentStartFailed with machine restarted", failed.GetReport())
	}
	ended := buffer.wait(t, ctx, "the end of the pending handover", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == "start-handed" || e.GetAgentStartFailed().GetStartId() == "start-handed"
	})
	if ended.GetAgentEnded().GetReason() != survivalMachineRestarted {
		t.Fatalf("the pending handover was reported as %v, want AgentEnded with machine restarted", ended.GetReport())
	}
}

// The pending record of a start names the boot of the machine before any process of the start is
// launched.
func TestPendingStartRecordNamesTheBoot(t *testing.T) {
	t.Parallel()
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"))
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal("read the boot identity")
	}
	pending := make(chan map[string]any, 1)
	var path string
	f.checkpoint = func(_ context.Context, name, _, _ string, _ uint64) error {
		if name != "before-guard-spawn" {
			return nil
		}
		var record map[string]any
		if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &record) != nil {
			record = nil
		}
		pending <- record
		return nil
	}
	r, cancel := f.open(t, "client-run-one")
	defer cancel()
	path = r.journalPath(runnerStart)
	if outcome := run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	record := <-pending
	if record == nil || record["phase"] != guardPendingLaunch || record["pending_boot"] != boot {
		t.Fatalf("the pending record of the start was %v, want it to name the boot %q", record, boot)
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := r.EndAgents(shutdown); err != nil {
		t.Fatalf("the client did not end its agents: %v", err)
	}
}
