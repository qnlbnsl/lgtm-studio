package checkout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"google.golang.org/protobuf/proto"
)

// fixture is a workspace with a main checkout and the worktree of one agent.
type fixture struct {
	workspace, main, worktree, outside string
	locator                            Locator
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitEnvironment(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMain(m *testing.M) {
	os.Exit(testgit.WithEmptyHome(m.Run))
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{workspace: filepath.Join(base, "workspace"), outside: filepath.Join(base, "outside")}
	f.main = filepath.Join(f.workspace, "repo")
	f.worktree = filepath.Join(f.workspace, "worktrees", "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
	write(t, filepath.Join(f.outside, "secret.txt"), "outside\n")
	if err := os.MkdirAll(f.main, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, f.main, "init", "-q", "-b", "main")
	run(t, f.main, "config", "user.name", "Owner")
	run(t, f.main, "config", "user.email", "owner@example.com")
	write(t, filepath.Join(f.main, "README.md"), "one\ntwo\nthree\n")
	write(t, filepath.Join(f.main, "src", "app.go"), "package app\n")
	run(t, f.main, "add", "-A")
	run(t, f.main, "commit", "-q", "-m", "first")
	run(t, f.main, "worktree", "add", "-q", "-b", "lead", f.worktree)
	f.locator = Locator{Workspace: f.workspace}
	return f
}

func (f fixture) open(t *testing.T, path string) *Checkout {
	t.Helper()
	opened, err := f.locator.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened
}

func kindOf(err error) linkv1.CallErrorKind {
	if err == nil {
		return linkv1.CallErrorKind_CALL_ERROR_KIND_UNSPECIFIED
	}
	return AsCallError(err).GetKind()
}

// A6: paths never leave a checkout, a folder that the runner does not know is refused, and the
// main checkout refuses a save and a commit.
func TestPathsNeverLeaveTheCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if err := os.Symlink(f.outside, filepath.Join(f.worktree, "away")); err != nil {
		t.Fatal(err)
	}
	worktree := f.open(t, f.worktree)
	if worktree.ReadOnly {
		t.Fatal("the agent's worktree opened read-only")
	}
	for _, path := range []string{"../repo/README.md", "away/secret.txt", ".git/config", "src/../README.md", "/etc/passwd"} {
		_, err := worktree.ReadFile(ctx, &linkv1.ReadFile{Path: path, Length: 100})
		if kind := kindOf(err); kind != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
			t.Errorf("read %q: kind %v, want OUTSIDE", path, kind)
		}
	}
	if _, err := worktree.ListFolder(ctx, "away", nil); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Errorf("listing through a link that leaves: %v", err)
	}
	listed, err := worktree.ListFolder(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range listed.GetEntries() {
		if entry.GetName() == ".git" {
			t.Error("the listing holds .git")
		}
	}
	err = worktree.CreateEntry(&linkv1.CreateEntry{Path: ".git/hooks/x", Kind: linkv1.EntryKind_ENTRY_KIND_FILE})
	if kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Errorf("creating under .git: %v", err)
	}

	for _, unknown := range []string{f.outside, filepath.Join(f.workspace, "worktrees"), "relative/path"} {
		if _, err := f.locator.Open(ctx, unknown); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			t.Errorf("open %q: %v, want NOT_FOUND", unknown, err)
		}
	}

	main := f.open(t, f.main)
	if !main.ReadOnly {
		t.Fatal("the main checkout opened writable")
	}
	sum := sha256.Sum256([]byte("one\ntwo\nthree\n"))
	_, err = main.WriteFile(&linkv1.WriteFile{Path: "README.md", BaseSha256: sum[:], Size: 2}, []byte("x\n"))
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY || refusal.GetDetail() != "The main checkout is read-only here." {
		t.Errorf("save in the main checkout: %v", refusal)
	}
	if _, err := main.Commit(ctx, &linkv1.GitCommit{Message: "x"}); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY {
		t.Errorf("commit in the main checkout: %v", err)
	}
}

