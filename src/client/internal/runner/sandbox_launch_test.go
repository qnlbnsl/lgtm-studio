package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of the item s2-iso-client-launch of docs/specs/2026-12-02-isolation-of-agents-design.md.

// sandboxTestLayout is a machine for a launch: the owner's home with the state folder inside it.
type sandboxTestLayout struct {
	root, home, state string
}

func newSandboxTestLayout(t *testing.T) sandboxTestLayout {
	t.Helper()
	root := claimTestRoot(t)
	home := filepath.Join(root, "home")
	layout := sandboxTestLayout{root: root, home: home, state: filepath.Join(home, ".local", "state", "lgtm-client")}
	if err := os.MkdirAll(layout.state, 0o700); err != nil {
		t.Fatal(err)
	}
	return layout
}

// testSandboxProgram returns a bubblewrap that works on this machine, or skips the test: the
// system's, the one that LGTM_TEST_BUBBLEWRAP names, or a pinned copy in the adapter cache of the
// user who runs the tests.
func testSandboxProgram(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap runs only on Linux")
	}
	candidates := []string{os.Getenv("LGTM_TEST_BUBBLEWRAP")}
	if home, err := os.UserHomeDir(); err == nil {
		for _, pattern := range []string{"bubblewrap/*/bwrap", "codex/*/bwrap"} {
			found, _ := filepath.Glob(filepath.Join(home, ".local", "state", "lgtm-client", "adapter", pattern))
			candidates = append(candidates, found...)
		}
	}
	for _, candidate := range append(candidates, "") {
		if program, ok := sandbox.Choose(candidate); ok {
			return program
		}
	}
	t.Skip("no bubblewrap on this machine; set LGTM_TEST_BUBBLEWRAP")
	return ""
}

// The guard prepares the environment of rules 15 to 18: it drops the runtime folder and session
// bus and passes SSH_AUTH_SOCK only as a declared pair. Linux gets /tmp. On macOS, the Seatbelt
// command sets the agent home and the start's temporary folder later, under rules 42 and 43.
func TestSandboxedLaunchEnvironment(t *testing.T) {
	source := []string{
		"PATH=/usr/bin:/bin", "HOME=/home/owner", "TMPDIR=/home/owner/tmp", "TMP=/var/tmp", "TEMP=/x",
		"XDG_RUNTIME_DIR=/run/user/1000", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"SSH_AUTH_SOCK=/run/user/1000/ssh", "LANG=C.UTF-8",
	}
	plain, ok := guardEnvironment(source, adapterLaunch{})
	if !ok || !slices.Contains(plain, "XDG_RUNTIME_DIR=/run/user/1000") {
		t.Fatal("a launch without a sandbox lost the runtime folder; the fixture is wrong")
	}
	launch := adapterLaunch{Sandbox: &sandboxLaunch{Program: "/usr/bin/bwrap"}}
	env, ok := guardEnvironment(source, launch)
	if !ok {
		t.Fatal("the guard refused the environment of a sandboxed launch")
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS":
			t.Errorf("rule 15: the sandboxed adapter received %s", name)
		case "SSH_AUTH_SOCK":
			t.Error("rule 18: SSH_AUTH_SOCK passed without the owner's pair")
		case "TMPDIR", "TMP", "TEMP":
			if runtime.GOOS != "linux" {
				t.Errorf("the guard passed %s before the sandbox command set it: %q", name, env)
			}
		}
	}
	wants := []string{"HOME=/home/owner", "PATH=/usr/bin:/bin"}
	if runtime.GOOS == "linux" {
		wants = append(wants, "TMPDIR=/tmp", "TMP=/tmp", "TEMP=/tmp")
	}
	for _, want := range wants {
		if !slices.Contains(env, want) {
			t.Errorf("rules 16 and 17: the sandboxed environment lacks %s: %q", want, env)
		}
	}
	declared := append(slices.Clone(source), AgentEnvironment([]string{"SSH_AUTH_SOCK=/run/user/1000/ssh"})...)
	env, _ = guardEnvironment(declared, launch)
	if !slices.Contains(env, "SSH_AUTH_SOCK=/run/user/1000/ssh") {
		t.Error("rule 18: the owner's pair SSH_AUTH_SOCK did not pass")
	}
}

