package labels_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const folderID = "0b6f8a52-5d1e-4a51-9a39-3c3b0a3e9f10"

// gitRun runs git in dir with a clean environment and fails the test on an error.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// repository makes a main checkout with one commit and a linked worktree, and returns both paths,
// resolved.
func repository(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "repo")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(main, "tracked.txt"), "tracked\n")
	gitRun(t, main, "add", "tracked.txt")
	gitRun(t, main, "commit", "-q", "-m", "first")
	worktree := filepath.Join(base, "worktree")
	gitRun(t, main, "worktree", "add", "-q", "-b", "agent", worktree)
	return main, worktree
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func command(revision uint64, paths ...*linkv1.LabeledPath) *linkv1.FileLabels {
	return &linkv1.FileLabels{FolderId: folderID, Revision: revision, Paths: paths}
}

func personal(path string) *linkv1.LabeledPath {
	return &linkv1.LabeledPath{Path: path, Label: linkv1.FileLabel_FILE_LABEL_PERSONAL}
}

func scratch(path string) *linkv1.LabeledPath {
	return &linkv1.LabeledPath{Path: path, Label: linkv1.FileLabel_FILE_LABEL_SCRATCH}
}

// TestScratchStaysOutOfGitInEveryWorktree checks the rule "Scratch keeps a path out of Git": the
// client writes each scratch path into info/exclude of the common Git folder, so that no worktree
// lists a file below it, and the owner's own lines of that file stay.
func TestScratchStaysOutOfGitInEveryWorktree(t *testing.T) {
	ctx := context.Background()
	main, worktree := repository(t)
	exclude := filepath.Join(main, ".git", "info", "exclude")
	writeFile(t, exclude, "owner-line\n")
	writeFile(t, filepath.Join(worktree, "scratch", "notes.txt"), "draft\n")
	writeFile(t, filepath.Join(main, "scratch", "other.txt"), "draft\n")
	writeFile(t, filepath.Join(worktree, "odd [name]*.txt"), "draft\n")

	store := labels.Open(t.TempDir())
	if err := store.Apply(ctx, main, command(2, scratch("scratch"), scratch("odd [name]*.txt"), personal("notes/private.md"))); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for _, dir := range []string{main, worktree} {
		if status := gitRun(t, dir, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, "scratch/") ||
			strings.Contains(status, "odd") {
			t.Fatalf("git status of %s lists a scratch path:\n%s", dir, status)
		}
	}
	data, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "owner-line\n") || strings.Contains(string(data), "notes/private.md") {
		t.Fatalf("info/exclude lost the owner's line or names a personal path:\n%s", data)
	}

	// An older revision changes nothing; the newest one stays.
	if err := store.Apply(ctx, main, command(1)); err != nil {
		t.Fatalf("Apply of an older revision: %v", err)
	}
	if status := gitRun(t, worktree, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, "scratch/") {
		t.Fatalf("an older revision removed the scratch label:\n%s", status)
	}
	record, ok, err := store.Record(folderID)
	if err != nil || !ok || record.Revision != 2 {
		t.Fatalf("stored record = %+v, %v, %v; want revision 2", record, ok, err)
	}

	// A newer revision without the label lets Git see the file again.
	if err := store.Apply(ctx, main, command(3)); err != nil {
		t.Fatalf("Apply of a newer revision: %v", err)
	}
	if status := gitRun(t, worktree, "status", "--porcelain", "--untracked-files=all"); !strings.Contains(status, "scratch/notes.txt") {
		t.Fatalf("a removed scratch label still hides the file:\n%s", status)
	}
	data, _ = os.ReadFile(exclude)
	if string(data) != "owner-line\n" {
		t.Fatalf("info/exclude after the last label = %q, want only the owner's line", data)
	}
}

// TestApplyRefusesInvalidLabels checks the shape of the command: a path that leaves the repository,
// a path inside .git, a label without a value, and a path given twice.
func TestApplyRefusesInvalidLabels(t *testing.T) {
	ctx := context.Background()
	main, _ := repository(t)
	store := labels.Open(t.TempDir())
	for _, bad := range []*linkv1.FileLabels{
		command(1, scratch("../outside")),
		command(1, scratch("/absolute")),
		command(1, personal(".git/config")),
		command(1, &linkv1.LabeledPath{Path: "a"}),
		command(1, scratch("a"), personal("a")),
		command(1, scratch("line\nbreak")),
		{FolderId: "../x", Revision: 1},
	} {
		if err := store.Apply(ctx, main, bad); err == nil {
			t.Errorf("Apply(%v) = nil, want a refusal", bad)
		}
	}
}