// A main checkout outside the workspace is known through a worktree that the runner made from it.
func TestMainCheckoutOutsideTheWorkspace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	elsewhere := filepath.Join(f.outside, "project")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, elsewhere, "init", "-q", "-b", "main")
	run(t, elsewhere, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-q", "--allow-empty", "-m", "first")
	ctx := context.Background()
	if _, err := f.locator.Open(ctx, elsewhere); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("a folder with no agent's worktree opened: %v", err)
	}
	run(t, elsewhere, "worktree", "add", "-q", "-b", "agent", filepath.Join(f.workspace, "worktrees", "agent-two"))
	opened := f.open(t, elsewhere)
	if !opened.ReadOnly {
		t.Fatal("the main checkout opened writable")
	}
}

// A1 and A2: Files lists, searches, reads and sniffs; saves keep the mode and refuse a changed
// file; entries are created, renamed and deleted.
func TestFilesReadSaveAndEntries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 64)...)
	if err := os.WriteFile(filepath.Join(f.worktree, "logo.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, "icon.svg"), `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	write(t, filepath.Join(f.worktree, "src", "app.go"), "package app\n\nfunc A() {}\n")
	if err := os.Chmod(filepath.Join(f.worktree, "README.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := f.open(t, f.worktree)

	listed, err := c.ListFolder(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	marks := map[string]linkv1.GitMark{}
	for _, entry := range listed.GetEntries() {
		names = append(names, entry.GetName())
		marks[entry.GetName()] = entry.GetMark()
	}
	if strings.Join(names, ",") != "src,README.md,icon.svg,logo.png" {
		t.Errorf("listing order %v", names)
	}
	if marks["src"] != linkv1.GitMark_GIT_MARK_MODIFIED || marks["logo.png"] != linkv1.GitMark_GIT_MARK_UNTRACKED {
		t.Errorf("marks %v", marks)
	}
	// The commit's tree holds neither the untracked files nor the changes.
	head := strings.TrimSpace(run(t, f.worktree, "rev-parse", "HEAD"))
	committed, err := c.ListFolder(ctx, "", &head)
	if err != nil || len(committed.GetEntries()) != 2 || committed.Entries[0].GetName() != "src" ||
		committed.Entries[0].GetKind() != linkv1.EntryKind_ENTRY_KIND_FOLDER || committed.Entries[1].GetName() != "README.md" ||
		committed.Entries[1].GetSize() == 0 {
		t.Errorf("the commit lists %v, %v", committed, err)
	}
	if _, err := c.ListFolder(ctx, "missing", &head); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("a folder that the commit lacks: %v", err)
	}
	found, err := c.SearchFiles(ctx, "APP", 10)
	if err != nil || len(found.GetPaths()) != 1 || found.GetPaths()[0] != "src/app.go" {
		t.Errorf("search: %v %v", found, err)
	}

	for path, kind := range map[string]linkv1.FileKind{
		"README.md": linkv1.FileKind_FILE_KIND_TEXT, "logo.png": linkv1.FileKind_FILE_KIND_IMAGE, "icon.svg": linkv1.FileKind_FILE_KIND_BINARY,
	} {
		read, err := c.ReadFile(ctx, &linkv1.ReadFile{Path: path, Length: 1 << 20})
		if err != nil || read.Info.GetKind() != kind {
			t.Errorf("read %s: kind %v, err %v", path, read.GetInfoKind(), err)
		}
	}

	opened, err := c.ReadFile(ctx, &linkv1.ReadFile{Path: "README.md", Length: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	written, err := c.WriteFile(&linkv1.WriteFile{Path: "README.md", BaseSha256: opened.Info.GetSha256(), Size: 4}, []byte("new\n"))
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte("new\n")); !bytes.Equal(written.GetSha256(), sum[:]) {
		t.Error("the reply's digest is not the new text's")
	}
	info, _ := os.Stat(filepath.Join(f.worktree, "README.md"))
	if info.Mode().Perm() != 0o755 {
		t.Errorf("the save changed the mode to %v", info.Mode().Perm())
	}
	write(t, filepath.Join(f.worktree, "README.md"), "agent\n")
	_, err = c.WriteFile(&linkv1.WriteFile{Path: "README.md", BaseSha256: written.GetSha256(), Size: 4}, []byte("own\n"))
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED || refusal.GetDetail() != "The file changed since you opened it." {
		t.Errorf("save of a changed file: %v", refusal)
	}
	if text, _ := os.ReadFile(filepath.Join(f.worktree, "README.md")); string(text) != "agent\n" {
		t.Errorf("the refused save wrote %q", text)
	}

	if err := c.CreateEntry(&linkv1.CreateEntry{Path: "notes", Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER}); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateEntry(&linkv1.CreateEntry{Path: "todo.md", Kind: linkv1.EntryKind_ENTRY_KIND_FILE}); err != nil {
		t.Fatal(err)
	}
	err = c.CreateEntry(&linkv1.CreateEntry{Path: "todo.md", Kind: linkv1.EntryKind_ENTRY_KIND_FILE})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS || refusal.GetDetail() != "The path already exists." {
		t.Errorf("a second creation: %v", refusal)
	}
	if err := c.MoveEntry(&linkv1.MoveEntry{FromPath: "todo.md", ToPath: "notes/todo.md"}); err != nil {
		t.Fatal(err)
	}
	if err := c.MoveEntry(&linkv1.MoveEntry{FromPath: "notes/todo.md", ToPath: "../todo.md"}); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Errorf("a move out of the checkout: %v", err)
	}
	err = c.DeleteEntry(&linkv1.DeleteEntry{Path: "notes", ExpectedEntries: 2})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED || refusal.GetDetail() != "The folder changed since you opened it." {
		t.Errorf("deletion with a wrong count: %v", refusal)
	}
	if err := c.DeleteEntry(&linkv1.DeleteEntry{Path: "notes", ExpectedEntries: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.worktree, "notes")); !os.IsNotExist(err) {
		t.Errorf("the folder stayed: %v", err)
	}
}

// GetInfoKind reads the kind of a read that may be nil, for messages of a failed test.
func (r *FileRead) GetInfoKind() linkv1.FileKind {
	if r == nil {
		return linkv1.FileKind_FILE_KIND_UNSPECIFIED
	}
	return r.Info.GetKind()
}

// A3 and A4: status with distance and counts, a large diff, a commit that runs no hook, a discard
// that leaves an untracked file, and history in pages.
func TestGitStatusDiffCommitAndHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	for i := range 3 {
		write(t, filepath.Join(f.main, "base.txt"), strings.Repeat("b", i+1)+"\n")
		run(t, f.main, "add", "-A")
		run(t, f.main, "commit", "-q", "-m", "base "+string(rune('a'+i)))
	}
	hookMark := filepath.Join(f.outside, "hook-ran")
	write(t, filepath.Join(f.main, ".git", "hooks", "post-commit"), "#!/bin/sh\ntouch "+hookMark+"\n")
	if err := os.Chmod(filepath.Join(f.main, ".git", "hooks", "post-commit"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := f.open(t, f.worktree)

	write(t, filepath.Join(f.worktree, "README.md"), "one\nTWO\nthree\nfour\n")
	if err := c.Stage(ctx, &linkv1.GitStage{Paths: []string{"README.md"}}); err != nil {
		t.Fatal(err)
	}
	committed, err := c.Commit(ctx, &linkv1.GitCommit{Message: "owner's change"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hookMark); err == nil {
		t.Error("the commit ran the repository's hook")
	}
	if len(committed.GetCommit()) != 40 {
		t.Errorf("commit %q", committed.GetCommit())
	}
	run(t, f.worktree, "mv", "src/app.go", "src/main.go")
	write(t, filepath.Join(f.worktree, "README.md"), "changed\n")
	write(t, filepath.Join(f.worktree, "scratch.txt"), "untracked\n")
	write(t, filepath.Join(f.worktree, "big.txt"), strings.Repeat("line of a big file\n", 3<<20/19))

	status, err := c.Status(ctx, &linkv1.GitStatus{ParentRef: proto.String("main")})
	if err != nil {
		t.Fatal(err)
	}
	if status.GetBranch() != "lead" || status.GetAhead() != 1 || status.GetBehind() != 3 {
		t.Errorf("branch %q ahead %d behind %d", status.GetBranch(), status.GetAhead(), status.GetBehind())
	}
	changes := map[string]*linkv1.GitChange{}
	for _, change := range status.GetChanges() {
		changes[change.GetPath()] = change
	}
	if rename := changes["src/main.go"]; rename == nil || rename.GetOldPath() != "src/app.go" || rename.GetIndex() != "R" {
		t.Errorf("rename %v", rename)
	}
	if readme := changes["README.md"]; readme == nil || readme.GetWorktree() != "M" || readme.GetAdded() != 1 || readme.GetDeleted() != 4 {
		t.Errorf("README.md %v", readme)
	}

	diff, err := c.Diff(ctx, &linkv1.GitDiff{Path: "README.md", Side: linkv1.DiffSide_DIFF_SIDE_UNSTAGED, Context: 3})
	if err != nil || !bytes.Contains(diff.Patch, []byte("+changed")) {
		t.Errorf("diff %v %s", err, diff.GetPatchText())
	}
	large, err := c.Diff(ctx, &linkv1.GitDiff{Path: "big.txt", Side: linkv1.DiffSide_DIFF_SIDE_UNSTAGED, Context: 3})
	if err != nil || !large.Reply.GetLarge() || len(large.Patch) != 0 {
		t.Errorf("a 3 MiB change: %v large %v", err, large.Reply)
	}

	if err := c.Discard(ctx, &linkv1.GitDiscard{All: true}); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(filepath.Join(f.worktree, "README.md")); string(text) != "one\nTWO\nthree\nfour\n" {
		t.Errorf("discard left %q", text)
	}
	if _, err := os.Stat(filepath.Join(f.worktree, "scratch.txt")); err != nil {
		t.Errorf("discard removed an untracked file: %v", err)
	}

	page, err := c.Log(ctx, &linkv1.GitLog{Limit: 1})
	if err != nil || len(page.GetCommits()) != 1 || !page.GetMore() || page.GetCommits()[0].GetSubject() != "owner's change" {
		t.Fatalf("first page %v %v", page, err)
	}
	next, err := c.Log(ctx, &linkv1.GitLog{Limit: 30, After: proto.String(page.GetCommits()[0].GetHash())})
	if err != nil || len(next.GetCommits()) != 1 || next.GetMore() || next.GetCommits()[0].GetSubject() != "first" {
		t.Errorf("second page %v %v", next, err)
	}
	shown, err := c.ShowCommit(ctx, &linkv1.GitShowCommit{Commit: committed.GetCommit()})
	if err != nil || len(shown.GetFiles()) != 1 || shown.GetFiles()[0].GetAdded() != 2 || !strings.Contains(strings.Join(shown.GetCommit().GetRefs(), ","), "lead") {
		t.Errorf("show %v %v", shown, err)
	}
}

// GetPatchText reads a patch that may be nil, for messages of a failed test.
func (d *Diff) GetPatchText() string {
	if d == nil {
		return ""
	}
	return string(d.Patch)
}

// A5: an update with conflicts shows the file in parts; one choice per block writes and stages the
// result, and Continue commits; a second conflict is aborted and the worktree is as before.
func TestConflictsResolveContinueAndAbort(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	write(t, filepath.Join(f.main, "README.md"), "one\nMAIN\nthree\n")
	run(t, f.main, "commit", "-q", "-am", "main side")
	write(t, filepath.Join(f.worktree, "README.md"), "one\nLEAD\nthree\n")
	run(t, f.worktree, "-c", "user.name=L", "-c", "user.email=l@example.com", "commit", "-q", "-am", "lead side")
	c := f.open(t, f.worktree)

	write(t, filepath.Join(f.worktree, "README.md"), "dirty\n")
	_, err := c.MergeRef(ctx, &linkv1.GitMergeRef{Ref: "main"})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY || refusal.GetDetail() != "The checkout has uncommitted changes." {
		t.Fatalf("update of a dirty checkout: %v", refusal)
	}
	run(t, f.worktree, "checkout", "--", "README.md")

	merged, err := c.MergeRef(ctx, &linkv1.GitMergeRef{Ref: "main"})
	if err != nil || merged.GetOutcome() != linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS || len(merged.GetConflicted()) != 1 {
		t.Fatalf("merge %v %v", merged, err)
	}
	parts, err := c.Conflict(ctx, &linkv1.GitConflict{Path: "README.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(parts.GetParts()) != 3 || parts.GetParts()[1].GetBlock() == nil ||
		strings.Join(parts.GetParts()[1].GetBlock().GetOurs(), "") != "LEAD" ||
		strings.Join(parts.GetParts()[1].GetBlock().GetBase(), "") != "two" ||
		strings.Join(parts.GetParts()[1].GetBlock().GetTheirs(), "") != "MAIN" {
		t.Fatalf("parts %v", parts.GetParts())
	}
	err = c.Resolve(ctx, &linkv1.GitResolve{Path: "README.md", Fingerprint: []byte("other"), Choices: []linkv1.ConflictChoice{linkv1.ConflictChoice_CONFLICT_CHOICE_BOTH}})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED || refusal.GetDetail() != "The conflict changed." {
		t.Errorf("a choice on another fingerprint: %v", refusal)
	}
	if err := c.Resolve(ctx, &linkv1.GitResolve{Path: "README.md", Fingerprint: parts.GetFingerprint(), Choices: []linkv1.ConflictChoice{linkv1.ConflictChoice_CONFLICT_CHOICE_BOTH}}); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(filepath.Join(f.worktree, "README.md")); string(text) != "one\nLEAD\nMAIN\nthree\n" {
		t.Errorf("result %q", text)
	}
	finished, err := c.FinishMerge(ctx, &linkv1.GitFinishMerge{})
	if err != nil || len(finished.GetCommit()) != 40 {
		t.Fatalf("continue %v %v", finished, err)
	}
	if parents := run(t, f.worktree, "rev-list", "--parents", "-n", "1", "HEAD"); len(strings.Fields(parents)) != 3 {
		t.Errorf("the merge commit has parents %q", parents)
	}

	write(t, filepath.Join(f.main, "README.md"), "again\n")
	run(t, f.main, "commit", "-q", "-am", "main again")
	before := run(t, f.worktree, "rev-parse", "HEAD")
	if merged, err := c.MergeRef(ctx, &linkv1.GitMergeRef{Ref: "main"}); err != nil || merged.GetOutcome() != linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS {
		t.Fatalf("second merge %v %v", merged, err)
	}
	if _, err := c.FinishMerge(ctx, &linkv1.GitFinishMerge{Abort: true}); err != nil {
		t.Fatal(err)
	}
	if after := run(t, f.worktree, "rev-parse", "HEAD"); after != before {
		t.Errorf("abort moved the head")
	}
	if status := run(t, f.worktree, "status", "--porcelain"); status != "" {
		t.Errorf("abort left %q", status)
	}
	if _, err := c.FinishMerge(ctx, &linkv1.GitFinishMerge{}); kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NO_MERGE {
		t.Errorf("continue without a merge: %v", err)
	}
}
