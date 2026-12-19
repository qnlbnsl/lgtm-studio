package architecture

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestScanListsTheCommitsSinceTheScanBefore checks that a scan names the commits between the commit
// of the scan before it and its own, newest first, with the paths that each touched below the
// checkout's root, and only when the start named a full object name.
func TestScanListsTheCommitsSinceTheScanBefore(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The checkout is a folder inside its repository, so the paths must be relative to that folder.
	repo := filepath.Join(base, "repo")
	root := filepath.Join(repo, "app")
	writeFile(t, root, "server/main.go", "package main\n")
	writeFile(t, root, "docs/a.md", "A.\n")
	writeFile(t, repo, "outside.txt", "Outside.\n")
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	since := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))

	writeFile(t, root, "server/main.go", "package main\n\nfunc main() {}\n")
	writeFile(t, root, "server/new file.go", "package main\n")
	writeFile(t, repo, "outside.txt", "Changed.\n")
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "second")
	second := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	gitIn(t, repo, "mv", "app/docs/a.md", "app/docs/b.md")
	gitIn(t, repo, "commit", "-q", "-m", "third")
	third := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))

	scan := scanFixture(t, root, Options{Since: since})
	if scan.GetCommitsSince() != since || scan.GetCommitsPartial() {
		t.Fatalf("the list starts after %q, partial %v", scan.GetCommitsSince(), scan.GetCommitsPartial())
	}
	commits := scan.GetCommits()
	if len(commits) != 2 || commits[0].GetHash() != third || commits[1].GetHash() != second {
		t.Fatalf("commits = %v", commits)
	}
	if got := commits[0].GetPaths(); !slices.Equal(got, []string{"docs/a.md", "docs/b.md"}) {
		t.Errorf("the rename names %v", got)
	}
	if got := commits[1].GetPaths(); !slices.Equal(got, []string{"server/main.go", "server/new file.go"}) {
		t.Errorf("the second commit names %v", got)
	}

	for _, wrong := range []string{"", "HEAD~1", "--output=/tmp/x", strings.Repeat("0", 40), third} {
		scan := scanFixture(t, root, Options{Since: wrong})
		if len(scan.GetCommits()) != 0 || scan.GetCommitsSince() != "" {
			t.Errorf("since %q lists %v", wrong, scan.GetCommits())
		}
	}
}
