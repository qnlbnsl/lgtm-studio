package folders

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 1718: a command uses only the folder that was attached, and the
// attachment mark tells it from another folder at the same path.

// attachedCheckout inspects the folder at root as an Add of a new folder does and returns its mark.
func attachedCheckout(t *testing.T, f checkoutFixture, root string) string {
	t.Helper()
	facts, refusal := Inspect(t.Context(), root, f.home, Look{Attach: true})
	if refusal != folderOK || facts == nil {
		t.Fatalf("the inspection refused the fixture checkout with %s", refusal)
	}
	mark := facts.GetAttachmentMark()
	if !ValidAttachmentMark(mark) {
		t.Fatalf("the inspection reported the mark %q, want 32 lowercase hexadecimal characters", mark)
	}
	return mark
}

func attachedTarget(mark string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: proto.String(mark)}
}

// testFolderID is the attachment row that the unmarked target names.
const testFolderID = "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"

var unmarkedTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK, FolderId: testFolderID}

// acceptAll is a server that accepts every offered mark.
func acceptAll(context.Context, string, string, string) error { return nil }

func requireNoMarkFile(t *testing.T, gitDir, why string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(gitDir, attachmentMarkName)); !os.IsNotExist(err) {
		t.Errorf("%s left a mark file (error %v)", why, err)
	}
}

func TestInspectWritesOneAttachmentMarkIntoTheGitFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "attached", "main")
	f.commit(t, root, "first")

	// An inspection that attaches nothing writes nothing.
	if facts, refusal := Inspect(t.Context(), root, f.home, Look{}); refusal != folderOK || facts.AttachmentMark != nil {
		t.Fatalf("a plain inspection gave %s and the mark %v", refusal, facts.AttachmentMark)
	}
	requireNoMarkFile(t, filepath.Join(root, ".git"), "a plain inspection")

	mark := attachedCheckout(t, f, root)
	path := filepath.Join(root, ".git", attachmentMarkName)
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) != mark {
		t.Fatalf("the Git folder does not hold the reported mark (error %v)", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the mark file has the mode %v, want 0600 (error %v)", info.Mode().Perm(), err)
	}
	if again := attachedCheckout(t, f, root); again != mark {
		t.Errorf("a second inspection reported %q, want the first mark %q", again, mark)
	}
	if facts, _ := Inspect(t.Context(), root, f.home, Look{}); facts.GetAttachmentMark() != mark {
		t.Errorf("a plain inspection reported %q, want the folder's mark", facts.GetAttachmentMark())
	}
	if status := f.gitCommand(t, root, "status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("git status shows the mark: %q", status)
	}
	if other := attachedCheckout(t, f, f.repo(t, "other", "main")); other == mark {
		t.Error("two folders received the same mark")
	}
}

func TestInspectMarksALinkedWorktreeInItsOwnGitFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "main-checkout", "main")
	f.commit(t, root, "first")
	worktree := filepath.Join(f.base, "linked")
	f.gitCommand(t, root, "worktree", "add", "--quiet", "-b", "side", worktree)

	mark := attachedCheckout(t, f, worktree)
	own := filepath.Join(root, ".git", "worktrees", "linked", attachmentMarkName)
	if data, err := os.ReadFile(own); err != nil || strings.TrimSpace(string(data)) != mark {
		t.Fatalf("the worktree's own Git folder does not hold its mark (error %v)", err)
	}
	requireNoMarkFile(t, filepath.Join(root, ".git"), "marking the linked worktree")
}

