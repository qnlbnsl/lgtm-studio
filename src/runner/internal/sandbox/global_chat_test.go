package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestGlobalChatSystemSandbox(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	var program string
	switch runtime.GOOS {
	case "linux":
		program = testBubblewrap(t)
	case "darwin":
		var ok bool
		if program, ok = Choose(""); !ok {
			t.Skip("Seatbelt unavailable")
		}
	default:
		t.Skip("No supported sandbox")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	state := filepath.Join(home, "state")
	scratch := filepath.Join(state, "chat-scratch", "test")
	harness := filepath.Join(state, "harness-homes", "test")
	if err := os.MkdirAll(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(harness, 0700); err != nil {
		t.Fatal(err)
	}
	secret := []string{filepath.Join(home, ".ssh", "known_hosts"), filepath.Join(home, "repo", "code"), filepath.Join(root, "elsewhere", "code"),
		GitConfigFile(state), filepath.Join(state, "harness-homes", "other", "session"), filepath.Join(state, "sign-ins", "other", "token")}
	for _, path := range secret {
		writeFile(t, path, "synthetic")
	}
	dir, err := os.Open(scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	plan, err := NewPlan(Spec{GlobalChat: true, ReadOnlyCheckout: true, StateFolder: state, Home: home, StartID: "start", AgentFolder: scratch,
		AgentFolderFile: dir, HarnessFolder: harness, SearchPath: filepath.Join(home, "repo")})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	const script = `
set -eu
for file in "$@"; do
  if cat "$file"; then exit 1; fi
done
if (echo leak > scratch-file); then exit 2; fi
echo private > "$HOME/home-file"
echo transcript > "$HARNESS/session"
`
	cmd, err := Wrap(program, plan, append([]string{"/bin/sh", "-c", script, "sh"}, secret...))
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), cmd.Path, cmd.Args[1:]...)
	run.ExtraFiles = cmd.ExtraFiles
	run.Dir = plan.Dir
	run.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + home, "HARNESS=" + harness}, plan.Env...)
	if data, err := run.CombinedOutput(); err != nil {
		t.Fatalf("global chat isolation: %v\n%s", err, data)
	}
	if _, err := os.Stat(filepath.Join(home, "home-file")); !os.IsNotExist(err) {
		t.Fatal("the chat wrote to the owner home")
	}
}

func TestGlobalChatRejectsAdditionalGrants(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	scratch := filepath.Join(state, "scratch")
	harness := filepath.Join(state, "harness")
	for _, path := range []string{scratch, harness} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Open(scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	chat := Spec{GlobalChat: true, ReadOnlyCheckout: true, StateFolder: state, Home: t.TempDir(), StartID: "fixture", AgentFolder: scratch, AgentFolderFile: dir, HarnessFolder: harness}
	if err := checkGlobalChat(chat); err != nil {
		t.Fatal(err)
	}
	redirected := filepath.Join(state, "other-account")
	if err := os.Symlink(t.TempDir(), redirected); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Spec){
		"credential directory": func(s *Spec) { s.CodexSessionFolder = redirected },
		"credential file":      func(s *Spec) { s.CloudCredentialsFile = filepath.Join(state, "missing") },
		"harness":              func(s *Spec) { s.HarnessFolder = redirected },
		"general home":         func(s *Spec) { s.AgentID = "repository-agent" },
		"Git folder":           func(s *Spec) { s.GitFolder = "/fixture/.git" },
		"tools":                func(s *Spec) { s.ToolSocket = "/fixture/tool.sock" },
		"agent forwarding":     func(s *Spec) { s.SSHAuthSocket = "/fixture/auth.sock" },
		"signing key":          func(s *Spec) { s.SigningKey = "/fixture/key" },
		"attachments":          func(s *Spec) { s.AttachmentsFolder = "/fixture/files" },
		"read-only folder":     func(s *Spec) { s.ReadOnlyFolders = []string{"/fixture"} },
		"writable scratch":     func(s *Spec) { s.ReadOnlyCheckout = false },
		// The Architecture marker alone grants nothing: it needs the socket and the program.
		"marker alone": func(s *Spec) { s.ArchitectureTools = true },
		"program alone": func(s *Spec) {
			s.RunnerProgram = "/bin/sh"
		},
	} {
		bad := chat
		change(&bad)
		if plan, err := NewPlan(bad); err == nil {
			plan.Close()
			t.Errorf("accepted %s", name)
		}
	}
}

