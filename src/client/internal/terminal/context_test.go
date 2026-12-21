package terminal

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

type shellReport struct {
	Sequence          uint64
	Directory         string
	Branch            string
	DetachedHead      string
	Command           string
	StartingDirectory bool
}

func TestOwnerShellContextComesFromTheShellAndReplays(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"bash", "zsh", "sh"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			bin, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("%s is unavailable", shell)
			}
			helper, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(folder, "home")
			repo := filepath.Join(folder, "work tree")
			for _, dir := range []string{home, repo} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			git := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = repo
				cmd.Env = testgit.Env()
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			if shell != "sh" {
				git("init", "-q", "-b", "main")
				git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "initial")
			}
			writeFile := func(name, contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(home, name), []byte(contents), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(".bash_profile", "export PATH=\"$HOME:$PATH\"\nprintf 'login-startup\\n'\nPROMPT_COMMAND='printf \"fixture-prompt> \"'\n")
			writeFile(".zprofile", "printf 'login-startup\\n'\n")
			writeFile(".zshrc", "PROMPT='fixture-prompt> '\n")
			writeFile("context-probe", "#!/bin/sh\nprintf 'probe-started\\n'\nexec sleep 30\n")
			manager := NewManager(Options{StateDir: t.TempDir(), Helper: helper, Env: []string{
				"SHELL=" + bin, "HOME=" + home, "PATH=" + home + ":" + os.Getenv("PATH"), "PS1=fixture-prompt> ",
			}})
			closeAll(t, manager, "context")
			a, err := manager.Open(t.Context(), "context", folder, 80, 24)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if err := a.conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			var sequence uint64
			until := func(a *Attachment, match func(shellReport) bool, want string) shellReport {
				t.Helper()
				for {
					kind, bytes, err := readFrame(a.conn)
					if err != nil {
						t.Fatalf("no %s; previous sequence %d, output %q: %v", want, sequence, output.String(), err)
					}
					switch kind {
					case frameOutput:
						output.Write(bytes[8:])
					case 'm':
						var got shellReport
						if err := json.Unmarshal(bytes, &got); err != nil || got.Sequence < sequence || strings.Contains(string(bytes), "fixture-argument") {
							t.Fatalf("invalid shell report: %s (%v)", bytes, err)
						}
						sequence = got.Sequence
						if match(got) {
							return got
						}
					}
				}
			}
			write := func(s string) {
				t.Helper()
				if err := a.Write([]byte(s)); err != nil {
					t.Fatal(err)
				}
			}
			if shell == "sh" {
				until(a, func(r shellReport) bool { return r.StartingDirectory && r.Directory == folder }, "starting directory")
				return
			}
			until(a, func(r shellReport) bool { return !r.StartingDirectory && r.Directory == folder }, "first prompt")
			write("cd 'work tree'; git switch -qc changed\n")
			until(a, func(r shellReport) bool { return r.Directory == repo && r.Branch == "changed" && r.Command == "" }, "changed branch")
			write("git switch -q --detach HEAD\n")
			head := git("rev-parse", "HEAD")
			until(a, func(r shellReport) bool { return r.DetachedHead == head && r.Command == "" }, "detached head")
			write("context-probe fixture-argument\n")
			running := until(a, func(r shellReport) bool { return r.Command == "context-probe" }, "running command")
			again, err := manager.Attach(context.Background(), "context", 0)
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			_ = again.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			replayed := until(again, func(r shellReport) bool { return r.Command == "context-probe" }, "replayed running label")
			if replayed != running {
				t.Fatalf("reattached snapshot = %+v, want %+v", replayed, running)
			}
			for !strings.Contains(output.String(), "probe-started") {
				kind, data, err := readFrame(again.conn)
				if err != nil {
					t.Fatalf("foreground process did not start: %v", err)
				}
				if kind == frameOutput {
					output.Write(data[8:])
				}
			}
			if err := again.Write([]byte{3}); err != nil {
				t.Fatal(err)
			}
			cleared := until(again, func(r shellReport) bool { return r.Command == "" && r.DetachedHead == head }, "prompt after interrupt")
			if cleared.Sequence <= running.Sequence || !strings.Contains(output.String(), "login-startup") || !strings.Contains(output.String(), "fixture-prompt>") {
				t.Fatalf("missing normal startup, prompt or newer snapshot: %+v %q", cleared, output.String())
			}
		})
	}
}

func TestShellMetadataScreensLabelsAndClearsTheCommand(t *testing.T) {
	t.Parallel()
	running := ShellContext{Sequence: 3, Directory: "/test/work", Branch: "main", Command: "sleep"}
	got := acceptMetadata(running, "p\t"+"/"+strings.Repeat("d", 1024)+"\tbranch\tcontains\x1bcontrol")
	if got != (ShellContext{Sequence: 3}) {
		t.Fatalf("a prompt should clear the command and omit unsafe labels, got %+v", got)
	}
	for _, input := range []string{"r\tcurl secret", "r\tbad\x1b", "r\t" + strings.Repeat("r", 65)} {
		got := acceptMetadata(running, input)
		if got.Command != "" {
			t.Errorf("the command label was admitted: %q", got.Command)
		}
	}
}
