package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestALeadStartsOnlyInTheAttachedFolder holds issue 1718 between the real server and the real
// client: a lead starts in the folder that was attached, and after that folder is replaced at the
// same path by a new clone with the same first commit, the next lead's start is refused as a
// changed folder with the client's sentence.
func TestALeadStartsOnlyInTheAttachedFolder(t *testing.T) {
	f := newSprintSixFixture(t, lifecycleOptions{})

	// The untouched attached folder starts a lead.
	lead, _, _ := f.createLead(t, "goal in the attached folder")
	f.idle(t, lead)

	// The attached folder is moved away, and a new clone with the same first commit takes its path.
	moved := f.checkout + "-moved"
	if os.Rename(f.checkout, moved) != nil {
		t.Fatal("Could not move the attached folder away.")
	}
	clone := exec.CommandContext(t.Context(), "git", "clone", "--quiet", moved, f.checkout)
	clone.Env = fixtureGitEnv()
	if output, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("Could not clone the folder again at its path: %v. %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(f.checkout, ".git", "lgtm-attachment")); !os.IsNotExist(err) {
		t.Fatal("The new clone already holds an attachment mark.")
	}

	refused, _, _ := f.createLead(t, "goal in the replaced folder")
	f.log.wait(t, sprintSixWait, "the lead in the replaced folder to fail with a changed folder", refused,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_FOLDER_CHANGED, true, false))
	const sentence = "The folder at this path is not the folder that was attached."
	waitFor(t, sprintSixWait, "the failure note with the client's sentence", func() bool {
		for _, item := range f.thread(t, refused) {
			if item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED &&
				item.GetNote().GetSubject() == sentence {
				return true
			}
		}
		return false
	})
	if _, err := os.Stat(filepath.Join(f.checkout, ".git", "lgtm-attachment")); !os.IsNotExist(err) {
		t.Error("The refused start wrote a mark into the replaced folder.")
	}
}

// TestATerminalOpensOnlyInTheAttachedFolder holds issue 1718 for a terminal between the real server
// and the real client: a repository's terminal opens in the folder that was attached, and after that
// folder is replaced at the same path by a new clone, the next open is refused with the sentence of
// a changed folder, apart from a missing checkout, no shell runs and no mark is written into the
// replaced folder.
func TestATerminalOpensOnlyInTheAttachedFolder(t *testing.T) {
	f := newRestCFixture(t, 0)
	f.setTerminals(t, true)
	place := restCRepository(f.repositoryID)

	opened := f.mustOpen(t, place, "")
	f.close(t, opened.GetId())

	moved := f.checkout + "-moved"
	if os.Rename(f.checkout, moved) != nil {
		t.Fatal("Could not move the attached folder away.")
	}
	clone := exec.CommandContext(t.Context(), "git", "clone", "--quiet", moved, f.checkout)
	clone.Env = fixtureGitEnv()
	if output, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("Could not clone the folder again at its path: %v. %s", err, output)
	}

	_, err := f.open(t, place, "")
	restARequireError(t, err, connect.CodeFailedPrecondition, "The folder at this path is not the folder that was attached.")
	for _, terminal := range f.list(t) {
		if terminal.GetState() == webv1.TerminalState_TERMINAL_STATE_OPEN {
			t.Errorf("The refused open left the open terminal %v.", terminal)
		}
	}
	if _, err := os.Stat(filepath.Join(f.checkout, ".git", "lgtm-attachment")); !os.IsNotExist(err) {
		t.Error("The refused open wrote a mark into the replaced folder.")
	}
}