// TestCommandNamesItsCheckout checks the command FileLabels: it names the folder's path on the
// machine, because the client knows no folder identifiers, and the attached folder there (issue
// 1718). The client writes info/exclude only into that folder. A command without a target, or for
// a folder with another mark, keeps nothing and writes nothing.
func TestCommandNamesItsCheckout(t *testing.T) {
	ctx := context.Background()
	store := labels.Open(t.TempDir())
	main, worktree := repository(t)
	writeFile(t, filepath.Join(worktree, "scratch", "a"), "x")
	exclude := filepath.Join(main, ".git", "info", "exclude")
	before, _ := os.ReadFile(exclude)

	unnamed := command(4, scratch("scratch"))
	unnamed.CheckoutPath = main
	if err := store.ApplyCommand(ctx, unnamed); !errors.Is(err, folders.ErrNoTarget) {
		t.Fatalf("ApplyCommand without a target = %v, want ErrNoTarget", err)
	}
	other := command(4, scratch("scratch"))
	other.CheckoutPath = main
	other.FolderTarget = attachedTarget(strings.Repeat("0", 32))
	if err := store.ApplyCommand(ctx, other); !errors.Is(err, folders.ErrNotAttached) {
		t.Fatalf("ApplyCommand for another folder = %v, want ErrNotAttached", err)
	}
	if _, ok, err := store.Record(folderID); err != nil || ok {
		t.Fatalf("a refused command kept a record (%v, %v)", ok, err)
	}
	if after, _ := os.ReadFile(exclude); string(after) != string(before) {
		t.Fatalf("a refused command wrote info/exclude:\n%s", after)
	}

	named := command(5, scratch("scratch"))
	named.CheckoutPath = main
	named.FolderTarget = attachedTarget(markForTest(t, main))
	if err := store.ApplyCommand(ctx, named); err != nil {
		t.Fatalf("ApplyCommand for its attached folder = %v", err)
	}
	if status := gitRun(t, worktree, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, "scratch/") {
		t.Fatalf("git status lists a scratch path:\n%s", status)
	}
}

// TestCommandRefusesAFolderHeldWithoutAMark checks that FileLabels for a folder that the server
// holds without a mark is refused as a folder with another mark is, and writes no mark and no
// info/exclude (issue 1982, decision of 2026-12-05).
func TestCommandRefusesAFolderHeldWithoutAMark(t *testing.T) {
	ctx := context.Background()
	store := labels.Open(t.TempDir())
	main, _ := repository(t)
	exclude := filepath.Join(main, ".git", "info", "exclude")
	before, _ := os.ReadFile(exclude)
	cmd := command(1, scratch("scratch"))
	cmd.CheckoutPath = main
	cmd.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"}
	if err := store.ApplyCommand(ctx, cmd); !errors.Is(err, folders.ErrNotAttached) {
		t.Fatalf("ApplyCommand for a folder held without a mark = %v, want ErrNotAttached", err)
	}
	if _, err := os.Lstat(filepath.Join(main, ".git", folders.AttachmentMarkName)); !os.IsNotExist(err) {
		t.Errorf("the refused command wrote a mark (error %v)", err)
	}
	if after, _ := os.ReadFile(exclude); string(after) != string(before) {
		t.Errorf("the refused command wrote info/exclude:\n%s", after)
	}
}

// markForTest writes the attachment mark of the checkout at dir as an Add does, and returns it.
func markForTest(t *testing.T, dir string) string {
	t.Helper()
	facts, refusal := folders.Inspect(t.Context(), dir, "", folders.Look{Attach: true})
	if !folders.ValidAttachmentMark(facts.GetAttachmentMark()) {
		t.Fatalf("the Add of the checkout wrote no mark (refusal %s)", refusal)
	}
	return facts.GetAttachmentMark()
}

func attachedTarget(mark string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &mark}
}