// A start on a machine whose last probe is not "Works" fails at once (rule 37), and a Codex start
// below "Full access" fails where Codex's own sandbox does not nest (rule 27). A start that may run
// carries the sandbox, whose program is a member of the launch (rule 4).
func TestIsolationRefusesStarts(t *testing.T) {
	layout := newSandboxTestLayout(t)
	program := filepath.Join(layout.root, "bwrap")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(layout.home, "work")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: "/usr/bin/true"})
	request := func(harness string, level linkv1.PermissionLevel) *linkv1.StartAgent {
		return &linkv1.StartAgent{AgentId: "agent", Harness: harness, PermissionLevel: level,
			ReadOnlyFolders: []string{"~/.cargo"}}
	}
	base := adapterLaunch{Program: "/opt/adapter", Members: map[string][32]byte{"/opt/adapter": {1}}}
	refused := func(name string, err error) {
		t.Helper()
		if startupReason(err) != linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE {
			t.Errorf("%s: the start was not refused as isolation unavailable: %v", name, err)
		}
	}
	full, review := linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW

	_, err := iso.startLaunch(base, "start-1", checkout, "", request("claude", full))
	refused("before any probe", err)

	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateRefused, Program: program})
	_, err = iso.startLaunch(base, "start-1", checkout, "", request("claude", full))
	refused("after a refused probe", err)

	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateMissing})
	_, err = iso.startLaunch(base, "start-1", checkout, "", request("claude", full))
	refused("after a missing probe", err)

	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program, Version: "0.11.0"})
	launch, err := iso.startLaunch(base, "start-1", checkout, "", request("claude", review))
	if err != nil {
		t.Fatalf("a Claude Code start on a working machine was refused: %v", err)
	}
	box := launch.Sandbox
	if box == nil || box.Program != program || box.StartID != "start-1" || box.AgentFolder != checkout ||
		box.StateFolder != layout.state || box.Home != layout.home || !slices.Equal(box.ReadOnlyFolders, []string{"~/.cargo"}) {
		t.Fatalf("the start's sandbox is incomplete: %+v", box)
	}
	data, _ := os.ReadFile(program)
	if digest, ok := launch.Members[program]; !ok || digest != sha256.Sum256(data) {
		t.Error("rule 4: the sandbox program is not a checked member of the launch")
	}
	if _, ok := base.Members[program]; ok {
		t.Error("the start changed the resolved launch's members in place")
	}
	if !validGuardLaunch(launch) {
		t.Error("the guard refuses the sandboxed launch")
	}
	broken := launch
	broken.Members = map[string][32]byte{"/opt/adapter": {1}}
	if validGuardLaunch(broken) {
		t.Error("rule 4: the guard accepts a sandbox program that is not a member of the launch")
	}

	_, err = iso.startLaunch(base, "start-2", checkout, "", request(codexHarness, review))
	refused("a Codex start below Full access where Codex does not nest", err)
	if _, err := iso.startLaunch(base, "start-3", checkout, "", request(codexHarness, full)); err != nil {
		t.Errorf("a Codex start at Full access was refused: %v", err)
	}
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program, Nested: []string{"codex"}})
	if _, err := iso.startLaunch(base, "start-4", checkout, "", request(codexHarness, review)); err != nil {
		t.Errorf("a Codex start below Full access was refused where Codex nests: %v", err)
	}

	facts := iso.Facts()
	if facts.GetKind() != linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP || facts.GetState() != linkv1.IsolationState_ISOLATION_STATE_WORKS ||
		!slices.Equal(facts.GetNestedHarnesses(), []string{"codex"}) {
		t.Errorf("Facts.isolation does not carry the last probe: %v", facts)
	}
}

