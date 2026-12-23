package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The first two plans coexist, as two live agents do. Each shell writes the same home name.
// A fresh plan for the first agent must still see only its own file after start cleanup.
func TestSandboxShellsHaveSeparateHomesAndCanResume(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	var program string
	switch runtime.GOOS {
	case "linux":
		program = testBubblewrap(t)
	case "darwin":
		var ok bool
		program, ok = Choose("")
		if !ok {
			t.Skip("no Seatbelt program is available")
		}
	default:
		t.Skip("no sandbox is defined for this operating system")
	}
	l := newLayout(t)
	first := l.spec
	first.SearchPath = "/usr/bin:/bin"
	first.ToolSocket, first.SSHAuthSocket = "", ""
	second := first
	second.StartID = "start-2"
	second.AgentID = "agent-2"
	second.AgentFolder = filepath.Join(l.home, "worktree-2")
	second.GitFolder = ""
	second.HarnessFolder = filepath.Join(l.state, "harness-homes", "agent-2")
	mustMkdir(t, second.AgentFolder)
	mustMkdir(t, second.HarnessFolder)
	makePlan := func(spec Spec) *Plan {
		t.Helper()
		plan, err := NewPlan(spec)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(plan.Close)
		return plan
	}
	// Both harness homes link only their sign-in's shared credentials.
	writeFile(t, filepath.Join(first.CodexSessionFolder, "auth.json"), "initial credential")
	for _, home := range []string{first.HarnessFolder, second.HarnessFolder} {
		if err := os.Symlink(filepath.Join(first.CodexSessionFolder, "auth.json"), filepath.Join(home, "auth.json")); err != nil {
			t.Fatal(err)
		}
	}
	a, b := makePlan(first), makePlan(second)
	homeSource := func(plan *Plan) string {
		t.Helper()
		row, ok := rowAt(plan, l.home)
		if !ok {
			t.Fatal("the plan has no home mount")
		}
		return row.Source
	}
	// Plant sensitive state in the old shared home. New launches must never import it.
	legacy := filepath.Join(Folder(l.state), "home")
	writeFile(t, filepath.Join(legacy, "legacy-secret"), "from the shared home")
	run := func(plan *Plan, argv ...string) {
		t.Helper()
		command, err := Wrap(program, plan, append([]string{"/bin/sh", "-eu", "-c"}, argv...))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), command.Path, command.Args[1:]...)
		cmd.Dir, cmd.ExtraFiles = plan.Dir, command.ExtraFiles
		cmd.Env = append([]string{"HOME=" + l.home, "PATH=/usr/bin:/bin"}, plan.Env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the sandbox home check failed: %v\n%s", err, out)
		}
	}
	run(a, `test "$(cat "$1/auth.json")" = 'initial credential'; printf renewed > "$1/auth.json"; printf first > "$1/harness-conversation"; printf first > "$HOME/conversation"`, "sh", first.HarnessFolder)
	run(b, `if test -e "$HOME/conversation"; then echo "another agent reads: $(cat "$HOME/conversation")"; exit 1; fi; test ! -e "$1/conversation"; test ! -e "$HOME/legacy-secret"; test "$(cat "$2/auth.json")" = renewed; test ! -e "$2/harness-conversation"; printf second > "$HOME/conversation"`, "sh", homeSource(a), second.HarnessFolder)
	run(a, `test "$(cat "$HOME/conversation")" = first; test ! -e "$1/conversation"`, "sh", homeSource(b))
	a.Close()
	if err := RemoveTempFolder(l.state, first.StartID); err != nil {
		t.Fatal(err)
	}
	first.StartID = "start-resumed"
	resumed := makePlan(first)
	run(resumed, `test "$(cat "$HOME/conversation")" = first; test "$(cat "$1/harness-conversation")" = first; test "$(cat "$1/auth.json")" = renewed`, "sh", first.HarnessFolder)
	if data, err := os.ReadFile(filepath.Join(legacy, "legacy-secret")); err != nil || string(data) != "from the shared home" {
		t.Fatalf("cleanup changed the old shared home: %q, %v", data, err)
	}
}

func TestAuxiliarySandboxHomesFollowStartCleanup(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	persistent, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer persistent.Close()
	auxiliary := l.spec
	auxiliary.AgentID = ""
	auxiliary.StartID = "description-1"
	first, err := NewPlan(auxiliary)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	auxiliary.StartID = "description-2"
	second, err := NewPlan(auxiliary)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for _, plan := range []*Plan{persistent, first, second} {
		writeFile(t, filepath.Join(plan.HomeFolder, "conversation"), plan.HomeFolder)
	}
	if first.HomeFolder == second.HomeFolder || first.HomeFolder == persistent.HomeFolder ||
		!within(first.HomeFolder, first.TempFolder) || !within(second.HomeFolder, second.TempFolder) {
		t.Fatal("auxiliary work did not get separate temporary homes")
	}
	if err := RemoveTempFolder(l.state, "description-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(first.HomeFolder); !os.IsNotExist(err) {
		t.Errorf("start cleanup kept the auxiliary home: %v", err)
	}
	for _, plan := range []*Plan{persistent, second} {
		if data, err := os.ReadFile(filepath.Join(plan.HomeFolder, "conversation")); err != nil || string(data) != plan.HomeFolder {
			t.Errorf("cleanup changed another home: %q, %v", data, err)
		}
	}
}

func TestSandboxHomesRejectRedirectedOrNonprivateDirectories(t *testing.T) {
	t.Parallel()
	for _, component := range []string{"sandbox", "homes", "agent", "nonprivate"} {
		t.Run(component, func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			home := HomeFolder(l.state, l.spec.AgentID)
			path := home
			switch component {
			case "sandbox":
				path = Folder(l.state)
				// The fixture already wrote its Git settings into this folder.
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
			case "homes":
				path = filepath.Dir(home)
			}
			mustMkdir(t, filepath.Dir(path))
			outside := t.TempDir()
			writeFile(t, filepath.Join(outside, "conversation"), "must survive")
			if component == "nonprivate" {
				mustMkdir(t, path)
				if err := os.Chmod(path, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
			if plan, err := NewPlan(l.spec); err == nil {
				plan.Close()
				t.Error("the sandbox accepted a redirected or nonprivate home")
			}
			if data, err := os.ReadFile(filepath.Join(outside, "conversation")); err != nil || string(data) != "must survive" {
				t.Errorf("the rejected plan changed files outside its home: %q, %v", data, err)
			}
		})
	}
}
