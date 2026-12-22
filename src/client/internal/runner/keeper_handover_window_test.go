package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of finding m2 of the second conformance review of full survival. The client sends
// EndNow as soon as it takes HandedOver, and the keeper that handed over then ends. The pending
// record of the keeper of the current build follows only later. A client that stops in between
// left a record that said nothing of the handover, and the next client reported the agent as
// "client restarted", which the server does not resume by itself. A handover that fails ends the
// agent with "client updated", and the server resumes it in its saved session.

// readRawJournal reads a journal as raw JSON, so that the test reads the fields that the keeper
// writes, whatever the struct calls them.
func readRawJournal(t *testing.T, path string) map[string]any {
	t.Helper()
	var record map[string]any
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("read the start's journal")
	}
	return record
}

// A keeper that hands its agent over names the handed session in the start's journal, under its
// lease and before it sends HandedOver.
func TestKeeperJournalNamesTheHandedSession(t *testing.T) {
	t.Parallel()
	k := inProcessKeeper()
	k.handoff.JournalPath = filepath.Join(t.TempDir(), "start.json")
	if writeGuardJournal(k.handoff.JournalPath, guardJournal{AgentID: "agent-kept", StartID: "start-kept"}) != nil {
		t.Fatal("could not write the start's journal")
	}
	k.requests = 4
	// The keeper closed the adapter's input for a handover, and the adapter exited with its
	// session saved.
	k.inputClosed, k.handSession = true, "session-kept"
	k.ended(reasonExited, false, "")
	if k.handed.GetSessionId() != "session-kept" {
		t.Fatalf("the keeper did not hand the session over: %v, %v", k.handed, k.gone)
	}
	record := readRawJournal(t, k.handoff.JournalPath)
	if record["handed_session"] != "session-kept" || record["requests"] != float64(4) {
		t.Fatalf("the journal after the handover was %v, want it to name the handed session and the request number", record)
	}
}

// A client that stopped after the keeper that handed over ended, and before the keeper of the
// current build wrote its record, leaves the old keeper's record or the pending record of the
// handover. The next client reports both as AgentEnded with "client updated".
func TestRecoveryReportsAnInterruptedHandoverAsClientUpdated(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	folders := map[string]string{}
	for _, name := range []string{"handed", "pending"} {
		folders[name] = filepath.Join(root, name)
		if os.Mkdir(folders[name], 0o700) != nil {
			t.Fatal("make the start's folder")
		}
	}
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal("read the boot identity")
	}
	buffer := &keeperBuffer{}
	r := survivalRunner(t, root, "", buffer)
	secret := make([]byte, keeperSecretBytes)
	socket := filepath.Join(os.TempDir(), keeperSocketPrefix+"gone", keeperSocketName)
	// The record of the keeper that handed over and ended, on the current boot.
	keptRecord(t, r, "lead-handed", "start-handed", folders["handed"], boot, socket, secret, 3, false)
	handed := readRawJournal(t, r.journalPath("start-handed"))
	handed["handed_session"] = "session-handed"
	if data, err := json.Marshal(handed); err != nil || os.WriteFile(r.journalPath("start-handed"), data, 0o600) != nil {
		t.Fatal("write the record of the keeper that handed over")
	}
	// The pending record of a handover whose keeper of the current build never started.
	pendingRecord(t, r, "worker-moving", "start-moving", folders["pending"], map[string]any{
		"pending_boot": boot, "handover": true, "requests": 2,
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := r.Recover(ctx); err != nil {
		t.Fatalf("the client did not recover: %v", err)
	}
	for _, start := range []string{"start-handed", "start-moving"} {
		report := buffer.wait(t, ctx, "the end of "+start, func(e *linkv1.Event) bool {
			return e.GetAgentEnded().GetStartId() == start || e.GetAgentStartFailed().GetStartId() == start
		})
		if report.GetAgentEnded().GetReason() != survivalClientUpdated {
			t.Errorf("the interrupted handover of %s was reported as %v, want AgentEnded with client updated", start, report.GetReport())
		}
	}
}

// A client that restarted for an update holds neither the sign-in nor the agent files of a start whose
// keeper hands over. It prepares both for the keeper of the current build, whose launch is refused
// without the receipt of the files. It does not restore the backup of the start over the live session.
// The server refuses the first call, because it has not applied the inventory of the new run yet. The
// failed handover leaves no files of the old keeper behind.
func TestHandoverPreparesTheAgentFilesAgain(t *testing.T) {
	t.Parallel()
	files := []*linkv1.AgentFile{{Path: "settings.json", Content: []byte(`{"language":"French"}`)}}
	r, _ := newSignInRunner(t, &signInFetcherDouble{})
	r.opts.StartFiles = &startFilesDouble{pages: onePage(files...), fail: map[uint32]error{
		0: connect.NewError(connect.CodeFailedPrecondition, errors.New("the run is not adopted yet")),
	}}
	r.opts.RestoreSession = func(context.Context, string, string, string, string, string) error {
		t.Error("the handover restored the start's backup")
		return nil
	}
	// The spawn of the keeper refuses a relative program, after the launch was resolved.
	r.opts.HelperExecutable = "no-client"
	request := filesStart(claudeHarness, files)
	request.RestoreSessionBackup = true
	encoded, err := proto.Marshal(request)
	record := guardJournal{AgentID: signInTestAgent, StartID: signInTestStart, RunID: runnerRun, KeeperPID: 1 << 30,
		KeeperStartTime: 1, KeeperBoot: "boot", KeeperDir: r.keeperDir(signInTestStart),
		KeeperSocket: filepath.Join(os.TempDir(), keeperSocketPrefix+"none", keeperSocketName)}
	if err := os.MkdirAll(record.KeeperDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err != nil || r.writeStartRequest(signInTestStart, encoded) != nil ||
		writeGuardJournal(r.journalPath(signInTestStart), record) != nil {
		t.Fatal("could not write the start's files")
	}
	folder, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = folder.Close() })
	l := newLead(signInTestAgent, signInTestStart, runnerRun)
	l.record, l.checkout = record, &folders.Reserved{Dir: folder, Path: folder.Name()}
	session := "session-moving"
	if _, err := r.respawnKeeper(l, &keeperLink{handed: &session}); !errors.Is(err, errKeeperStart) {
		t.Fatalf("the handover ended with %v before it started the keeper of the current build", err)
	}
	if l.signIn == nil || !bytes.Equal(l.signIn.AppliedFilesSHA256, request.FilesSha256) {
		t.Fatal("the launch of the new keeper carried no receipt of the agent files")
	}
	if content, err := os.ReadFile(filepath.Join(l.signIn.Home, "settings.json")); err != nil || !strings.Contains(string(content), "French") {
		t.Fatalf("the agent's harness folder holds %q (%v)", content, err)
	}
	r.removeLeadKeeperFiles(l)
	for _, path := range []string{record.KeeperDir, r.startPath(signInTestStart), r.takenPath(signInTestStart)} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the failed handover left %s behind (%v)", filepath.Base(path), err)
		}
	}
}
