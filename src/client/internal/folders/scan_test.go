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
	f := newCheckoutFixture(t)
	root := f.scanRepo(t, "single", "main")
	f.scanRepo(t, "single/nested", "main")
	result, refusal := ScanFolder(t.Context(), root, f.home, ScanOptions{})
	if refusal != folderOK || !slices.Equal(scannedPaths(result), []string{root}) {
		t.Fatalf("scan = %s, %q; want the folder itself", refusal, scannedPaths(result))
	}
}

func TestScanFolderCaps(t *testing.T) {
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

func TestScanFolderRefusals(t *testing.T) {
	f := newCheckoutFixture(t)
	file := filepath.Join(f.base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(f.base, "empty")
	makeCheckoutDir(t, empty)
	for typed, want := range map[string]linkv1.FolderRefusal{
		filepath.Join(f.base, "absent"): folderNotDirectory,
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
