package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
)

// Since stage 1, part 1, each agent runs under a keeper that outlives the client ("A keeper per
// agent holds the harness session, and it outlives the client" in
// docs/specs/2026-12-01-full-survival-design.md). The client's record of a start names the keeper
// with the phase "kept", and the journal of the start's guard lies in the keeper's folder. The
// recovery checks of sprint 5 kill the keeper with the client, as a crash of both does, so that the
// next client must still prove the agent's group gone before it dials (issue 1860).

// sprint5KeptRecord is the part of the client's record of a kept start that the checks read.
type sprint5KeptRecord struct {
	Phase     string `json:"phase"`
	KeeperPID int    `json:"keeper_pid"`
	KeeperDir string `json:"keeper_dir"`
}

func sprint5JournalName(start string) string {
	return fmt.Sprintf("%x.json", sha256.Sum256([]byte(start)))
}

// kept waits for the client's record of a start to name its keeper, and requires the keeper alive.
func (e *sprint5Env) kept(t *testing.T, start string) sprint5KeptRecord {
	t.Helper()
	path := filepath.Join(e.state, "runner", sprint5JournalName(start))
	deadline := time.Now().Add(60 * time.Second)
	for {
		var record sprint5KeptRecord
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &record) == nil &&
			record.Phase == "kept" && record.KeeperPID > 1 {
			if !sprint5IsKeeper(record.KeeperPID, e.tools.helper) || filepath.Dir(record.KeeperDir) != filepath.Join(e.state, "runner") {
				t.Fatal("the kept record of the start names no living keeper in the client's state folder")
			}
			return record
		}
		if time.Now().After(deadline) {
			t.Fatal("the client did not record the keeper of the start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// innerJournal reads the journal of the guard inside the keeper of a start.
func (e *sprint5Env) innerJournal(t *testing.T, start string) sprint5Journal {
	t.Helper()
	keeper := e.kept(t, start)
	path := filepath.Join(keeper.KeeperDir, "runner", sprint5JournalName(start))
	deadline := time.Now().Add(60 * time.Second)
	for {
		var record sprint5Journal
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &record) == nil && record.Phase == "guarded" {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatal("the keeper of the start has no readable guard journal")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// killKeeper kills the keeper of a start without warning. Its supervisor then sees its control
// pipe close and ends the agent's group, as it did when a client died before stage 1. Only the
// process that the start's record names, and that runs as a keeper, is signalled.
func (e *sprint5Env) killKeeper(t *testing.T, start string) {
	t.Helper()
	keeper := e.kept(t, start)
	if unix.Kill(keeper.KeeperPID, unix.SIGKILL) != nil {
		t.Fatal("could not kill the keeper of the start")
	}
	deadline := time.Now().Add(30 * time.Second)
	for sprint5IsKeeper(keeper.KeeperPID, e.tools.helper) {
		if time.Now().After(deadline) {
			t.Fatal("the killed keeper did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// sprint5IsKeeper reports whether a living process runs a client program with the keeper's role.
// A zombie has ended.
func sprint5IsKeeper(pid int, helper string) bool {
	if pid <= 1 {
		return false
	}
	if runtime.GOOS == "darwin" {
		data, err := exec.Command("/bin/ps", "-ww", "-p", strconv.Itoa(pid), "-o", "stat=", "-o", "command=").Output()
		if err != nil {
			return false
		}
		status, command, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
		return status != "" && !strings.HasPrefix(status, "Z") && strings.TrimSpace(command) == helper+" "+runner.KeeperRole
	}
	if data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat")); err != nil {
		return false
	} else if i := bytes.LastIndexByte(data, ')'); i > 0 && i+2 < len(data) && data[i+2] == 'Z' {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	args := bytes.Split(bytes.TrimRight(data, "\x00"), []byte{0})
	return len(args) == 2 && string(args[0]) == helper && string(args[1]) == runner.KeeperRole
}
