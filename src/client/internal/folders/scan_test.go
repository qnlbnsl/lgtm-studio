package folders

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of ScanFolder and ListChildren, the folder steps of the guided first run of 2026-12-07.

// scanRepo makes a repository with one commit at the relative path below f.base, on branch.
func (f checkoutFixture) scanRepo(t *testing.T, relative, branch string) string {
	t.Helper()
	root := filepath.Join(f.base, relative)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, root, "init", "--quiet", "--template=", "--initial-branch="+branch)
	f.commitFile(t, root, "readme.txt", "hello\n", "First")
	return root
}

func scannedPaths(result ScanResult) []string {
	var paths []string
	for _, repository := range result.Repositories {
		paths = append(paths, repository.GetPath())
	}
	return paths
}

func TestScanFolderFindsRepositories(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	scanned := filepath.Join(f.base, "projects")
	alpha := f.scanRepo(t, "projects/alpha", "main")
	f.gitCommand(t, alpha, "remote", "add", "origin", "https://user:secret@example.invalid/team/alpha.git")
	deep := f.scanRepo(t, "projects/group/team/deep", "dev")
	// Depth 4 is below the scan.
	f.scanRepo(t, "projects/group/team/more/too-deep", "main")
	// Dependency, build and hidden folders are skipped.
	for _, skipped := range []string{"node_modules/pkg", "vendor/dep", "target/out", "dist/x", "build/y", ".venv/lib", ".hidden/repo"} {
		f.scanRepo(t, filepath.Join("projects", skipped), "main")
	}
	// A link inside the folder is not followed, to a folder outside or inside it.
	outside := f.scanRepo(t, "outside/linked", "main")
	if err := os.Symlink(outside, filepath.Join(scanned, "link-out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alpha, filepath.Join(scanned, "link-in")); err != nil {
		t.Fatal(err)
	}
	// A loop of links ends nowhere.
	if err := os.Symlink(scanned, filepath.Join(scanned, "group", "loop")); err != nil {
		t.Fatal(err)
	}
	dirty := f.scanRepo(t, "projects/dirty", "work")
	// A repository inside a repository is part of the outer one: the scan stops at the first .git.
	f.scanRepo(t, "projects/dirty/inner", "main")
	if err := os.WriteFile(filepath.Join(dirty, "readme.txt"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	detached := f.scanRepo(t, "projects/detached", "main")
	f.gitCommand(t, detached, "checkout", "--quiet", "--detach")

	for _, typed := range []string{scanned, "~/../projects"} {
		result, refusal := ScanFolder(t.Context(), typed, f.home, ScanOptions{})
		if refusal != folderOK || result.ResolvedPath != scanned || result.Cut {
			t.Fatalf("%s: scan = %s, %q, cut %t", typed, refusal, result.ResolvedPath, result.Cut)
		}
		want := []string{alpha, detached, dirty, deep}
		if got := scannedPaths(result); !slices.Equal(got, want) {
			t.Fatalf("%s: found %q, want %q", typed, got, want)
		}
	}
	result, _ := ScanFolder(t.Context(), scanned, f.home, ScanOptions{})
	byName := map[string]*linkv1.ScannedRepository{}
	for _, repository := range result.Repositories {
		byName[repository.GetName()] = repository
	}
	if got := byName["alpha"]; got.GetBranch() != "main" || !got.GetClean() ||
		got.GetRemote() != "https://example.invalid/team/alpha.git" {
		t.Fatalf("alpha = %v; want main, clean and the origin without its credential", got)
	}
	if got := byName["deep"]; got.GetBranch() != "dev" || got.Remote != nil {
		t.Fatalf("deep = %v; want dev without an origin", got)
	}
	if got := byName["dirty"]; got.GetClean() || got.GetBranch() != "work" {
		t.Fatalf("dirty = %v; want a changed work tree on work", got)
	}
	if got := byName["detached"]; got.Branch != nil || !got.GetClean() {
		t.Fatalf("detached = %v; want no branch", got)
	}
}

func TestScanFolderOfARepository(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	root := f.scanRepo(t, "single", "main")
	f.scanRepo(t, "single/nested", "main")
	result, refusal := ScanFolder(t.Context(), root, f.home, ScanOptions{})
	if refusal != folderOK || !slices.Equal(scannedPaths(result), []string{root}) {
		t.Fatalf("scan = %s, %q; want the folder itself", refusal, scannedPaths(result))
	}
}

func TestScanFolderKeepsCheckoutWhenGitDetailsAreUnavailable(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newCheckoutFixture(t)
	root := f.scanRepo(t, "Projects/example", "main")
	makeCheckoutDir(t, filepath.Join(f.base, "Projects", "broken"))
	makeCheckoutDir(t, filepath.Join(f.base, "Projects", "broken", ".git"))
	t.Setenv("PATH", f.home)

	for _, path := range []string{root, filepath.Dir(root)} {
		result, refusal := ScanFolder(t.Context(), path, f.home, ScanOptions{})
		if refusal != folderOK || !slices.Equal(scannedPaths(result), []string{root}) {
			t.Fatalf("scan = %s, %q", refusal, scannedPaths(result))
		}
		repo := result.Repositories[0]
		if !repo.DetailsUnavailable || repo.Name != "example" || repo.Branch != nil || repo.Remote != nil {
			t.Fatalf("unexpected checkout details: %v", repo)
		}
	}
}

func TestScanFolderCaps(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	scanned := filepath.Join(f.base, "many")
	var all []string
	for _, name := range []string{"a", "b", "c"} {
		all = append(all, f.scanRepo(t, filepath.Join("many", name), "main"))
	}
	result, refusal := ScanFolder(t.Context(), scanned, f.home, ScanOptions{MaxRepositories: 2})
	if refusal != folderOK || !result.Cut || !slices.Equal(scannedPaths(result), all[:2]) {
		t.Fatalf("a scan over its cap = %s, %q, cut %t; want the first two and cut", refusal, scannedPaths(result), result.Cut)
	}
	result, refusal = ScanFolder(t.Context(), scanned, f.home, ScanOptions{Limit: time.Nanosecond})
	if refusal != folderOK || !result.Cut || len(result.Repositories) != 0 {
		t.Fatalf("a scan over its time = %s, %q, cut %t; want nothing and cut", refusal, scannedPaths(result), result.Cut)
	}
	result, _ = ScanFolder(t.Context(), scanned, f.home, ScanOptions{MaxRepositories: 3})
	if result.Cut || len(result.Repositories) != 3 {
		t.Fatalf("a scan at its cap = %q, cut %t; want all three", scannedPaths(result), result.Cut)
	}
}

// TestScanFolderLeavesOutWorktrees checks that a linked worktree, whose .git file points into the
// worktrees folder of another repository's Git folder, is counted and not reported, and that a
// separated Git folder and a submodule, whose .git files point elsewhere, are still repositories.
func TestScanFolderLeavesOutWorktrees(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	scanned := filepath.Join(f.base, "projects")
	main := f.scanRepo(t, "projects/main", "main")
	// A worktree beside the repository, one two levels down, and one whose .git file holds a
	// relative path, as git worktree add --relative-paths writes it.
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "beside", filepath.Join(scanned, "main-beside"))
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "deep", filepath.Join(scanned, "trees", "main", "deep"))
	relative := filepath.Join(scanned, "main-relative")
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "relative", relative)
	if err := os.WriteFile(filepath.Join(relative, ".git"), []byte("gitdir: ../main/.git/worktrees/main-relative\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A worktree in a hidden folder and one outside the scanned folder are not reached.
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "hidden", filepath.Join(scanned, ".trees", "hidden"))
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "outside", filepath.Join(f.base, "elsewhere", "outside"))
	// A worktree of a repository outside the scanned folder is left out as well.
	other := f.scanRepo(t, "other", "main")
	f.gitCommand(t, other, "worktree", "add", "--quiet", "-b", "visit", filepath.Join(scanned, "other-visit"))

	// git init --separate-git-dir keeps the Git folder elsewhere and writes a .git file.
	separate := filepath.Join(scanned, "separate")
	for _, parent := range []string{"git-folders", "worktrees"} {
		if err := os.MkdirAll(filepath.Join(f.base, parent), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.gitCommand(t, f.base, "init", "--quiet", "--template=", "--initial-branch=main",
		"--separate-git-dir="+filepath.Join(f.base, "git-folders", "separate.git"), separate)
	f.commitFile(t, separate, "readme.txt", "hello\n", "First")
	// A submodule's .git file points into the modules folder of the outer repository's Git folder.
	// The scan of a folder inside the outer repository reaches it.
	library := f.scanRepo(t, "library", "main")
	outer := f.scanRepo(t, "outer", "main")
	f.gitCommand(t, outer, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", library, "parts/library")
	f.gitCommand(t, outer, "commit", "--quiet", "-m", "Add the library")
	submodule := filepath.Join(outer, "parts", "library")
	if data, err := os.ReadFile(filepath.Join(submodule, ".git")); err != nil || !strings.HasPrefix(string(data), "gitdir: ") {
		t.Fatalf("the submodule's .git entry = %q, %v; want a gitdir file", data, err)
	}
	// A separated Git folder in a folder named worktrees is not a worktree without a commondir file.
	trap := filepath.Join(scanned, "trap")
	f.gitCommand(t, f.base, "init", "--quiet", "--template=", "--initial-branch=main",
		"--separate-git-dir="+filepath.Join(f.base, "worktrees", "trap"), trap)
	f.commitFile(t, trap, "readme.txt", "hello\n", "First")

	result, refusal := ScanFolder(t.Context(), scanned, f.home, ScanOptions{})
	if refusal != folderOK || result.Cut {
		t.Fatalf("scan = %s, cut %t", refusal, result.Cut)
	}
	if want := []string{main, separate, trap}; !slices.Equal(scannedPaths(result), want) {
		t.Fatalf("found %q, want %q", scannedPaths(result), want)
	}
	if result.Worktrees != 4 {
		t.Fatalf("left out %d worktrees, want 4", result.Worktrees)
	}
	if got := result.Repositories[1]; got.GetBranch() != "main" || !got.GetClean() {
		t.Fatalf("the separated repository = %v; want main and clean", got)
	}

	result, refusal = ScanFolder(t.Context(), filepath.Join(outer, "parts"), f.home, ScanOptions{})
	if refusal != folderOK || !slices.Equal(scannedPaths(result), []string{submodule}) || result.Worktrees != 0 {
		t.Fatalf("scan of the submodule's parent = %s, %q, %d worktrees; want the submodule", refusal, scannedPaths(result), result.Worktrees)
	}
	// A worktree that is the scanned folder itself is left out too.
	result, refusal = ScanFolder(t.Context(), filepath.Join(scanned, "main-beside"), f.home, ScanOptions{})
	if refusal != folderOK || len(result.Repositories) != 0 || result.Worktrees != 1 {
		t.Fatalf("scan of a worktree = %s, %q, %d worktrees; want none and one worktree", refusal, scannedPaths(result), result.Worktrees)
	}
	// Worktrees do not count against the cap.
	result, _ = ScanFolder(t.Context(), scanned, f.home, ScanOptions{MaxRepositories: 3})
	if result.Cut || len(result.Repositories) != 3 || result.Worktrees != 4 {
		t.Fatalf("a scan at its cap = %q, cut %t, %d worktrees; want three repositories", scannedPaths(result), result.Cut, result.Worktrees)
	}
}

// TestScanFolderGitFileLimits checks that a .git file that is too long, a link, or a gitdir that
// cannot be resolved is not taken for a worktree, so the folder keeps today's treatment.
func TestScanFolderGitFileLimits(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	scanned := filepath.Join(f.base, "projects")
	main := f.scanRepo(t, "projects/main", "main")
	worktree := filepath.Join(f.base, "worktree")
	f.gitCommand(t, main, "worktree", "add", "--quiet", "-b", "real", worktree)
	gitFile := filepath.Join(worktree, ".git")
	line, err := os.ReadFile(gitFile)
	if err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(dir string) error{
		// A .git file longer than the bound, made of the real line and padding.
		"long": func(dir string) error {
			padded := append(append([]byte{}, line...), []byte(strings.Repeat("\n", maxGitFileBytes))...)
			return os.WriteFile(filepath.Join(dir, ".git"), padded, 0o600)
		},
		// A link to the worktree's .git file is not read.
		"link": func(dir string) error { return os.Symlink(gitFile, filepath.Join(dir, ".git")) },
		// A gitdir that names no folder.
		"missing": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(f.base, "absent", "worktrees", "x")+"\n"), 0o600)
		},
	} {
		dir := filepath.Join(scanned, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := setup(dir); err != nil {
			t.Fatal(err)
		}
		opened, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		entry := scanGitEntry(t.Context(), opened, dir)
		_ = opened.Close()
		if entry != gitEntryRepository {
			t.Errorf("%s: entry = %d, want a repository as before", name, entry)
		}
	}
	opened, err := os.Open(worktree)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if entry := scanGitEntry(t.Context(), opened, worktree); entry != gitEntryWorktree {
		t.Fatalf("the real worktree = %d, want a worktree", entry)
	}
}

func TestScanFolderRefusals(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	file := filepath.Join(f.base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(f.base, "empty")
	makeCheckoutDir(t, empty)
	for typed, want := range map[string]linkv1.FolderRefusal{
		filepath.Join(f.base, "absent"): folderNotFound,
		file:                            folderNotDirectory,
		"relative":                      folderPathNotUsable,
		"":                              folderPathNotUsable,
		"/" + strings.Repeat("a", 4096): folderPathNotUsable,
	} {
		if _, refusal := ScanFolder(t.Context(), typed, f.home, ScanOptions{}); refusal != want {
			t.Errorf("scan of %.40q = %s, want %s", typed, refusal, want)
		}
		if _, refusal := ListChildren(t.Context(), typed, f.home, 0); refusal != want {
			t.Errorf("list of %.40q = %s, want %s", typed, refusal, want)
		}
	}
	result, refusal := ScanFolder(t.Context(), empty, f.home, ScanOptions{})
	if refusal != folderOK || len(result.Repositories) != 0 || result.Cut {
		t.Fatalf("an empty folder = %s, %v", refusal, result)
	}
}

func TestListChildren(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	parent := filepath.Join(f.base, "parent")
	makeCheckoutDir(t, parent)
	f.scanRepo(t, "parent/repo", "main")
	for _, name := range []string{"plain", ".hidden", "node_modules"} {
		makeCheckoutDir(t, filepath.Join(parent, name))
	}
	if err := os.WriteFile(filepath.Join(parent, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := f.scanRepo(t, "outside", "main")
	if err := os.Symlink(outside, filepath.Join(parent, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.base, "absent"), filepath.Join(parent, "dangling")); err != nil {
		t.Fatal(err)
	}
	result, refusal := ListChildren(t.Context(), "~/../parent", f.home, 0)
	if refusal != folderOK || result.ResolvedPath != parent || result.Cut {
		t.Fatalf("list = %s, %q, cut %t", refusal, result.ResolvedPath, result.Cut)
	}
	var got []string
	for _, folder := range result.Folders {
		mark := ""
		if folder.GetIsRepository() {
			mark = "*"
		}
		got = append(got, folder.GetName()+mark)
	}
	want := []string{".hidden", "linked*", "node_modules", "plain", "repo*"}
	if !slices.Equal(got, want) {
		t.Fatalf("children = %q, want %q", got, want)
	}
	result, _ = ListChildren(t.Context(), parent, f.home, 2)
	if !result.Cut || len(result.Folders) != 2 || result.Folders[1].GetName() != "linked" {
		t.Fatalf("a list over its cap = %v; want the first two and cut", result)
	}
}