// The probe reports "Missing" without a sandbox program and "Refused" for a program that does not
// confine, and Facts carries the state (rules 34 and 35). A stand-in for tests reports "Works"
// without a program and adds no sandbox to a launch.
func TestIsolationProbeStates(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Linux probe")
	}
	layout := newSandboxTestLayout(t)
	failing := filepath.Join(layout.root, "failing-bwrap")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	options := IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: "/usr/bin/true",
		SearchPath: "/usr/bin:/bin", SystemBubblewrap: filepath.Join(layout.root, "no-system-bwrap")}

	missing := NewIsolation(t.Context(), options)
	if got := missing.Probe(t.Context()); got.State != sandbox.StateMissing {
		t.Errorf("a machine without a sandbox program probed %v, not Missing", got.State)
	}
	if missing.Facts().GetState() != linkv1.IsolationState_ISOLATION_STATE_MISSING {
		t.Error("Facts did not report Missing")
	}

	options.Bubblewrap = failing
	refused := NewIsolation(t.Context(), options)
	refused.Ensure(t.Context())
	if refused.Facts().GetState() != linkv1.IsolationState_ISOLATION_STATE_REFUSED {
		t.Errorf("a failing sandbox program was not reported Refused: %v", refused.Facts())
	}

	standIn := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, StandIn: true})
	standIn.Ensure(t.Context())
	if standIn.Facts().GetState() != linkv1.IsolationState_ISOLATION_STATE_WORKS {
		t.Error("the stand-in of a test does not report Works")
	}
	if !slices.Contains(standIn.Facts().GetNestedHarnesses(), codexHarness) {
		t.Error("the stand-in of a test does not report Codex as nested, so the server holds Codex back")
	}
	launch, err := standIn.startLaunch(adapterLaunch{Program: "/opt/adapter"}, "s", layout.home, "",
		&linkv1.StartAgent{PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, Harness: codexHarness})
	if err != nil || launch.Sandbox != nil {
		t.Error("the stand-in refused a start or added a sandbox")
	}
}

// The Git settings file holds the owner's user.name and user.email and nothing else.
func TestSandboxGitConfigFile(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git on this machine")
	}
	layout := newSandboxTestLayout(t)
	if err := os.WriteFile(filepath.Join(layout.home, ".gitconfig"), []byte(
		"[user]\n\tname = Maya \\\"M\\\" Okafor\n\temail = maya@example.com\n\tsigningkey = SECRET\n[credential]\n\thelper = store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSandboxGitConfig(t.Context(), layout.state, layout.home, filepath.Dir(git)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sandbox.GitConfigFile(layout.state))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "SECRET") || strings.Contains(text, "credential") || strings.Contains(text, "store") {
		t.Errorf("the Git settings file holds more than the name and the address:\n%s", text)
	}
	cmd := exec.Command(git, "config", "--file", sandbox.GitConfigFile(layout.state), "--get", "user.name")
	cmd.Env = []string{"HOME=" + layout.root}
	name, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(name)) != `Maya "M" Okafor` {
		t.Errorf("user.name did not survive: %q %v", name, err)
	}
	cmd = exec.Command(git, "config", "--file", sandbox.GitConfigFile(layout.state), "--get", "user.email")
	cmd.Env = []string{"HOME=" + layout.root}
	email, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(email)) != "maya@example.com" {
		t.Errorf("user.email did not survive: %q %v", email, err)
	}
}