// A held folder is compared with the stored mark, and the inspection never writes a mark into it,
// except to adopt one for a folder that the server holds without a mark.
func TestInspectOfAHeldFolderComparesItsMark(t *testing.T) {
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	f.commit(t, source, "first")
	root := filepath.Join(f.base, "checkout")
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	mark := attachedCheckout(t, f, root)

	facts, refusal := Inspect(t.Context(), root, f.home, Look{Attach: true, Attached: attachedTarget(mark)})
	if refusal != folderOK || facts.GetAttachmentMark() != mark {
		t.Fatalf("the attached folder gave %s and the mark %q", refusal, facts.GetAttachmentMark())
	}

	// A clone made again at the path is a changed folder, and stays without a mark.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	if _, refusal := Inspect(t.Context(), root, f.home, Look{Attach: true, Attached: attachedTarget(mark)}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_FOLDER_CHANGED {
		t.Errorf("the replaced folder gave %s, want FOLDER_CHANGED", refusal)
	}
	requireNoMarkFile(t, filepath.Join(root, ".git"), "the inspection of a replaced folder")

	// A folder held without a mark offers one, and reports it only when the server accepted it.
	refuse := func(context.Context, string, string, string) error { return errors.New("refused") }
	if _, refusal := Inspect(t.Context(), root, f.home, Look{Attached: unmarkedTarget, Adopt: refuse}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_FOLDER_CHANGED {
		t.Errorf("an inspection whose offer was refused gave %s, want FOLDER_CHANGED", refusal)
	}
	if _, refusal := Inspect(t.Context(), root, f.home, Look{Attached: unmarkedTarget}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_FOLDER_CHANGED {
		t.Errorf("an inspection without an offer gave %s, want FOLDER_CHANGED", refusal)
	}
	facts, refusal = Inspect(t.Context(), root, f.home, Look{Attach: true, Attached: unmarkedTarget, Adopt: acceptAll})
	adopted := facts.GetAttachmentMark()
	if refusal != folderOK || !ValidAttachmentMark(adopted) || adopted == mark {
		t.Fatalf("the adoption gave %s and the mark %q", refusal, adopted)
	}
	if err := CheckTarget(t.Context(), root, attachedTarget(adopted), nil); err != nil {
		t.Errorf("the adopted mark does not prove the folder: %v", err)
	}
}

func TestCheckTargetRefusesAMissingOrWrongTarget(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	f.commit(t, root, "first")
	mark := attachedCheckout(t, f, root)

	for name, target := range map[string]*linkv1.FolderTarget{
		"no target":               nil,
		"an unset kind":           {},
		"attached without mark":   {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED},
		"attached with bad mark":  attachedTarget(strings.ToUpper(mark)),
		"unmarked with a mark":    {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK, AttachmentMark: proto.String(mark), FolderId: testFolderID},
		"unmarked without a row":  {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK},
		"unmarked with a bad row": {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK, FolderId: "../row"},
		"a workspace":             {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE},
	} {
		if err := CheckTarget(t.Context(), root, target, nil); !errors.Is(err, ErrNoTarget) {
			t.Errorf("%s gave %v, want ErrNoTarget", name, err)
		}
		if held, reason, err := OpenAttached(t.Context(), root, nil, target, nil); held != nil || !errors.Is(err, ErrNoTarget) ||
			reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
			if held != nil {
				_ = held.Dir.Close()
			}
			t.Errorf("%s opened as %s with %v, want FOLDER_CHANGED and ErrNoTarget", name, reason, err)
		}
	}
	if err := CheckTarget(t.Context(), root, attachedTarget(strings.Repeat("0", 32)), nil); !errors.Is(err, ErrNotAttached) {
		t.Errorf("another mark gave %v, want ErrNotAttached", err)
	}
	if err := CheckTarget(t.Context(), root, attachedTarget(mark), nil); err != nil {
		t.Errorf("the folder's own mark gave %v", err)
	}
	worktree := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
	if err := CheckTarget(t.Context(), root, worktree, nil); err != nil {
		t.Errorf("a worktree target gave %v", err)
	}
}

