package sandbox

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Git in a sandbox never reports the hidden files of the main checkout as deleted, and it works in the
// agent's own worktree. The branch that the main checkout has open stays protected from a push.
func TestGitDoesNotReportTheHiddenCheckoutAsDeleted(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	var program string
	switch runtime.GOOS {
	case "linux":
		program = testBubblewrap(t)
	case "darwin":
		var ok bool
		if program, ok = Choose(""); !ok {
			t.Skip("No Seatbelt program is available.")
		}
	default:
		t.Skip("No sandbox is defined for this operating system.")
	}
	for _, tc := range []struct {
		name     string
		readOnly bool
	}{{"writable worktree", false}, {"read-only worktree", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			state := filepath.Join(home, "state")
			main := filepath.Join(root, "external", "checkout")
			worktree := filepath.Join(home, "worktree")
			writeFile(t, filepath.Join(main, "tracked.txt"), "tracked\n")
			writeFile(t, GitConfigFile(state), "[user]\n\tname = Fixture\n\temail = fixture@example.invalid\n")
			git := func(dir string, args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "/usr/bin/git", args...)
				cmd.Dir = dir
				cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("Git %v failed: %v\n%s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			git(main, "init", "--initial-branch=main")
			git(main, "add", ".")
			git(main, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "Fixture")
			git(main, "worktree", "add", "--lock", "-b", "worker", worktree)
			common, err := GitCommonFolder(worktree)
			if err != nil {
				t.Fatal(err)
			}
			if got := HiddenCheckout(worktree, common); got != main {
				t.Errorf("The hidden checkout of the worktree is %q, want %q.", got, main)
			}
			if got := HiddenCheckout(main, filepath.Join(main, ".git")); got != "" {
				t.Errorf("The main checkout itself has the hidden checkout %q.", got)
			}
			plan, err := NewPlan(Spec{Home: home, StateFolder: state, StartID: "hidden-checkout",
				AgentFolder: worktree, GitFolder: common, ReadOnlyCheckout: tc.readOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			const script = `set -u
if out=$(git -C "$1" status --porcelain 2>&1); then echo "status of the main checkout: $out"; exit 10; fi
case "$out" in *' D '*) echo "$out"; exit 11;; esac
if git -C "$1" diff --quiet 2>/dev/null; then exit 12; fi
if (printf x >> "$1/.git/config") 2>/dev/null; then exit 13; fi
test "$(git rev-parse --show-toplevel)" = "$2" || exit 14
test -z "$(git status --porcelain)" || exit 15
test "$(git show main:tracked.txt)" = tracked || exit 16
if [ "$3" = false ]; then
	printf 'work\n' > work.txt
	git add work.txt && git commit -qm Work || exit 17
	if git push -q . HEAD:main 2>/dev/null; then exit 18; fi
	test -z "$(git status --porcelain)" || exit 19
fi
exit 0
`
			readOnly := "false"
			if tc.readOnly {
				readOnly = "true"
			}
			command, err := wrapCommand(program, plan, []string{"/bin/sh", "-c", script, "sh", main, resolvePath(worktree), readOnly})
			if err != nil {
				t.Fatal(err)
			}
			run := exec.CommandContext(t.Context(), command.Path, command.Args[1:]...)
			run.Dir = plan.Dir
			run.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1"}, plan.Env...)
			run.ExtraFiles = command.ExtraFiles
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("The sandbox checks failed: %v\n%s", err, out)
			}
			// The repository's own config is unchanged.
			if got := git(main, "status", "--porcelain"); got != "" {
				t.Errorf("The main checkout reports %q.", got)
			}
			if left, err := filepath.Glob(filepath.Join(Folder(state), "git-config-*")); err != nil || len(left) != 0 {
				t.Errorf("The plan left %v, %v.", left, err)
			}
		})
	}
}

// Git reads the common config for each linked worktree once the repository has worktree settings, so the
// config of such a repository stays as it is.
func TestCheckoutConfigWithWorktreeSettingsStays(t *testing.T) {
	t.Parallel()
	for _, extension := range []bool{false, true} {
		l := newLayout(t)
		git := filepath.Join(l.root, "external", "checkout", ".git")
		writeFile(t, filepath.Join(git, "worktrees", "keep"), "")
		config := "[core]\n\tbare = false\n"
		if extension {
			config += "[extensions]\n\tworktreeConfig = true\n"
		}
		writeFile(t, filepath.Join(git, "config"), config)
		l.spec.GitFolder = git
		plan, err := NewPlan(l.spec)
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		masked := false
		for _, row := range plan.Rows {
			masked = masked || row.Kind == RowData && row.Target == filepath.Join(git, "config")
		}
		if masked == extension || platformKind != KindBubblewrap && masked {
			t.Errorf("With worktree settings %v the plan masks the config: %v.", extension, masked)
		}
	}
}