// The Git folder of a worktree is shown only when the worktree and its common Git folder name each
// other. A .git file that the agent rewrote to name another folder shows none.
func TestSandboxGitFolderIsTrusted(t *testing.T) {
	layout := newSandboxTestLayout(t)
	common := filepath.Join(layout.home, "repo", ".git")
	private := filepath.Join(common, "worktrees", "w1")
	worktree := filepath.Join(layout.home, "worktrees", "w1")
	for _, dir := range []string{private, worktree, filepath.Join(layout.home, ".ssh")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(worktree, ".git"), "gitdir: "+private+"\n")
	write(filepath.Join(private, "commondir"), "../..\n")
	write(filepath.Join(private, "gitdir"), filepath.Join(worktree, ".git")+"\n")
	if got := trustedGitFolder(worktree, layout.state, layout.home); got != common {
		t.Fatalf("the worktree's Git folder is %q, not %q", got, common)
	}
	lead := filepath.Join(layout.home, "repo")
	if got := trustedGitFolder(lead, layout.state, layout.home); got != common {
		t.Errorf("the main checkout's Git folder is %q, not %q", got, common)
	}
	write(filepath.Join(worktree, ".git"), "gitdir: "+filepath.Join(layout.home, ".ssh")+"\n")
	if got := trustedGitFolder(worktree, layout.state, layout.home); got != "" {
		t.Errorf("a rewritten .git file shows %q", got)
	}
	if got := trustedGitFolder(layout.root, layout.state, layout.home); got != "" {
		t.Errorf("a folder without Git shows %q", got)
	}
}

