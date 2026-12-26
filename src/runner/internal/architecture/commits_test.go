package architecture

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestScanListsTheCommitsSinceTheScanBefore checks that a scan names the commits between the commit
// of the scan before it and its own, newest first, with the paths that each touched below the
// checkout's root, and only when the start named a full object name.
func TestScanListsTheCommitsSinceTheScanBefore(t *testing.T) {
	t.Parallel()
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
	// Each commit names the lines that it changed, as the file stands after it. A deleted file has
	// no lines, and a file outside the checkout's folder is not named.
	lines := func(c *linkv1.ArchitectureScanCommit) map[string][]uint32 {
		out := map[string][]uint32{}
		for _, l := range c.GetLines() {
			out[l.GetPath()] = l.GetSpans()
		}
		return out
	}
	if got := lines(commits[1]); len(got) != 2 || !slices.Equal(got["server/main.go"], []uint32{2, 3}) || !slices.Equal(got["server/new file.go"], []uint32{1, 1}) {
		t.Errorf("the second commit changed the lines %v", got)
	}
	if got := lines(commits[0]); len(got) != 1 || !slices.Equal(got["docs/b.md"], []uint32{1, 1}) {
		t.Errorf("the rename changed the lines %v", got)
	}

	for _, wrong := range []string{"", "HEAD~1", "--output=/tmp/x", strings.Repeat("0", 40), third} {
		scan := scanFixture(t, root, Options{Since: wrong})
		if len(scan.GetCommits()) != 0 || scan.GetCommitsSince() != "" {
			t.Errorf("since %q lists %v", wrong, scan.GetCommits())
		}
	}
}

// TestALineOfContentIsNeverReadAsTheHeaderOfAFile checks that an added line whose text starts with
// "++ b/" reads in Git's diff like the header of another file, and stays content: the changed lines
// of both files are credited to the right file, and no line is invented.
func TestALineOfContentIsNeverReadAsTheHeaderOfAFile(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo")
	writeFile(t, root, "a.go", "package a\n")
	writeFile(t, root, "b.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n")
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "first")
	since := strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	// a.go changes on lines 2 and 3. b.txt changes on line 2, to a text that reads like a header
	// in the diff, and on line 9.
	writeFile(t, root, "a.go", "package a\n\nfunc A() {}\n")
	writeFile(t, root, "b.txt", "1\n++ b/a.go\n3\n4\n5\n6\n7\n8\nnine\n10\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "second")

	commits := scanFixture(t, root, Options{Since: since}).GetCommits()
	if len(commits) != 1 {
		t.Fatalf("The scan listed %d commits, want 1.", len(commits))
	}
	got := map[string][]uint32{}
	for _, l := range commits[0].GetLines() {
		got[l.GetPath()] = append(got[l.GetPath()], l.GetSpans()...)
	}
	if !slices.Equal(got["a.go"], []uint32{2, 3}) || !slices.Equal(got["b.txt"], []uint32{2, 2, 9, 9}) {
		t.Fatalf("The line evidence is %v, want a.go [2 3] and b.txt [2 2 9 9].", got)
	}
}

// TestTheLineEvidenceIgnoresTheDiffPrefixSettings checks that diff.noprefix and
// diff.mnemonicPrefix in the checkout's settings leave the line evidence as it is.
func TestTheLineEvidenceIgnoresTheDiffPrefixSettings(t *testing.T) {
	t.Parallel()
	for _, setting := range []string{"diff.noprefix", "diff.mnemonicPrefix"} {
		t.Run(setting, func(t *testing.T) {
			t.Parallel()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "repo")
			writeFile(t, root, "a.go", "package a\n")
			gitIn(t, root, "init", "-q")
			gitIn(t, root, "config", setting, "true")
			gitIn(t, root, "add", "-A")
			gitIn(t, root, "commit", "-q", "-m", "first")
			since := strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
			writeFile(t, root, "a.go", "package a\n\nfunc A() {}\n")
			gitIn(t, root, "add", "-A")
			gitIn(t, root, "commit", "-q", "-m", "second")
			commits := scanFixture(t, root, Options{Since: since}).GetCommits()
			if len(commits) != 1 || len(commits[0].GetLines()) != 1 || !slices.Equal(commits[0].GetLines()[0].GetSpans(), []uint32{2, 3}) {
				t.Fatalf("With %s the line evidence is %v, want a.go [2 3].", setting, commits)
			}
		})
	}
}

func TestImportProbeCommittedPathsOnly(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	writeFile(t, root, "app.go", "package app")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "first")
	head := strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	writeFile(t, root, "app.go", "package changed")
	req := &linkv1.ArchitectureProbe{ImportSince: head}
	reply, err := probe(t.Context(), root, "", req, nil)
	if err != nil || len(reply.GetImportCommits()) != 0 {
		t.Fatal(reply, err)
	}
	gitIn(t, root, "commit", "-qam", "second")
	reply, err = probe(t.Context(), root, "", req, nil)
	if err != nil || len(reply.GetImportCommits()) != 1 || !slices.Equal(reply.ImportCommits[0].Paths, []string{"app.go"}) {
		t.Fatal(reply, err)
	}
}

