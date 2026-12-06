package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// replaceAttachedFolder moves the attached folder at checkout away and puts a fresh clone of it at
// the same path, as an owner who cloned the repository again would.
func replaceAttachedFolder(t *testing.T, checkout string) {
	t.Helper()
	moved := checkout + "-moved"
	if os.Rename(checkout, moved) != nil {
		t.Fatal("Could not move the attached folder away.")
	}
	clone := exec.CommandContext(t.Context(), "git", "clone", "--quiet", moved, checkout)
	clone.Env = fixtureGitEnv()
	if output, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("Could not clone the folder again at its path: %v. %s", err, output)
	}
}

// putAnotherRepository replaces the folder at checkout with a new repository of another history.
func putAnotherRepository(t *testing.T, checkout string) {
	t.Helper()
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatalf("Could not remove the folder at its path: %v", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main", checkout},
		{"-C", checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"commit", "--quiet", "--allow-empty", "-m", "Another history"},
	} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Env = fixtureGitEnv()
		if output, err := git.CombinedOutput(); err != nil {
			t.Fatalf("Could not make another repository at the path: %v. %s", err, output)
		}
	}
}

// requireNoAttachmentFile checks that no part wrote the file of the removed attachment mark.
func requireNoAttachmentFile(t *testing.T, checkout string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(checkout, ".git", "lgtm-attachment")); !os.IsNotExist(err) {
		t.Errorf("The folder holds the file of an attachment mark (%v).", err)
	}
}

// TestALeadStartsInTheAttachedRepositoryByItsGitInformation holds issue 2033 between the real
// server and the real client: an attached folder is identified by its path and its first commit. A
// fresh clone of the same repository at the same path starts a lead without any step, and a folder
// at the path that holds another repository refuses the next lead's start with the client's
// sentence. Nothing is written into the folder.
func TestALeadStartsInTheAttachedRepositoryByItsGitInformation(t *testing.T) {
	f := newSprintSixFixture(t, lifecycleOptions{})

	lead, _, _ := f.createLead(t, "goal in the attached folder")
	f.idle(t, lead)

	replaceAttachedFolder(t, f.checkout)
	cloned, _, _ := f.createLead(t, "goal in a fresh clone")
	f.idle(t, cloned)
	requireNoAttachmentFile(t, f.checkout)

	putAnotherRepository(t, f.checkout)
	refused, _, _ := f.createLead(t, "goal in another repository")
	f.log.wait(t, sprintSixWait, "the lead in another repository to fail", refused,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_FOLDER_CHANGED, true, false))
	const sentence = "The folder at this path holds another repository."
	waitFor(t, sprintSixWait, "the failure note with the client's sentence", func() bool {
		for _, item := range f.thread(t, refused) {
			if item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED &&
				item.GetNote().GetSubject() == sentence {
				return true
			}
		}
		return false
	})
	requireNoAttachmentFile(t, f.checkout)
}

// TestATerminalOpensInTheAttachedRepositoryByItsGitInformation holds issue 2033 for a terminal
// between the real server and the real client: a repository's terminal opens in a fresh clone of the
// attached folder at its path, and a folder there that holds another repository, or none, is
// refused with the client's sentence of the fault, apart from a missing checkout, and no shell runs.
func TestATerminalOpensInTheAttachedRepositoryByItsGitInformation(t *testing.T) {
	f := newRestCFixture(t, 0)
	f.setTerminals(t, true)
	place := restCRepository(f.repositoryID)

	opened := f.mustOpen(t, place, "")
	f.close(t, opened.GetId())

	replaceAttachedFolder(t, f.checkout)
	opened = f.mustOpen(t, place, "")
	f.close(t, opened.GetId())
	requireNoAttachmentFile(t, f.checkout)

	putAnotherRepository(t, f.checkout)
	_, err := f.open(t, place, "")
	restARequireError(t, err, connect.CodeFailedPrecondition, "The folder at this path holds another repository.")

	if err := os.RemoveAll(f.checkout); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = f.open(t, place, "")
	restARequireError(t, err, connect.CodeFailedPrecondition, "The folder at this path is not a Git repository.")
	for _, terminal := range f.list(t) {
		if terminal.GetState() == webv1.TerminalState_TERMINAL_STATE_OPEN {
			t.Errorf("A refused open left the open terminal %v.", terminal)
		}
	}
}
