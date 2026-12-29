package testsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitIn runs Git in dir for a test, with fixed settings of its own, and returns its trimmed output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"-c", "init.defaultBranch=main", "-c", "commit.gpgSign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(gitEnvironment(nil), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepository makes a checkout with one commit that holds a tracked file and an ignore rule.
func newRepository(t *testing.T) (dir, commit string) {
	t.Helper()
	dir = t.TempDir()
	gitIn(t, dir, "init", "-q")
	writeFile(t, dir, "tracked.txt", "first\n")
	writeFile(t, dir, ".gitignore", "ignored.txt\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "first")
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

// archiveFiles reads the files of a packed source.
func archiveFiles(t *testing.T, path string) map[string]string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatalf("the source is not gzip: %v", err)
	}
	reader := tar.NewReader(unzipped)
	files := map[string]string{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = string(data)
	}
}

func checkDigest(t *testing.T, source *Source) {
	t.Helper()
	data, err := os.ReadFile(source.Archive)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if uint64(len(data)) != source.Size || !bytes.Equal(sum[:], source.SHA256) {
		t.Fatalf("the source says %d bytes and %x, the file has %d bytes and %x", source.Size, source.SHA256, len(data), sum)
	}
}

// TestSnapshotWithChanges checks rule 16: without a commit, the source is the tree of every file
// that Git would see, and the agent's index and HEAD do not change.
func TestSnapshotWithChanges(t *testing.T) {
	t.Parallel()
	dir, commit := newRepository(t)
	writeFile(t, dir, "tracked.txt", "changed\n")
	writeFile(t, dir, "new/added.txt", "new\n")
	writeFile(t, dir, "ignored.txt", "secret\n")
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	status := gitIn(t, dir, "status", "--porcelain")

	source, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	defer source.Remove()
	if source.Commit != commit || !source.WithChanges {
		t.Fatalf("the source names commit %q with changes %v, want %q with changes", source.Commit, source.WithChanges, commit)
	}
	if source.TreeID == gitIn(t, dir, "rev-parse", "HEAD^{tree}") || len(source.TreeID) != 40 {
		t.Fatalf("the tree %q is the tree of HEAD or no tree", source.TreeID)
	}
	files := archiveFiles(t, source.Archive)
	if files["tracked.txt"] != "changed\n" || files["new/added.txt"] != "new\n" {
		t.Fatalf("the source holds %v, want the changed and the new file", files)
	}
	if _, held := files["ignored.txt"]; held {
		t.Fatal("the source holds an ignored file")
	}
	checkDigest(t, source)

	after, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(index, after) || gitIn(t, dir, "rev-parse", "HEAD") != commit || gitIn(t, dir, "status", "--porcelain") != status {
		t.Fatal("the snapshot changed the agent's index, HEAD or status")
	}
	if gitIn(t, dir, "rev-parse", source.TreeID+"^{tree}") != source.TreeID {
		t.Fatal("the tree is not in the checkout's objects")
	}

	again, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Remove()
	if again.TreeID != source.TreeID {
		t.Fatalf("a second snapshot of the same files has the tree %q, want %q", again.TreeID, source.TreeID)
	}
}

// TestSnapshotWithoutChanges checks that a clean checkout's source is the tree of HEAD, without
// changes.
func TestSnapshotWithoutChanges(t *testing.T) {
	t.Parallel()
	dir, commit := newRepository(t)
	writeFile(t, dir, "ignored.txt", "secret\n")
	source, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if source.Commit != commit || source.WithChanges || source.TreeID != gitIn(t, dir, "rev-parse", "HEAD^{tree}") {
		t.Fatalf("the clean source is %+v, want the tree of HEAD without changes", source)
	}
}