func TestCheckTargetAdoptsOneMarkForAFolderHeldWithoutOne(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	var reports []string
	adopt := func(_ context.Context, folderID, path, mark string) error {
		if path != root || folderID != testFolderID {
			t.Errorf("the offer names the row %q at %q, want %q at %q", folderID, path, testFolderID, root)
		}
		reports = append(reports, mark)
		return nil
	}

	// Without a report, or with one that fails, the folder is refused.
	if err := CheckTarget(t.Context(), root, unmarkedTarget, nil); !errors.Is(err, ErrNotAttached) {
		t.Errorf("an adoption without a report gave %v, want ErrNotAttached", err)
	}
	failing := func(context.Context, string, string, string) error { return errors.New("the server refused the mark") }
	if err := CheckTarget(t.Context(), root, unmarkedTarget, failing); !errors.Is(err, ErrNotAttached) {
		t.Errorf("an adoption whose report failed gave %v, want ErrNotAttached", err)
	}
	if err := CheckTarget(t.Context(), root, unmarkedTarget, adopt); err != nil || len(reports) != 1 || !ValidAttachmentMark(reports[0]) {
		t.Fatalf("the adoption gave %v and reported %q", err, reports)
	}
	held, reason, err := OpenAttached(t.Context(), root, &first, unmarkedTarget, adopt)
	if held == nil || len(reports) != 2 || reports[1] != reports[0] {
		t.Fatalf("the start adopted with %s and %v, and reported %q, want the first mark again", reason, err, reports)
	}
	_ = held.Dir.Close()
	// The folder now passes with the mark that was reported.
	held, reason, err = OpenAttached(t.Context(), root, &first, attachedTarget(reports[0]), nil)
	if held == nil {
		t.Fatalf("the adopted mark was refused with %s and %v", reason, err)
	}
	_ = held.Dir.Close()
}

func TestOpenAttachedRefusesAFolderReplacedAtThePath(t *testing.T) {
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	root := filepath.Join(f.base, "checkout")
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	mark := attachedCheckout(t, f, root)

	held, reason, err := OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil)
	if held == nil {
		t.Fatalf("the attached folder was refused with %s and %v", reason, err)
	}
	_ = held.Dir.Close()

	// A clone made again at the same path has the same first commit and no mark.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	held, reason, err = OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil)
	if held != nil {
		_ = held.Dir.Close()
		t.Fatal("a new clone at the attached path was opened as the attached folder")
	}
	if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || err == nil || err.Error() != NotAttachedSentence {
		t.Errorf("the new clone was refused with %s and %v, want FOLDER_CHANGED and %q", reason, err, NotAttachedSentence)
	}

	// The new clone has a mark of its own after an Add, and that mark is another one.
	if attachedCheckout(t, f, root) == mark {
		t.Fatal("the new clone received the mark of the folder that was attached")
	}
	if held, reason, _ = OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil); held != nil || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
		if held != nil {
			_ = held.Dir.Close()
		}
		t.Errorf("a folder with another mark gave %s, want FOLDER_CHANGED", reason)
	}
}

