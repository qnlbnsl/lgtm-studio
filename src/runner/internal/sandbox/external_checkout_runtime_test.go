package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSandboxHidesExternalLinkedCheckout(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	var program string
	switch runtime.GOOS {
	case "linux":
		program = testBubblewrap(t)
	case "darwin":
		var ok bool
		program, ok = Choose("")
		if !ok {
			t.Skip("No Seatbelt program is available.")
		}
	default:
		t.Skip("No sandbox is defined for this operating system.")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	state := filepath.Join(home, "state")
	main := filepath.Join(root, "external", "checkout")
	worktree := filepath.Join(home, "worktree")
	mainFile := filepath.Join(main, "main-only.txt")
	safe := filepath.Join(root, "safe")
	safeFile := filepath.Join(safe, "shared.txt")
	writeFile(t, mainFile, "main checkout only\n")
	writeFile(t, safeFile, "shared read-only contents\n")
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
		return string(out)
	}
	git(main, "init", "--initial-branch=main")
	git(main, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "Fixture")
	git(main, "worktree", "add", "--lock", "-b", "worker", worktree)
	lead := filepath.Join(home, "lead")
	git(main, "worktree", "add", "--lock", "--reason", "managed", "-b", "lead", lead)
	leadTip := git(lead, "rev-parse", "HEAD")
	common, err := GitCommonFolder(worktree)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(Spec{
		Home: home, StateFolder: state, StartID: "external-checkout", AgentFolder: worktree,
		GitFolder: common, ReadOnlyFolders: []string{filepath.Dir(main), safe},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	// This sibling was created after the plan and has no Git lock.
	legacy := filepath.Join(home, "legacy")
	git(main, "worktree", "add", "-b", "legacy", legacy)
	const script = `set -eu
test "$HOME" = "$3"
if cat "$1"; then exit 10; fi
if (printf 'exposed\n' > "$1"); then exit 11; fi
test "$(cat "$2")" = 'shared read-only contents'
if (printf 'writable\n' > "$2"); then exit 12; fi
printf 'agent home write\n' > "$HOME/home-write"
printf 'worktree write\n' > worker.txt
git add worker.txt
git commit -m 'The worker committed its file.'
test ! -e "$4"
test ! -e "$5"
if git worktree unlock "$4"; then exit 16; fi
if git worktree unlock .; then exit 17; fi
git worktree prune --expire now 2>/dev/null || :
test -f "$6/legacy/HEAD" || { echo "pruned sibling"; exit 13; }
test -f "$6/lead/locked" || exit 14
if (printf 'overwrite' > "$6/lead/gitdir"); then exit 15; fi
test -f "$6/worktree/locked"
git status --porcelain
`
	insideHome := home
	if runtime.GOOS == "darwin" {
		insideHome = plan.HomeFolder
	}
	command, err := wrapCommand(program, plan, []string{
		"/bin/sh", "-c", script, "sh", mainFile, safeFile, insideHome, lead, legacy, filepath.Join(common, "worktrees"),
	})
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
	for _, sibling := range []string{lead, legacy} {
		if git(sibling, "rev-parse", "HEAD") != leadTip {
			t.Fatal("changed a sibling's commit")
		}
	}
	if _, err := os.Stat(filepath.Join(common, "worktrees", "lead", "locked")); err != nil {
		t.Fatal(err)
	}
	if got := git(worktree, "show", "HEAD:worker.txt"); got != "worktree write\n" {
		t.Errorf("The worktree committed %q, want the worker's file.", got)
	}
	if data, err := os.ReadFile(filepath.Join(plan.HomeFolder, "home-write")); err != nil || string(data) != "agent home write\n" {
		t.Errorf("The agent home write read back as %q, %v.", data, err)
	}
	if _, err := os.Lstat(filepath.Join(home, "home-write")); !os.IsNotExist(err) {
		t.Errorf("The home write must be absent from the owner's home, got %v.", err)
	}
}