// TestSandboxHidesPersonalPaths checks the rule "Personal hides a path from agents" on the plan of a
// start in a worktree: a labelled file lies under an empty entry that nobody may read, a labelled
// folder under an empty read-only folder, and a label on a missing path or behind a link mounts
// nothing, because a mount would create the path or follow the link out of the checkout.
func TestSandboxHidesPersonalPaths(t *testing.T) {
	ctx := context.Background()
	main, worktree := repository(t)
	writeFile(t, filepath.Join(worktree, "notes", "private.md"), "secret\n")
	writeFile(t, filepath.Join(worktree, "keys", "a.pem"), "secret\n")
	if err := os.Symlink(filepath.Join(main, "tracked.txt"), filepath.Join(worktree, "linked")); err != nil {
		t.Fatal(err)
	}
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(state, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	store := labels.Open(state)
	if err := store.Apply(ctx, main, command(1, personal("notes/private.md"), personal("keys"), personal("missing.txt"),
		personal("linked"), scratch("scratch"))); err != nil {
		t.Fatal(err)
	}
	common, err := sandbox.GitCommonFolder(worktree)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels.Personal(state, common, worktree); !slices.Equal(got, []string{"keys", "linked", "missing.txt", "notes/private.md"}) {
		t.Fatalf("Personal = %q", got)
	}
	// An agent can rewrite the .git file of its worktree, and the client then trusts no Git folder of
	// it. The main checkout's own record of the worktree still names the labels.
	if got := labels.Personal(state, "", worktree); len(got) != 4 {
		t.Fatalf("Personal of a worktree without a trusted Git folder = %q, want the four labels", got)
	}
	plan, err := sandbox.NewPlan(sandbox.Spec{StateFolder: state, Home: home, StartID: "start-1", AgentFolder: worktree, GitFolder: common})
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()

	file := filepath.Join(worktree, "notes", "private.md")
	folder := filepath.Join(worktree, "keys")
	agentRow, fileRow, tmpfsRow, remountRow := -1, -1, -1, -1
	for i, row := range plan.Rows {
		switch {
		case row.Kind == sandbox.RowBindFD && row.Target == worktree:
			agentRow = i
		case row.Kind == sandbox.RowBind && row.Target == file:
			fileRow = i
			if row.Writable {
				t.Errorf("the entry over a personal file is writable")
			}
			info, err := os.Stat(row.Source)
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0 || info.Size() != 0 {
				t.Errorf("the entry over a personal file is %v, %v; want an empty file nobody may read", info, err)
			}
		case row.Kind == sandbox.RowTmpfs && row.Target == folder:
			tmpfsRow = i
		case row.Kind == sandbox.RowRemountRO && row.Target == folder:
			remountRow = i
		case strings.HasSuffix(row.Target, "missing.txt") || strings.HasSuffix(row.Target, "/linked") ||
			strings.HasSuffix(row.Target, "/scratch"):
			t.Errorf("row %d mounts %s, which the plan must leave alone", i, row.Target)
		}
	}
	if agentRow < 0 || fileRow < agentRow || tmpfsRow < agentRow || remountRow < tmpfsRow {
		t.Fatalf("rows: agent %d, file %d, tmpfs %d, remount %d; want the hidden entries after the agent's folder", agentRow, fileRow, tmpfsRow, remountRow)
	}
	if !slices.Contains(plan.Hidden, file) || !slices.Contains(plan.Hidden, folder) || len(plan.Hidden) != 2 {
		t.Fatalf("plan.Hidden = %q, want the file and the folder", plan.Hidden)
	}

	// The agent of another repository sees none of these labels.
	other, _ := repository(t)
	otherCommon, err := sandbox.GitCommonFolder(other)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels.Personal(state, otherCommon, other); len(got) != 0 {
		t.Fatalf("Personal of another repository = %q, want none", got)
	}
}

// TestCopyPersonalFile checks "Allow once": the client copies the file into the agent's folder of
// attached files and returns the copy's path, and a path that a link leads out of the checkout is
// refused.
func TestCopyPersonalFile(t *testing.T) {
	_, worktree := repository(t)
	writeFile(t, filepath.Join(worktree, "notes", "private.md"), "secret\n")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeFile(t, outside, "elsewhere\n")
	if err := os.Symlink(outside, filepath.Join(worktree, "notes", "away.md")); err != nil {
		t.Fatal(err)
	}
	attachments := filepath.Join(t.TempDir(), "agent")
	copyPath, err := labels.CopyPersonal(attachments, worktree, "notes/private.md", "0b6f8a52-5d1e-4a51-9a39-3c3b0a3e9f11")
	if err != nil {
		t.Fatalf("CopyPersonal: %v", err)
	}
	if !strings.HasPrefix(copyPath, attachments+"/") || filepath.Base(copyPath) != "private.md" {
		t.Fatalf("copy path = %s, want a file private.md in %s", copyPath, attachments)
	}
	if data, err := os.ReadFile(copyPath); err != nil || string(data) != "secret\n" {
		t.Fatalf("copy = %q, %v", data, err)
	}
	for _, bad := range []string{"notes/away.md", "../outside.txt", "notes", "missing.md", ".git/config"} {
		if _, err := labels.CopyPersonal(attachments, worktree, bad, "0b6f8a52-5d1e-4a51-9a39-3c3b0a3e9f12"); err == nil {
			t.Errorf("CopyPersonal(%s) = nil, want a refusal", bad)
		}
	}
}
