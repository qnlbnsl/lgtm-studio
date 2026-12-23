package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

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
// server and the real runner: an attached folder is identified by its path and its root commits. A
// fresh clone of the same repository at the same path starts a lead without any step, and a folder
// at the path that holds another repository refuses the next lead's start with the runner's
// sentence. Nothing is written into the folder.
func TestALeadStartsInTheAttachedRepositoryByItsGitInformation(t *testing.T) {
	t.Parallel()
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
	waitFor(t, sprintSixWait, "the failure note with the runner's sentence", func() bool {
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
// between the real server and the real runner: a repository's terminal opens in a fresh clone of the
// attached folder at its path, and a folder there that holds another repository, or none, is
// refused with the runner's sentence of the fault, apart from a missing checkout, and no shell runs.
func TestATerminalOpensInTheAttachedRepositoryByItsGitInformation(t *testing.T) {
	// Serial. This case changes the process environment.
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

// storedRoots reads the root commits that the server holds for the attached folder at checkout and
// for its repository.
func storedRoots(t *testing.T, db *pgx.Conn, checkout string) (folder, repository []string) {
	t.Helper()
	if err := db.QueryRow(t.Context(), `
SELECT f.root_commits, r.root_commits FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.resolved_path = $1`, checkout).Scan(&folder, &repository); err != nil {
		t.Fatalf("Could not read the stored roots: %v", err)
	}
	return folder, repository
}

// forgetRoots makes the server hold no roots for the folder at checkout and its repository, as for a
// folder that had no commit when it was attached.
func forgetRoots(t *testing.T, db *pgx.Conn, checkout string) {
	t.Helper()
	if _, err := db.Exec(t.Context(), `
WITH folder AS (
    UPDATE repository_folders SET root_commits = '{}', first_commit = NULL WHERE resolved_path = $1 RETURNING repository_id
)
UPDATE repositories SET root_commits = '{}', first_commit = NULL WHERE id IN (SELECT repository_id FROM folder)`, checkout); err != nil {
		t.Fatalf("Could not forget the stored roots: %v", err)
	}
}

// TestAStartRecordsTheRootsOfAFolderAttachedWithoutThem holds rule 3 of issue 2033 between the real
// server and the real runner: a folder that the server holds without roots, as Make leaves it, gained
// commits from a terminal. The next lead starts there, and its start report records the folder's
// roots in the folder's and the repository's rows. A shallow clone at the path starts a lead without
// roots, and its roots are recorded by the first start after it was deepened.
func TestAStartRecordsTheRootsOfAFolderAttachedWithoutThem(t *testing.T) {
	t.Parallel()
	f := newSprintSixFixture(t, lifecycleOptions{})
	lead, _, _ := f.createLead(t, "goal in the attached folder")
	f.idle(t, lead)
	want, _ := storedRoots(t, f.db, f.checkout)
	if len(want) == 0 {
		t.Fatal("The attached folder holds no roots after its Add.")
	}

	forgetRoots(t, f.db, f.checkout)
	learned, _, _ := f.createLead(t, "goal after a commit from a terminal")
	f.idle(t, learned)
	waitFor(t, sprintSixWait, "the start to record the folder's roots", func() bool {
		folder, repository := storedRoots(t, f.db, f.checkout)
		return slices.Equal(folder, want) && slices.Equal(repository, want)
	})

	// A shallow clone of the same history at the path, with a commit beyond its depth.
	moved := f.checkout + "-moved"
	if os.Rename(f.checkout, moved) != nil {
		t.Fatal("Could not move the attached folder away.")
	}
	for _, args := range [][]string{
		{"-C", moved, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"commit", "--quiet", "--allow-empty", "-m", "Beyond the depth"},
		{"clone", "--quiet", "--depth", "1", "file://" + moved, f.checkout},
	} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Env = fixtureGitEnv()
		if output, err := git.CombinedOutput(); err != nil {
			t.Fatalf("Could not make the shallow clone: %v. %s", err, output)
		}
	}
	forgetRoots(t, f.db, f.checkout)
	shallow, _, _ := f.createLead(t, "goal in a shallow clone")
	f.idle(t, shallow)
	if folder, repository := storedRoots(t, f.db, f.checkout); len(folder) != 0 || len(repository) != 0 {
		t.Fatalf("The shallow start recorded the roots %v and %v.", folder, repository)
	}
	deepen := exec.CommandContext(t.Context(), "git", "-C", f.checkout, "fetch", "--quiet", "--unshallow")
	deepen.Env = fixtureGitEnv()
	if output, err := deepen.CombinedOutput(); err != nil {
		t.Fatalf("Could not deepen the clone: %v. %s", err, output)
	}
	deepened, _, _ := f.createLead(t, "goal in the deepened clone")
	f.idle(t, deepened)
	waitFor(t, sprintSixWait, "the start to record the deepened folder's roots", func() bool {
		folder, repository := storedRoots(t, f.db, f.checkout)
		return slices.Equal(folder, want) && slices.Equal(repository, want)
	})
	requireNoAttachmentFile(t, f.checkout)
}