func TestImportHistoryKeepsOutsideChanges(t *testing.T) {
	// Studio merged its team after an outside change to the same path.
	// The team also has unfinished intermediate commits and a lead commit.
	history := "merge outside lead\nlead task\ntask middle\nmiddle base\noutside base\n"
	tips := []*linkv1.ImportHistoryTip{{Commit: "merge", ProjectMerge: true}, {Commit: "task"}}
	if got := outsideHistory(history, "merge", tips); !slices.Equal(got, []string{"outside"}) {
		t.Fatal(got)
	}
	if got := outsideHistory("finish outside\noutside base\n", "finish", []*linkv1.ImportHistoryTip{{Commit: "finish"}}); !slices.Equal(got, []string{"outside"}) {
		t.Fatal(got)
	}
}

func TestImportProbeDeliveryAndRewrite(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func(text string) string {
		writeFile(t, root, "app.go", text)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", text)
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	base := commit("base")
	outside := commit("outside")
	commit("guide")
	tip := commit("delivery")
	req := &linkv1.ArchitectureProbe{ImportSince: base, ImportTips: []*linkv1.ImportHistoryTip{{Commit: tip, DeliveryBase: outside}}}
	reply, err := probe(t.Context(), root, "", req, nil)
	if err != nil || !reply.GetImportCompared() || len(reply.ImportCommits) != 1 || reply.ImportCommits[0].Hash != outside || !slices.Equal(reply.ImportCommits[0].Paths, []string{"app.go"}) {
		t.Fatal(reply, err)
	}
	req.ImportSince = outside
	reply, err = probe(t.Context(), root, "", req, nil)
	if err != nil || !reply.GetImportCompared() || len(reply.ImportCommits) != 0 {
		t.Fatal(reply, err)
	}
	req.ImportSince = strings.Repeat("a", 40)
	reply, err = probe(t.Context(), root, "", req, nil)
	if err != nil || reply.GetImportCompared() {
		t.Fatal(reply, err)
	}
}

func TestImportProbeOwnerMergesKeptBranch(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func(path, text string) string {
		writeFile(t, root, path, text)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", text)
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	base := commit("app.go", "base")
	gitIn(t, root, "switch", "-c", "kept")
	commit(".lgtm/repository.md", "guide")
	tip := commit(".lgtm/studio.json", "setup")
	gitIn(t, root, "switch", "main")
	outside := commit("app.go", "outside")
	gitIn(t, root, "merge", "--no-ff", "--no-edit", "kept")
	req := &linkv1.ArchitectureProbe{ImportSince: base, ImportTips: []*linkv1.ImportHistoryTip{{Commit: tip, DeliveryBase: base}}}
	for _, since := range []string{base, outside} {
		req.ImportSince = since
		reply, err := probe(t.Context(), root, "", req, nil)
		if err != nil || !reply.GetImportCompared() {
			t.Fatal(err, reply)
		}
		got := reply.ImportCommits
		if since == base && (len(got) != 1 || got[0].Hash != outside) || since == outside && len(got) != 0 {
			t.Fatal(since, got)
		}
	}
}

func TestImportDeliveryProbe(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func() string {
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Import work")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	writeFile(t, root, "app.go", "existing")
	base := commit()
	req := &linkv1.ArchitectureProbe{ImportSince: base, Revision: base}
	check := func(head string, want ...string) {
		t.Helper()
		got, err := probe(t.Context(), root, "", req, nil)
		if err != nil || !got.GetImportCompared() || !got.Compared || got.Revision != head || int(got.ChangedFiles) != len(want) || !slices.Equal(got.ChangedPaths, want) {
			t.Errorf("Expected %q at %s, got %v, %v", want, head, got, err)
		}
	}
	for _, name := range []string{".lgtm/repository.md", ".lgtm/tests.json", "design/demo.fig", "docs/import/report.md", "docs/verification/report.md", "src/frontend/mockups/a.html"} {
		writeFile(t, root, name, "allowed")
	}
	check(commit())
	writeFile(t, root, "notes/a report.md", "outside")
	writeFile(t, root, ".lgtm/other", "outside")
	commit()
	gitIn(t, root, "mv", "notes/a report.md", "docs/import/a report.md")
	gitIn(t, root, "rm", ".lgtm/other")
	head := commit()
	writeFile(t, root, "app.go", "uncommitted")
	check(head, ".lgtm/other", "notes/a report.md")
	gitIn(t, root, "switch", "--detach", head)
	check(head, ".lgtm/other", "notes/a report.md")
	req.ImportSince = strings.Repeat("f", 40)
	req.Revision = req.ImportSince
	if reply, err := probe(t.Context(), root, "", req, nil); err == nil && reply.GetImportCompared() {
		t.Fatal("An unreadable base passed the check.")
	}
}
