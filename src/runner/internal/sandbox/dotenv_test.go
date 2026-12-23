//go:build linux || darwin

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestDotenvSandbox(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program, ok := Choose("")
	if runtime.GOOS == "linux" {
		program = testBubblewrap(t)
	} else if !ok {
		t.Skip("no sandbox installed")
	}
	for _, kind := range []string{"agent", "read-only", "job"} {
		t.Run(kind, func(t *testing.T) {
			l := newLayout(t)
			spec := l.spec
			spec.ToolSocket, spec.SSHAuthSocket = "", ""
			spec.ReadOnlyCheckout = kind == "read-only"
			extra := filepath.Join(l.home, ".cargo")
			for _, name := range []string{".env", ".env.local", "api/.env.production", "api/.ENV.STAGING", ".env.example.local"} {
				writeFile(t, filepath.Join(l.worktree, name), "private")
			}
			writeFile(t, filepath.Join(extra, ".env"), "private")
			writeFile(t, filepath.Join(l.worktree, ".env.example"), "example")
			writeFile(t, filepath.Join(l.worktree, "api/.env.sample"), "sample")
			if err := os.Symlink(".env", filepath.Join(l.worktree, "alias")); err != nil {
				t.Fatal(err)
			}
			script := `set -eu
cd "$1"
test "$(cat .env.example)" = example
test "$(cat api/.env.sample)" = sample
for f in .env .env.local api/.env.production api/.ENV.STAGING .env.example.local alias "$2/.env"; do
 if cat "$f" >/dev/null 2>&1 || (exec 3<"$f") 2>/dev/null; then echo "read $f"; exit 1; fi
 if (echo replaced >"$f") 2>/dev/null; then echo "wrote $f"; exit 1; fi
done`
			if runtime.GOOS == "darwin" {
				script += "\nif cat api/.env.late >/dev/null 2>&1; then exit 1; fi"
			}
			argv := []string{"/bin/sh", "-c", script, "test", l.worktree, extra}
			var cmd Command
			var err error
			if kind == "job" {
				cmd, err = WrapJob(program, l.state, []string{l.worktree}, []string{extra}, "", false, argv)
			} else {
				plan, e := NewPlan(spec)
				if e != nil {
					t.Fatal(e)
				}
				defer plan.Close()
				cmd, err = Wrap(program, plan, argv)
			}
			if err != nil {
				t.Fatal(err)
			}
			// A rule in the macOS profile must cover paths absent when it was generated.
			if runtime.GOOS == "darwin" {
				writeFile(t, filepath.Join(l.worktree, "api/.env.late"), "private")
			}
			run := exec.CommandContext(t.Context(), cmd.Path, cmd.Args[1:]...)
			run.ExtraFiles = cmd.ExtraFiles
			run.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + l.home}
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if b, err := os.ReadFile(filepath.Join(l.worktree, ".env")); err != nil || string(b) != "private" {
				t.Fatal("host file changed")
			}
		})
	}
}

func TestDotenvRefusesAmbiguousFiles(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			path := filepath.Join(l.worktree, "private")
			writeFile(t, path, "secret")
			link := os.Link
			if kind == "symlink" {
				link = os.Symlink
			}
			if err := link(path, filepath.Join(l.worktree, ".env")); err != nil {
				t.Fatal(err)
			}
			if plan, err := NewPlan(l.spec); err == nil {
				plan.Close()
				t.Fatal("unsafe launch accepted")
			}
		})
	}
}

func TestDotenvSearchPath(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	file := filepath.Join(l.home, ".local", "bin", ".env")
	writeFile(t, file, "private")
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if !slices.Contains(plan.Hidden, file) {
		t.Error("a tool folder exposed .env")
	}
}

func TestDotenvRecheckOnNextStart(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	plan.Close()
	file := filepath.Join(l.worktree, "sub", ".env")
	writeFile(t, file, "private")
	l.spec.StartID = "start-2"
	next, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if !slices.Contains(next.Hidden, file) {
		t.Error("the next launch missed a new path")
	}
}

// Tests that run side by side delete their temporary files while the next one starts. A name that
// is gone holds nothing to hide. A folder that is gone as a whole still refuses the start.
func TestDotenvScanSurvivesDeletedFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a/.env", "a/.env.local", "b/deep/file", "c/.env"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var hidden []string
	err := walkEnvironment(t.Context(), Row{Target: root}, func(path string) error {
		if len(hidden) == 0 {
			// The scan has already read these names.
			for _, name := range []string{"a/.env.local", "b"} {
				if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
					return err
				}
			}
		}
		hidden = append(hidden, path)
		return nil
	})
	if want := []string{filepath.Join(root, "a/.env"), filepath.Join(root, "c/.env")}; err != nil || !slices.Equal(hidden, want) {
		t.Fatalf("The scan hid %v with error %v, want %v.", hidden, err, want)
	}
	if err := walkEnvironment(t.Context(), Row{Target: filepath.Join(root, "b")}, func(string) error { return nil }); err == nil {
		t.Fatal("The scan accepted a folder that does not exist.")
	}
}
