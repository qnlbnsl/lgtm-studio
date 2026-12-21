package linktest

import (
	"path/filepath"
	"slices"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestOwnerSeesScreenedStartAndTurnDiagnostics(t *testing.T) {
	t.Parallel()
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputLargeBuffer})
	f.requireBoundary(t)
	f.waitChoice(t)
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	const want = "Quota refused for [redacted]."
	failure := func(s *sprintFiveScenario) {
		raw := "Quota refused for " + sprintFiveOutputFirstSignIn[0] + "."
		s.add(t, `{"write_frame":{"jsonrpc":"2.0","error":{"code":-32603,"message":%s}},"reply_to_last_request":true}`,
			sprintFiveJSON(t, raw))
	}
	requireNote := func(agent string, kind webv1.ThreadNoteKind) {
		t.Helper()
		items := f.waitThread(t, agent, "the diagnostic's thread note", func(items []*webv1.ThreadItem) bool {
			return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return item.GetNote().GetKind() == kind })
		})
		for _, item := range items {
			if note := item.GetNote(); note.GetKind() == kind && note.GetSubject() == want {
				return
			}
		}
		t.Fatal("the failure note lacked the screened provider message")
	}

	start := f.createLead(t, repository, "Refuse initialization", func(string) []byte {
		s := &sprintFiveScenario{marks: f.marks}
		s.add(t, `{"expect_method":"initialize"}`)
		failure(s)
		return s.encode(t)
	})
	requireNote(start, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)

	const goal = "Begin a turn that succeeds"
	const next = "Begin a turn that is refused"
	lead := f.createLead(t, repository, goal, func(string) []byte {
		s := newSprintFiveScenario(t, f.marks, root, goal)
		s.endTurn(t, "initial-turn-ended")
		s.prompt(t, next, "second-turn-started")
		failure(s)
		return s.encode(t)
	})
	f.waitAgent(t, lead, "the first turn to end", sprintFiveIdle)
	f.sendMessage(t, lead, next)
	requireNote(lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_TURN_FAILED)
	f.requireNoFixtureError(t)
}

func TestOwnerSeesTheFailedDeviceSignInDiagnostic(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	machine := f.addCodexMachine(t, "Device fixture")
	signIn := f.addCodexSignIn(t, "Work")
	if err := writeLifecycleFile(filepath.Join(machine.scripts, "device-codex.json"), []byte("invalid fixture response")); err != nil {
		t.Fatal(err)
	}
	attempt := f.deviceSignIn(t, signIn, machine)
	shown := f.waitAttempt(t, signIn, attempt, webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_FAILED)
	if shown.GetErrorMessage() != "Invalid request" {
		t.Fatal("the sign-in watch lacked the app-server's error message")
	}
}

func TestOwnerMachineFactsOmitTheOutsideWorkspace(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newProjectFixture(t, servertest.Options{}, relayControls{})
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeItemSevenSettings(t, f.opts.StateDir, outside, 4)
	approve(t, f.page, f.id, "Workspace fixture")
	startClient(t, f.opts)
	waitFor(t, signInWait, "the approved facts to appear in WatchClients", func() bool {
		rows, _ := snapshot(t.Context(), f.page)
		return slices.ContainsFunc(rows, func(row *webv1.Client) bool {
			if row.GetId() != f.id || row.GetCores() == 0 {
				return false
			}
			if row.GetWorkspace() != "" {
				t.Fatal("WatchClients published the outside-home workspace")
			}
			return true
		})
	})
}