func TestOpenAttachedFollowsTheFolderAcrossAMoveAndACopy(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	mark := attachedCheckout(t, f, root)
	open := func(label string) {
		t.Helper()
		held, reason, err := OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil)
		if held == nil {
			t.Fatalf("%s: the folder was refused with %s and %v", label, reason, err)
		}
		_ = held.Dir.Close()
	}

	away := filepath.Join(f.base, "away")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	if held, reason, _ := OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil); held != nil ||
		reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING {
		t.Fatalf("a folder moved away gave %s, want FOLDER_MISSING", reason)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	open("moved away and back")

	// A copy that keeps the Git folder keeps the mark, so it passes at the attached path.
	copied := filepath.Join(f.base, "copied")
	if out, err := exec.Command("cp", "-a", root, copied).CombinedOutput(); err != nil {
		t.Fatalf("cp -a failed: %s", out)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(copied, root); err != nil {
		t.Fatal(err)
	}
	open("a copy made with cp -a")
}

// An entry that holds no mark is refused and never repaired, by an Add, a check or an adoption.
func TestAnEntryWithoutAValidMarkIsNeverRepaired(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	mark := strings.Repeat("ab", 16)
	path := filepath.Join(root, ".git", attachmentMarkName)
	for _, content := range []string{"not a mark\n", strings.ToUpper(mark) + "\n"} {
		writeCheckoutFile(t, path, []byte(content), 0o600)
		held, reason, err := OpenAttached(t.Context(), root, &first, attachedTarget(mark), nil)
		if held != nil {
			_ = held.Dir.Close()
			t.Fatalf("a folder whose mark file holds %q was opened", content)
		}
		if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || !errors.Is(err, ErrNotAttached) {
			t.Errorf("a folder whose mark file holds %q gave %s and %v", content, reason, err)
		}
		if err := CheckTarget(t.Context(), root, unmarkedTarget, acceptAll); !errors.Is(err, ErrNotAttached) {
			t.Errorf("the adoption of a mark file that holds %q gave %v, want ErrNotAttached", content, err)
		}
		if facts, refusal := Inspect(t.Context(), root, f.home, Look{Attach: true}); refusal != folderOK || facts.AttachmentMark != nil {
			t.Errorf("an Add of a folder whose mark file holds %q gave %s and the mark %v", content, refusal, facts.AttachmentMark)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != content {
			t.Errorf("the mark file that held %q now holds %q (error %v)", content, data, err)
		}
	}
}

// A Git folder that lies inside the working tree under a name that Git can track is refused.
func TestAGitFolderThatGitCanTrackIsRefused(t *testing.T) {
	f := newCheckoutFixture(t)
	root := filepath.Join(f.base, "separate")
	makeCheckoutDir(t, root)
	f.gitCommand(t, root, "init", "--quiet", "--separate-git-dir="+filepath.Join(root, "store"), "-b", "main")
	f.commit(t, root, "first")

	if _, refusal := Inspect(t.Context(), root, f.home, Look{Attach: true}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_GIT_FOLDER_TRACKABLE {
		t.Errorf("the Add gave %s, want GIT_FOLDER_TRACKABLE", refusal)
	}
	if _, refusal := Inspect(t.Context(), root, f.home, Look{Attached: unmarkedTarget}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_GIT_FOLDER_TRACKABLE {
		t.Errorf("the adoption gave %s, want GIT_FOLDER_TRACKABLE", refusal)
	}
	if err := CheckTarget(t.Context(), root, unmarkedTarget, acceptAll); !errors.Is(err, ErrGitFolderTrackable) || err.Error() != gitFolderSentence {
		t.Errorf("the check gave %v, want ErrGitFolderTrackable", err)
	}
	requireNoMarkFile(t, filepath.Join(root, "store"), "a refused attachment")

	// A Git folder outside the working tree, and the usual .git folder, are not trackable.
	for root, gitDir := range map[string]string{"/w": "/w/.git", "/w/a": "/w/.git/worktrees/a", "/w/sub": "/w/.git/modules/sub", "/x": "/elsewhere/x.git"} {
		if gitFolderTrackable(root, gitDir) {
			t.Errorf("the Git folder %s of %s was taken as trackable", gitDir, root)
		}
	}
}

func TestMakeRepositoryReportsTheMarkOfTheNewRepository(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	facts, refusal, err := makeRepositoryForTest(t, root, root, "made", opts)
	if err != nil || refusal != repositoryOK || facts == nil {
		t.Fatalf("the creation failed with %s (error %v)", refusal, err)
	}
	path := filepath.Join(root, "made", ".git", attachmentMarkName)
	data, err := os.ReadFile(path)
	if err != nil || !ValidAttachmentMark(facts.GetAttachmentMark()) || strings.TrimSpace(string(data)) != facts.GetAttachmentMark() {
		t.Fatalf("the new repository's mark %q is not the reported one (error %v)", facts.GetAttachmentMark(), err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the mark file has the mode %v, want 0600 (error %v)", info.Mode().Perm(), err)
	}
}

// A creation whose mark cannot be written fails while it is staged and leaves no folder.
func TestMakeRepositoryWithoutAMarkLeavesNoFolder(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	initGit := opts.InitGit
	opts.InitGit = func(ctx context.Context, dir *os.File) error {
		if err := initGit(ctx, dir); err != nil {
			return err
		}
		// An entry that holds no mark, which is never replaced.
		return os.Mkdir(filepath.Join(dir.Name(), ".git", attachmentMarkName), 0o700)
	}
	facts, refusal, err := makeRepositoryForTest(t, root, root, "unmarked", opts)
	if facts != nil || refusal == repositoryOK {
		t.Fatalf("a creation without a mark gave %v and %s (error %v)", facts, refusal, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "unmarked")); !os.IsNotExist(err) {
		t.Errorf("the failed creation left a folder (error %v)", err)
	}
}

// A clone whose mark cannot be written fails while it is staged and leaves no folder.
func TestCloneWithoutAMarkLeavesNoFolder(t *testing.T) {
	f, repositories, state, _ := cloneFixture(t)
	template := filepath.Join(f.base, "template")
	if err := os.MkdirAll(filepath.Join(template, attachmentMarkName), 0o700); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(f.home, ".gitconfig"))
	if err != nil {
		t.Fatal(err)
	}
	config = append(config, []byte("[init]\n\ttemplateDir = "+template+"\n")...)
	writeCheckoutFile(t, filepath.Join(f.home, ".gitconfig"), config, 0o600)

	command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: "https://git.example.invalid/team/demo.git",
		Name: "demo", ExpectedRoot: repositories}
	facts, refusal, err := CloneRepository(t.Context(), repositories, command, CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state})
	if err != nil || facts != nil || refusal != linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED {
		t.Fatalf("a clone without a mark gave %v, %s and %v, want CLONE_FAILED", facts, refusal, err)
	}
	if names := cloneEntries(t, repositories); len(names) != 0 {
		t.Errorf("the failed clone left %q", names)
	}
}

// A merge uses only the attached folder: a replaced folder, a worktree target and an adoption
// that cannot be reported are refused as a changed folder.
func TestMergeBranchUsesOnlyTheAttachedFolder(t *testing.T) {
	f, root, first := mergeCheckout(t)
	workspace := f.base
	command := mergeCommand(root, first, "dev", "work")
	mark := command.GetFolderTarget().GetAttachmentMark()

	command.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
	if result := runMerge(t, workspace, command); result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED {
		t.Errorf("a merge with a worktree target gave %v, want FOLDER_CHANGED", result)
	}
	command.FolderTarget = attachedTarget(strings.Repeat("1", 32))
	if result := runMerge(t, workspace, command); result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED {
		t.Errorf("a merge with another mark gave %v, want FOLDER_CHANGED", result)
	}

	// Held without a mark, the folder adopts its own mark, and the merge waits for the report.
	if err := os.Remove(filepath.Join(root, ".git", attachmentMarkName)); err != nil {
		t.Fatal(err)
	}
	command.FolderTarget = unmarkedTarget
	result, err := MergeBranch(t.Context(), command, MergeOptions{Workspace: workspace, SafeKey: safeEverything,
		Adopted: func(context.Context, string, string, string) error { return errors.New("the server refused the mark") }})
	if err != nil || result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED {
		t.Errorf("a merge whose adoption was not reported gave %v and %v, want FOLDER_CHANGED", result, err)
	}
	var reported string
	result, err = MergeBranch(t.Context(), command, MergeOptions{Workspace: workspace, SafeKey: safeEverything,
		Adopted: func(_ context.Context, _, path, mark string) error {
			if path == root {
				reported = mark
			}
			return nil
		}})
	if err != nil || result.Done == nil || !ValidAttachmentMark(reported) || reported == mark {
		t.Fatalf("the merge with an adoption gave %v and %v, and reported %q", result, err, reported)
	}
}