// architectureToolsSpec returns the launch of the dedicated Architecture agent's chat: a global
// chat with the socket of its tool server and the runner program, and nothing else.
func architectureToolsSpec(t *testing.T) Spec {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state")
	scratch, harness := filepath.Join(state, "chat-scratch", "test"), filepath.Join(state, "harness-homes", "test")
	for _, path := range []string{scratch, harness} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A short folder keeps the socket's path below the limit of a Unix socket address.
	sockets, err := os.MkdirTemp("", "lgtm-arch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	if sockets, err = filepath.EvalSymlinks(sockets); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(sockets, "t.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	program := filepath.Join(root, "bin", "lgtm-runner")
	writeFile(t, program, "synthetic program")
	dir, err := os.Open(scratch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	return Spec{GlobalChat: true, ArchitectureTools: true, ReadOnlyCheckout: true, StateFolder: state, Home: filepath.Join(root, "home"),
		StartID: "fixture", AgentFolder: scratch, AgentFolderFile: dir, HarnessFolder: harness, ToolSocket: socket, RunnerProgram: program}
}

// TestArchitectureChatToolSocket checks the one relaxation of a global chat's sandbox (decision of
// 2026-12-15): the chat of the dedicated Architecture agent sees the socket of its tool server and
// the runner program. Its folder stays read-only and empty, and it gets no folder of a checkout.
func TestArchitectureChatToolSocket(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The runner builds launch plans inside the Linux worker on Windows.")
	}
	spec := architectureToolsSpec(t)
	plan, err := NewPlan(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	socket, ok := rowAt(plan, spec.ToolSocket)
	if !ok || !socket.Writable || socket.Source != spec.ToolSocket {
		t.Fatalf("the tool socket is not shown for connecting: %+v", socket)
	}
	program, ok := rowAt(plan, spec.RunnerProgram)
	if !ok || program.Writable {
		t.Fatalf("the runner program is not shown read-only: %+v", program)
	}
	scratch, ok := rowAt(plan, spec.AgentFolder)
	if !ok || scratch.Writable {
		t.Fatalf("the chat's folder is not read-only: %+v", scratch)
	}

	// The plan differs from an ordinary global chat's by exactly these two rows.
	plain := spec
	plain.ArchitectureTools, plain.ToolSocket, plain.RunnerProgram = false, "", ""
	base, err := NewPlan(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	var extra []string
	for _, row := range plan.Rows {
		if _, known := rowAt(base, row.Target); !known && !within(row.Target, plan.TempFolder) {
			extra = append(extra, row.Target)
		}
	}
	slices.Sort(extra)
	want := []string{spec.RunnerProgram, spec.ToolSocket}
	slices.Sort(want)
	if !slices.Equal(extra, want) {
		t.Fatalf("the Architecture chat adds the rows %q, want %q", extra, want)
	}

	// Every other start keeps its rule: an ordinary global chat gets no tool socket, and a start
	// with a folder cannot claim the marker.
	for name, change := range map[string]func(*Spec){
		"socket without the marker": func(s *Spec) { s.ArchitectureTools = false },
		"marker without the chat":   func(s *Spec) { s.GlobalChat = false },
		"no socket":                 func(s *Spec) { s.ToolSocket = "" },
		"no program":                func(s *Spec) { s.RunnerProgram = "" },
		"a file as the socket":      func(s *Spec) { s.ToolSocket = s.RunnerProgram },
		"a folder as the program":   func(s *Spec) { s.RunnerProgram = s.StateFolder },
		"missing socket":            func(s *Spec) { s.ToolSocket = filepath.Join(filepath.Dir(s.ToolSocket), "none.sock") },
		"relative socket":           func(s *Spec) { s.ToolSocket = "t.sock" },
		"program the chat can write": func(s *Spec) {
			s.RunnerProgram = filepath.Join(s.HarnessFolder, "lgtm-runner")
			writeFile(t, s.RunnerProgram, "planted")
		},
		"writable folder":  func(s *Spec) { s.ReadOnlyCheckout = false },
		"Git folder":       func(s *Spec) { s.GitFolder = "/fixture/.git" },
		"read-only folder": func(s *Spec) { s.ReadOnlyFolders = []string{"/fixture"} },
		"attachments":      func(s *Spec) { s.AttachmentsFolder = "/fixture/files" },
		"hook socket":      func(s *Spec) { s.HookSocket = s.ToolSocket },
		"agent home":       func(s *Spec) { s.AgentID = "repository-agent" },
	} {
		bad := spec
		change(&bad)
		if plan, err := NewPlan(bad); err == nil {
			plan.Close()
			t.Errorf("accepted %s", name)
		}
	}
}

// TestArchitectureChatSystemSandbox runs the Architecture chat's plan in the system sandbox. The
// process inside sees the tool socket and the runner program, and still cannot write its folder.
func TestArchitectureChatSystemSandbox(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	var program string
	switch runtime.GOOS {
	case "linux":
		program = testBubblewrap(t)
	case "darwin":
		var ok bool
		if program, ok = Choose(""); !ok {
			t.Skip("Seatbelt unavailable")
		}
	default:
		t.Skip("No supported sandbox")
	}
	spec := architectureToolsSpec(t)
	outside := filepath.Join(filepath.Dir(spec.StateFolder), "repo", "code")
	writeFile(t, outside, "synthetic")
	plan, err := NewPlan(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	const script = `
set -eu
test -S "$1"
test "$(cat "$2")" = "synthetic program"
if (echo planted > "$2") 2>/dev/null; then exit 1; fi
if (echo leak > scratch-file) 2>/dev/null; then exit 2; fi
if cat "$3" 2>/dev/null; then exit 3; fi
`
	cmd, err := Wrap(program, plan, []string{"/bin/sh", "-c", script, "sh", spec.ToolSocket, spec.RunnerProgram, outside})
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), cmd.Path, cmd.Args[1:]...)
	run.ExtraFiles = cmd.ExtraFiles
	run.Dir = plan.Dir
	run.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + spec.Home}, plan.Env...)
	if data, err := run.CombinedOutput(); err != nil {
		t.Fatalf("Architecture chat isolation: %v\n%s", err, data)
	}
}