// TestSnapshotNamedCommit checks rule 17: a named commit's source is its tree without changes, and
// a commit that the folder does not hold is an error.
func TestSnapshotNamedCommit(t *testing.T) {
	t.Parallel()
	dir, first := newRepository(t)
	writeFile(t, dir, "tracked.txt", "second\n")
	gitIn(t, dir, "commit", "-q", "-am", "second")
	writeFile(t, dir, "tracked.txt", "uncommitted\n")

	source, err := Snapshot(context.Background(), dir, first, Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if source.Commit != first || source.WithChanges || source.TreeID != gitIn(t, dir, "rev-parse", first+"^{tree}") {
		t.Fatalf("the source of the first commit is %+v", source)
	}
	if files := archiveFiles(t, source.Archive); files["tracked.txt"] != "first\n" {
		t.Fatalf("the source holds %q, want the first commit's file", files["tracked.txt"])
	}

	missing := strings.Repeat("a", 40)
	if _, err := Snapshot(context.Background(), dir, missing, Options{TempDir: t.TempDir()}); !errors.Is(err, ErrCommitMissing) {
		t.Fatalf("a missing commit gave %v, want ErrCommitMissing", err)
	}
	for _, bad := range []string{"HEAD", "--output=x", strings.Repeat("A", 40), first[:12]} {
		if _, err := Snapshot(context.Background(), dir, bad, Options{TempDir: t.TempDir()}); !errors.Is(err, ErrCommitInvalid) {
			t.Fatalf("the commit %q gave %v, want ErrCommitInvalid", bad, err)
		}
	}
	tree, err := TreeOf(context.Background(), dir, first, Options{})
	if err != nil || tree != gitIn(t, dir, "rev-parse", first+"^{tree}") {
		t.Fatalf("TreeOf gave %q, %v", tree, err)
	}
	if _, err := TreeOf(context.Background(), dir, missing, Options{}); !errors.Is(err, ErrCommitMissing) {
		t.Fatalf("TreeOf of a missing commit gave %v", err)
	}
}

// TestSnapshotUnborn checks a checkout without a commit: its source has no commit and says that it
// holds changes.
func TestSnapshotUnborn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	writeFile(t, dir, "only.txt", "only\n")
	source, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if source.Commit != "" || !source.WithChanges || archiveFiles(t, source.Archive)["only.txt"] != "only\n" {
		t.Fatalf("the unborn source is %+v", source)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "index")); err == nil {
		t.Fatal("the snapshot wrote the agent's index")
	}
}

