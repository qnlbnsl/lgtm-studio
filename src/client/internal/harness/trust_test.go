package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The tests of issue 1834: no executable in a checkout, or in a folder that a checkout or
// another account can write, runs as the client, and a harness finds nothing there.

const standinVersion = "echo '2.1.325 (Claude Code)'"

// plantedGit writes a git that only leaves a mark, into a folder of a new checkout.
func plantedGit(t *testing.T) (folder, mark string) {
	t.Helper()
	checkout := t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	folder = filepath.Join(checkout, "decoy")
	git := writeFake(t, folder, "git", `: > "$0.ran"`)
	return folder, git + ".ran"
}

// childPath reads the PATH that a fake wrote into the file beside it with the suffix .path.
func childPath(t *testing.T, fake string) []string {
	t.Helper()
	raw, err := os.ReadFile(fake + ".path")
	if err != nil {
		t.Fatalf("the fake did not run: %v", err)
	}
	return filepath.SplitList(string(raw))
}

func TestScanHarnessDoesNotFindPlantedGit(t *testing.T) {
	t.Parallel()
	decoy, mark := plantedGit(t)
	standin := t.TempDir()
	writeFake(t, standin, "claude", `git rev-parse --show-toplevel >/dev/null 2>&1
`+standinVersion)

	got := Scan(context.Background(), ScanOptions{SearchPath: []string{decoy, standin}, Home: t.TempDir()})
	if exists(mark) {
		t.Error("the stand-in harness ran the planted git from the search path of the scan")
	}
	if f := find(t, got, Claude); !f.Installed || f.Version != "2.1.325" {
		t.Errorf("claude is %+v, want installed with 2.1.325", f)
	}
}

func TestScanDoesNotRunPlantedHarness(t *testing.T) {
	t.Parallel()
	decoy, _ := plantedGit(t)
	planted := writeFake(t, decoy, "claude", `: > "$0.ran"
`+standinVersion)
	standin := t.TempDir()
	trusted := writeFake(t, standin, "claude", standinVersion)

	got := Scan(context.Background(), ScanOptions{SearchPath: []string{decoy, standin}, Home: t.TempDir()})
	if exists(planted + ".ran") {
		t.Error("the scan ran the planted harness in the checkout")
	}
	if f := find(t, got, Claude); !f.Installed || f.Version != "2.1.325" || f.Path != trusted {
		t.Errorf("claude is %+v, want installed from %s", f, trusted)
	}
}

func TestScanReportsHarnessInUntrustedFolder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		build func(t *testing.T) string // returns the folder that goes on the search path
	}{
		{"checkout folder", func(t *testing.T) string {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "node_modules", ".bin")
		}},
		{"linked worktree of a checkout", func(t *testing.T) string {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "tools", "bin")
		}},
		{"group-writable folder", func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "bin")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o775); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"others-writable folder", func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "bin")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o757); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"group-writable parent", func(t *testing.T) string {
			parent := filepath.Join(t.TempDir(), "shared")
			if err := os.Mkdir(parent, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, 0o775); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(parent, "bin")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := c.build(t)
			claude := writeFake(t, dir, "claude", `: > "$0.ran"
`+standinVersion)
			got := Scan(context.Background(), ScanOptions{SearchPath: []string{dir}, Home: t.TempDir()})
			if exists(claude + ".ran") {
				t.Error("the scan ran a harness in an untrusted folder")
			}
			f := find(t, got, Claude)
			if f.Installed || f.Version != "" || f.Problem != ProblemUntrusted || f.Path != claude {
				t.Errorf("claude is %+v, want not installed from %s with %q", f, claude, ProblemUntrusted)
			}
		})
	}
}

func TestScanReportsLinkIntoCheckout(t *testing.T) {
	t.Parallel()
	decoy, _ := plantedGit(t)
	target := filepath.Join(decoy, "claude-real")
	writeFake(t, decoy, "claude-real", `: > '`+target+`.ran'
`+standinVersion)
	bin := t.TempDir()
	link := filepath.Join(bin, "claude")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	got := Scan(context.Background(), ScanOptions{SearchPath: []string{bin}, Home: t.TempDir()})
	if exists(target + ".ran") {
		t.Error("the scan ran a harness that a trusted folder links into a checkout")
	}
	if f := find(t, got, Claude); f.Installed || f.Problem != ProblemUntrusted || f.Path != link {
		t.Errorf("claude is %+v, want not installed from %s with %q", f, link, ProblemUntrusted)
	}
}

func TestScanRunsTrustedHarnessWithFixedSearchPath(t *testing.T) {
	t.Parallel()
	// The shape of an installation by the native installer of Claude Code:
	// bin/claude links to share/claude/versions/<version>.
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	real := filepath.Join(versions, "2.1.325")
	writeFake(t, versions, "2.1.325", `printf %s "$PATH" > '`+real+`.path'
`+standinVersion)
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "share", "claude", "versions", "2.1.325"), filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	// The launcher and its runtime can come from separate installations.
	launcherBin := filepath.Join(home, "npm", "bin")
	runtimeBin := filepath.Join(home, "runtime", "bin")
	writeFake(t, runtimeBin, "lgtm-test-runtime", "echo 'codex-cli 0.98.0'")
	codex := writeFake(t, launcherBin, "codex", `printf %s "$PATH" > "$0.path"
lgtm-test-runtime`)
	untrusted := t.TempDir()
	if err := os.Chmod(untrusted, 0o777); err != nil {
		t.Fatal(err)
	}
	system := []string{t.TempDir(), t.TempDir()}
	search := []string{untrusted, runtimeBin, bin, launcherBin, runtimeBin, system[0]}
	// The fixture keeps the file checks when the sandbox remaps ownership of
	// the root and places a read-only marker named .git in the temporary folder.
	root, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	rootUID := root.Sys().(*syscall.Stat_t).Uid
	policy := trustPolicy{
		owners:    func(uid uint32) bool { return uid == rootUID || uid == uint32(os.Geteuid()) },
		sticky:    true,
		gitExempt: []string{"/tmp"},
	}

	got := scan(context.Background(), ScanOptions{SearchPath: search, Home: home}, policy, system)
	if f := find(t, got, Claude); !f.Installed || f.Version != "2.1.325" || f.Path != filepath.Join(bin, "claude") {
		t.Errorf("claude is %+v, want installed with 2.1.325 from %s", f, bin)
	}
	if f := find(t, got, Codex); !f.Installed || f.Version != "0.98.0" || f.Path != codex {
		t.Errorf("codex is %+v, want installed with 0.98.0 from %s", f, codex)
	}
	for fake, serviceOrder := range map[string][]string{
		real:  {bin, runtimeBin, launcherBin},
		codex: {launcherBin, runtimeBin, bin},
	} {
		want := append(serviceOrder, system...)
		if path := childPath(t, fake); !slices.Equal(path, want) {
			t.Errorf("the search path of %s is %q, want %q", fake, path, want)
		}
	}
}

func TestTrustedSystemFoldersAreOwnedByRoot(t *testing.T) {
	t.Parallel()
	for _, dir := range trustedSystemFolders() {
		if !slices.Contains(systemFolders, dir) {
			t.Errorf("%s is not a system folder", dir)
		}
		if !walkTrusted(dir, rootPolicy) || strings.Contains(dir, "..") {
			t.Errorf("%s does not pass the check of the system folders", dir)
		}
	}
	if os.Geteuid() != 0 && walkTrusted(t.TempDir(), rootPolicy) {
		t.Error("a folder of this user passes the check of the system folders")
	}
}
