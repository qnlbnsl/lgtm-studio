package linktest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of full survival, part 1 of stage 1 (docs/specs/2026-12-01-full-survival-design.md,
// "Paired checks"), share these helpers with the restart checks of sprints 5, 6 and 9 that the
// design revised.
//
// Since stage 1, part 1, each agent runs under a keeper: a process of the client's program with the
// role agent-keeper, in a session of its own, which outlives the client. The client's record of a
// start names the keeper with the phase "kept". The record of the start's guard lies in the
// keeper's folder and has the phase "guarded", as the client's own record had before. The formats
// are the client's; a check reads them only to find the processes that it kills or watches.

// survivalKeptPhase is the phase of the client's record of a start that a keeper runs.
const survivalKeptPhase = "kept"

// survivalKeeperRole is the role of the client's program that a keeper runs.
const survivalKeeperRole = "agent-keeper"

// survivalKeeperBudget bounds the wait for a keeper and its agent after a kill. The supervisor's
// budget from the end of its control pipe to the proof is that of sprint 9.
const survivalKeeperBudget = 20 * time.Second

// survivalKeeperRecord is the part of the client's record of a kept start that the checks read.
type survivalKeeperRecord struct {
	AgentID      string `json:"agent_id"`
	StartID      string `json:"start_id"`
	Phase        string `json:"phase"`
	KeeperPID    int    `json:"keeper_pid"`
	KeeperDir    string `json:"keeper_dir"`
	KeeperBoot   string `json:"keeper_boot"`
	BootIdentity string `json:"boot_identity"`
}

func survivalRecordPath(stateDir, startID string) string {
	return filepath.Join(stateDir, "runner", sprintNineGuardFile(startID))
}

func readSurvivalKeeper(stateDir, startID string) (survivalKeeperRecord, bool) {
	data, err := os.ReadFile(survivalRecordPath(stateDir, startID))
	var record survivalKeeperRecord
	return record, err == nil && json.Unmarshal(data, &record) == nil
}

// innerPath is the record of the guard that the keeper's runner started.
func (r survivalKeeperRecord) innerPath(stateDir string) (string, bool) {
	if r.KeeperDir == "" || filepath.Dir(r.KeeperDir) != filepath.Join(stateDir, "runner") {
		return "", false
	}
	return filepath.Join(r.KeeperDir, "runner", sprintNineGuardFile(r.StartID)), true
}

// survivalIsKeeper reports whether a living process runs the client's program as a keeper. Its
// command line is the program followed by the role.
func survivalIsKeeper(pid int) bool {
	if pid <= 1 || !lifecycleProcessAlive(pid) {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	args := bytes.Split(bytes.TrimRight(data, "\x00"), []byte{0})
	return len(args) == 2 && string(args[1]) == survivalKeeperRole
}

// survivalKeeperOf waits for the kept record of a start and requires its keeper alive.
func survivalKeeperOf(t *testing.T, stateDir, startID string) survivalKeeperRecord {
	t.Helper()
	var record survivalKeeperRecord
	waitFor(t, survivalKeeperBudget, "the kept record of the start", func() bool {
		var ok bool
		record, ok = readSurvivalKeeper(stateDir, startID)
		return ok && record.Phase == survivalKeptPhase && record.KeeperPID > 1
	})
	if record.StartID != startID || !survivalIsKeeper(record.KeeperPID) {
		t.Fatal("The kept record of the start names no living keeper.")
	}
	return record
}

// survivalGuard waits for the guarded record inside a start's keeper and requires its supervisor and
// its agent's group alive. The group was recorded by the client for this check's own agent; a check
// that fails leaves it to the cleanup, which kills it.
func survivalGuard(t *testing.T, stateDir, startID string) sprintNineGuardRecord {
	t.Helper()
	keeper := survivalKeeperOf(t, stateDir, startID)
	path, ok := keeper.innerPath(stateDir)
	if !ok {
		t.Fatal("The kept record of the start names a keeper folder outside the client's state folder.")
	}
	var record sprintNineGuardRecord
	waitFor(t, survivalKeeperBudget, "the guarded record inside the keeper", func() bool {
		data, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(data, &record) == nil && record.Phase == lifecycleGuardedPhase
	})
	if record.StartID != startID || record.GroupID <= 1 || record.SupervisorPID <= 1 || record.GroupID == unix.Getpgrp() ||
		!sprintFiveGroupAlive(record.GroupID) || !lifecycleProcessAlive(record.SupervisorPID) {
		t.Fatal("The guard record inside the keeper names no live agent group and supervisor.")
	}
	t.Cleanup(func() {
		if sprintFiveGroupAlive(record.GroupID) {
			_ = unix.Kill(-record.GroupID, unix.SIGKILL)
		}
	})
	return record
}

// killSurvivalKeeper kills the keeper of a start with SIGKILL, as a crash does, and waits until the
// keeper is gone. Its supervisor then ends the agent's group, as it did when a client died before
// stage 1. Only a process that the start's record names, and that runs as a keeper, is signalled.
func killSurvivalKeeper(t *testing.T, stateDir, startID string) survivalKeeperRecord {
	t.Helper()
	record := survivalKeeperOf(t, stateDir, startID)
	if unix.Kill(record.KeeperPID, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the keeper of the start.")
	}
	waitFor(t, survivalKeeperBudget, "the killed keeper to exit", func() bool { return !lifecycleProcessAlive(record.KeeperPID) })
	return record
}

// survivalNever reports whether no record of an agent's watch was failed or stopped.
func survivalNever(records []*webv1.Agent, states ...webv1.AgentState) bool {
	for _, agent := range records {
		for _, state := range states {
			if agent.GetState() == state {
				return false
			}
		}
	}
	return true
}

// survivalPieces requires that each piece appears exactly once in the text, in the given order.
func survivalPieces(t *testing.T, what, text string, pieces ...string) {
	t.Helper()
	at := 0
	for _, piece := range pieces {
		if count := strings.Count(text, piece); count != 1 {
			t.Fatalf("The %s holds the piece %q %d times, want once.", what, piece, count)
		}
		index := strings.Index(text, piece)
		if index < at {
			t.Fatalf("The %s holds the piece %q out of order.", what, piece)
		}
		at = index + len(piece)
	}
}

// survivalNotes counts the notes of a kind in a thread.
func survivalNotes(items []*webv1.ThreadItem, kind webv1.ThreadNoteKind) int {
	count := 0
	for _, item := range items {
		if item.GetNote() != nil && item.GetNote().GetKind() == kind {
			count++
		}
	}
	return count
}

// survivalRun reads the run that the server holds for an agent.
func (f *sprintNineFixture) survivalRun(t *testing.T, agentID string) string {
	t.Helper()
	return scalar[string](t, f.db, "SELECT coalesce((SELECT run_id FROM agents WHERE id=$1), '')", agentID)
}