// Older Git releases can list the full tree but refuse a custom ls-tree format (issue 2185).
func TestSnapshotWithClassicTreeListing(t *testing.T) {
	t.Parallel()
	dir, _ := newRepository(t)
	writeFile(t, dir, "go.mod", "module example.invalid/m\n")
	writeFile(t, dir, "a b\tfile\nname/code_darwin_test.go", "package test\n")
	writeFile(t, dir, "sub/requirements.txt", "")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "Add platform markers")
	commit := gitIn(t, dir, "rev-parse", "HEAD")
	bin := t.TempDir()
	writeFile(t, bin, "classic-git", `#!/bin/sh
case " $* " in *" ls-tree "*" --format"*) exit 129 ;; esac
exec git "$@"
`)
	git := filepath.Join(bin, "classic-git")
	if err := os.Chmod(git, 0o700); err != nil {
		t.Fatal(err)
	}
	source, err := Snapshot(t.Context(), dir, commit, Options{Git: git, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if want := []string{"go-darwin", "go.mod"}; !slices.Equal(source.Markers, want) {
		t.Fatalf("markers = %q, want %q", source.Markers, want)
	}
}

// TestSnapshotDefinitionAndMarkers checks rule 23: the source carries the test definition of its
// tree and the marker words of its root.
func TestSnapshotDefinitionAndMarkers(t *testing.T) {
	t.Parallel()
	dir, _ := newRepository(t)
	definition := `{"suites":[{"key":"go","kind":"go"}]}` + "\n"
	writeFile(t, dir, ".lgtm/tests.json", definition)
	writeFile(t, dir, "go.mod", "module example.invalid/m\n")
	writeFile(t, dir, "package.json", `{"devDependencies":{"@playwright/test":"1.50.0"}}`)
	writeFile(t, dir, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	writeFile(t, dir, "sub/pyproject.toml", "[project]\n")

	source, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if source.Definition == nil || *source.Definition != definition {
		t.Fatalf("the definition is %v, want the file's text", source.Definition)
	}
	want := []string{"go.mod", "package.json", "playwright", "pnpm-lock.yaml"}
	if !slices.Equal(source.Markers, want) {
		t.Fatalf("the markers are %q, want %q", source.Markers, want)
	}
	message := source.Message()
	if message.GetTreeId() != source.TreeID || message.GetDefinition() != definition || !message.GetWithChanges() ||
		message.GetChangedPathsKnown() || !slices.Equal(message.GetMarkers(), want) {
		t.Fatalf("the message is %v", message)
	}

	writeFile(t, dir, ".lgtm/tests.json", strings.Repeat(" ", DefinitionLimit+1))
	large, err := Snapshot(context.Background(), dir, "", Options{TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer large.Remove()
	if large.Definition != nil {
		t.Fatal("a definition over 16 KiB was sent")
	}
}

// TestSnapshotTooLarge checks rule 18: a source over its limit is an error, and no file of it
// stays.
func TestSnapshotTooLarge(t *testing.T) {
	t.Parallel()
	dir, _ := newRepository(t)
	random := make([]byte, 64<<10)
	for i := range random {
		random[i] = byte(i*7919 + i>>3)
	}
	writeFile(t, dir, "large.bin", string(random))
	temp := t.TempDir()
	_, err := Snapshot(context.Background(), dir, "", Options{TempDir: temp, MaxBytes: 1024})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a source over its limit gave %v, want ErrTooLarge", err)
	}
	if entries, _ := os.ReadDir(temp); len(entries) != 0 {
		t.Fatalf("the refused source left %d files", len(entries))
	}
}

// TestSnapshotNotRepository checks that a folder without Git is an error.
func TestSnapshotNotRepository(t *testing.T) {
	t.Parallel()
	if _, err := Snapshot(context.Background(), t.TempDir(), "", Options{TempDir: t.TempDir()}); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("a folder without Git gave %v, want ErrNotRepository", err)
	}
}

// TestBranchCommit checks rule 22: PackTestSource packs the head of a local branch, and a branch
// that the checkout lacks, or a name that Git would read as an option, is an error.
func TestBranchCommit(t *testing.T) {
	t.Parallel()
	dir, commit := newRepository(t)
	gitIn(t, dir, "branch", "feature")
	writeFile(t, dir, "tracked.txt", "on main\n")
	gitIn(t, dir, "commit", "-q", "-am", "main moves")
	got, err := BranchCommit(context.Background(), dir, "feature", Options{})
	if err != nil || got != commit {
		t.Fatalf("the head of feature is %q, %v, want %q", got, err, commit)
	}
	for _, branch := range []string{"missing", "-x", "HEAD", "a..b", ""} {
		if _, err := BranchCommit(context.Background(), dir, branch, Options{}); !errors.Is(err, ErrBranchMissing) {
			t.Fatalf("the branch %q gave %v, want ErrBranchMissing", branch, err)
		}
	}
}

func TestSnapshotDistinguishesDeletionFromExportIgnore(t *testing.T) {
	t.Parallel()
	dir, _ := newRepository(t)
	writeFile(t, dir, "logic.go", "package before\n")
	writeFile(t, dir, ".gitattributes", "logic.go export-ignore\nCHANGELOG.md export-ignore\n")
	gitIn(t, dir, "add", "--all")
	gitIn(t, dir, "commit", "-qm", "fixture")
	opts := Options{TempDir: t.TempDir()}
	gitIn(t, dir, "branch", "target")
	opts.BaseBranch = "target"
	check := func(deleted []uint32, paths ...string) {
		t.Helper()
		source, err := Snapshot(t.Context(), dir, "", opts)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Remove()
		files := archiveFiles(t, source.Archive)
		for _, name := range []string{"logic.go", "CHANGELOG.md"} {
			if _, ok := files[name]; ok {
				t.Fatalf("The excluded path %q was archived.", name)
			}
		}
		message := source.Message()
		if !message.GetChangedPathsKnown() || !slices.Equal(message.GetChangedPaths(), paths) || !slices.Equal(message.GetDeletedPathIndices(), deleted) {
			t.Errorf("Unexpected change evidence %v, want %v with deletions at %v", message, paths, deleted)
		}
		if !source.ChangedPathsKnown || !slices.Equal(source.ChangedPaths, paths) {
			t.Errorf("Known changes = %t, paths = %v, want %v", source.ChangedPathsKnown, source.ChangedPaths, paths)
		}
	}
	writeFile(t, dir, "CHANGELOG.md", "notes\n")
	writeFile(t, dir, "logic.go", "package changed\n")
	check(nil, "CHANGELOG.md", "logic.go")
	gitIn(t, dir, "mv", "logic.go", "moved.go")
	check([]uint32{1}, "CHANGELOG.md", "logic.go", "moved.go")
}

func TestTaskAndProjectMergeBase(t *testing.T) {
	t.Parallel()
	dir, base := newRepository(t)
	ctx := t.Context()
	opts := Options{BaseBranch: "target"}
	gitIn(t, dir, "branch", "target", base)

	writeFile(t, dir, "change", "new")
	gitIn(t, dir, "add", "change")
	gitIn(t, dir, "commit", "-m", "change")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, ".git", "lgtm-test-base"), []byte(head), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := Snapshot(ctx, dir, head, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Remove()
	if source.Message().GetBaseCommit() != base {
		t.Fatal("snapshot lost its starting commit")
	}
	if got := MergeBase(ctx, dir, head, "target", opts); got != base {
		t.Fatalf("merge base %q", got)
	}
	gitIn(t, dir, "checkout", "target")
	gitIn(t, dir, "commit", "--allow-empty", "-m", "new base")
	newer := gitIn(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "checkout", "--detach", head)
	gitIn(t, dir, "merge", "--no-edit", "target")
	merged, err := Snapshot(ctx, dir, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer merged.Remove()
	if merged.BaseCommit != newer || strings.Join(merged.ChangedPaths, ",") != "change" {
		t.Fatalf("after merging target: %v", merged)
	}
	if got := MergeBase(ctx, dir, head, "missing", opts); got != "" {
		t.Fatalf("missing branch gave %q", got)
	}
}