// A launch through the guard runs in the sandbox (rules 1 and 9 to 17): the owner's files are
// hidden, the agent's folder is writable, a write to the home path stays in the agent home, /tmp
// is the start's own, and the start's temporary folder is gone after the guard proved the end
// (rule 23).
func TestSandboxedLaunchThroughTheGuard(t *testing.T) {
	program := testSandboxProgram(t)
	build := buildACPFixture(t)
	layout := newSandboxTestLayout(t)
	for _, planted := range []string{filepath.Join(layout.home, "secret"), filepath.Join(layout.state, "key")} {
		if err := os.WriteFile(planted, []byte("private"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	checkout := filepath.Join(layout.home, "work")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(layout.root, "adapter.sh")
	body := `#!/bin/sh
test -e "$HOME/secret" && echo LEAK-secret
test -e "` + layout.state + `/key" && echo LEAK-state
echo written > "$PWD/written" || echo FAIL-agent-folder
echo outside > "$HOME/outside" 2>/dev/null
echo tmp > /tmp/mine || echo FAIL-tmp
cat "` + filepath.Join(AttachmentsRoot(layout.state), "agent-1") + `/note.txt" >/dev/null || echo FAIL-attachments
echo no > "` + filepath.Join(AttachmentsRoot(layout.state), "agent-1") + `/new" 2>/dev/null && echo LEAK-attachments-writable
echo "TMPDIR=$TMPDIR"
test -n "$XDG_RUNTIME_DIR" && echo LEAK-runtime
echo done
`
	if err := os.WriteFile(script, []byte(body), 0o500); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(script)
	base := adapterLaunch{Program: script, Version: "fixture", Members: map[string][32]byte{script: sha256.Sum256(data)}}
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: build.helper,
		SearchPath: "/usr/bin:/bin", Bubblewrap: program})
	if got := iso.Probe(t.Context()); got.State != sandbox.StateWorks {
		t.Fatalf("the probe with %s did not work: %v", program, got.State)
	}
	launch, err := iso.startLaunch(base, "sandboxed-start", checkout, "",
		&linkv1.StartAgent{AgentId: "agent-1", Harness: "claude", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS})
	if err != nil {
		t.Fatal(err)
	}
	// The agent's attached files are readable inside, and only readable.
	if err := os.WriteFile(filepath.Join(AttachmentsRoot(layout.state), "agent-1", "note.txt"), []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	process, err := startGuard(ctx, guardSpec{Helper: build.helper, Launch: launch, Directory: dir,
		Env:         []string{"PATH=/usr/bin:/bin", "HOME=" + layout.home, "XDG_RUNTIME_DIR=" + layout.root},
		JournalPath: filepath.Join(layout.root, "runner", "start.json")})
	if err != nil {
		t.Fatalf("the guard did not start the sandboxed launch: %v", err)
	}
	_ = process.Input.Close()
	output, _ := io.ReadAll(io.LimitReader(process.Output, 1<<16))
	_ = process.Stop()
	if err := process.GroupGone(ctx); err != nil {
		t.Fatalf("the guard did not prove the end: %v", err)
	}
	text := string(output)
	if !strings.Contains(text, "done") {
		t.Fatalf("the adapter did not run to its end:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "LEAK-") || strings.HasPrefix(line, "FAIL-") {
			t.Errorf("inside the sandbox: %s", line)
		}
	}
	if !strings.Contains(text, "TMPDIR=/tmp") {
		t.Errorf("rule 17: TMPDIR is not /tmp:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(checkout, "written")); err != nil {
		t.Error("the write to the agent's folder did not reach the machine")
	}
	if _, err := os.Stat(filepath.Join(layout.home, "outside")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a write to the home path reached the owner's home folder")
	}
	if _, err := os.Stat(sandbox.TempFolder(layout.state, "sandboxed-start")); !errors.Is(err, os.ErrNotExist) {
		t.Error("rule 23: the start's temporary folder is left after the guard proved the end")
	}
}

// A missing system pasta is installed before the result is reported, then reused by launches.
func TestIsolationInstallsPinnedPasta(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux networking")
	}
	source := os.Getenv("LGTM_TEST_PASTA")
	if source == "" {
		var ok bool
		source, ok = sandbox.ChoosePasta("")
		if !ok {
			t.Skip("no real pasta; set LGTM_TEST_PASTA")
		}
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	program := testSandboxProgram(t)
	build := buildACPFixture(t)
	layout := newSandboxTestLayout(t)
	cache, _ := pastaFixture(t)
	part := *cache.part
	archive := makeAdapterFixtureArchive(t, part.Asset, []adapterFixtureMember{{name: part.Member, data: data}})
	part.ArchiveSHA256 = sha256.Sum256(archive)
	part.MemberSHA256 = sha256.Sum256(data)
	part.MemberSize = int64(len(data))
	cache.part = &part
	fetches := 0
	cache.openArchive = func(context.Context, string) (io.ReadCloser, error) {
		fetches++
		return io.NopCloser(bytes.NewReader(archive)), nil
	}
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: build.helper,
		SearchPath: "/usr/bin:/bin", Bubblewrap: program, Pasta: filepath.Join(layout.root, "missing-pasta")})
	iso.pasta = cache
	result := iso.Probe(t.Context())
	if result.State != sandbox.StateWorks || result.PrivateNetwork != sandbox.StateWorks || result.Pasta == "" || fetches != 1 {
		t.Fatalf("first probe: %+v, fetches=%d", result, fetches)
	}
	if got := iso.Probe(t.Context()); got.Pasta != result.Pasta || fetches != 1 {
		t.Fatalf("cache not reused: %+v, fetches=%d", got, fetches)
	}
	checkout := filepath.Join(layout.home, "checkout")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	base := adapterLaunch{Program: "/usr/bin/true", Members: map[string][32]byte{}}
	launch, err := iso.otherLaunch(base, "pinned-pasta-launch", checkout)
	if err != nil {
		t.Fatal(err)
	}
	if !validSandboxLaunch(launch) || launch.Sandbox.Pasta != result.Pasta || launch.Members[result.Pasta] != part.MemberSHA256 {
		t.Fatalf("launch lost its verified pasta: %+v", launch.Sandbox)
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	cmd, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin", "HOME=" + layout.home}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	plan.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	delete(launch.Members, result.Pasta)
	if validSandboxLaunch(launch) {
		t.Fatal("guard accepted a pin without its launch digest")
	}
	// Replace the file, as an update might, even if a just-ended namespace still holds its inode.
	folder := filepath.Dir(result.Pasta)
	if err := os.Chmod(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(folder, "changed-pasta")
	if err := os.WriteFile(replacement, []byte("#!/bin/sh\nexit 0\n"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, result.Pasta); err != nil {
		t.Fatal(err)
	}
	if _, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin"}, dir); err == nil {
		plan.Close()
		t.Fatal("launch accepted a changed pasta")
	}
}
