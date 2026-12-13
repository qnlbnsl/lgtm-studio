package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGlobalChatSystemSandbox(t *testing.T) {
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
	} {
		bad := chat
		change(&bad)
		if plan, err := NewPlan(bad); err == nil {
			plan.Close()
			t.Errorf("accepted %s", name)
		}
	}
}
