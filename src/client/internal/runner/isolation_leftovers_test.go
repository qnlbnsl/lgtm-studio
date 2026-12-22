package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSandboxShowsCodexRelayAndSignIn(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	socketDir, err := os.MkdirTemp(os.TempDir(), "lgtm-relay-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	ctx, cancel := context.WithCancel(t.Context())
	r := &Runner{ctx: ctx, dir: filepath.Join(layout.state, "runner"), opts: Options{
		HelperExecutable: "/usr/bin/true", toolsSocket: filepath.Join(socketDir, keeperToolsSocketName),
	}}
	t.Cleanup(func() { cancel(); r.workers.Wait() })
	checkout, home, session := filepath.Join(layout.home, "work"), filepath.Join(layout.state, "harness-homes", "agent"),
		filepath.Join(layout.state, "sign-ins", "codex", "chosen")
	for _, folder := range []string{r.dir, checkout, home, session} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	box := &sandboxLaunch{Program: "/bin/sh", StateFolder: layout.state, Home: layout.home, StartID: "start", AgentFolder: checkout}
	launch := adapterLaunch{Program: "/usr/bin/true", Harness: "codex", Sandbox: box,
		CodexOverride: "/usr/bin/true", Members: map[string][32]byte{"/usr/bin/true": {1}},
		SignIn: &harnessSignIn{Home: home, CodexSession: session}}
	defer r.prepareCodexRelay(&launch, func(*linkv1.AccountLimitReading) {})()
	if launch.CodexOverride == "/usr/bin/true" {
		t.Fatal("the fixture did not prepare a relay")
	}
	config := filepath.Join(filepath.Dir(launch.CodexOverride), usageRelayConfig)
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	_, plan, err := sandboxCommand(launch, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	for path, writable := range map[string]bool{
		home: true, session: true, config: false, r.relays.path: true,
		launch.CodexOverride: false, "/usr/bin/true": false,
	} {
		if !slices.ContainsFunc(plan.Rows, func(row sandbox.Row) bool {
			return row.Source == path && row.Target == path && row.Writable == writable
		}) {
			t.Errorf("the sandbox is missing its %s mount (writable=%v)", filepath.Base(path), writable)
		}
	}
	if slices.ContainsFunc(plan.Rows, func(row sandbox.Row) bool { return row.Source == r.dir || row.Source == filepath.Dir(config) }) {
		t.Error("the sandbox exposed more than the relay's two files and socket")
	}
}

func TestRecoverDescriptionRemovesSandboxTemp(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	requireIsolationTestGuardState(t, layout.state)
	r := &Runner{dir: filepath.Join(layout.state, "runner"), opts: Options{StateDir: layout.state}}
	const name = "describe-crash"
	work := filepath.Join(layout.state, name)
	temp := sandbox.TempFolder(layout.state, name)
	for _, folder := range []string{r.dir, work, temp, sandbox.TempFolder(layout.state, "another-start")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Open(work)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	path := filepath.Join(r.dir, name+".json")
	lease, err := openGuardLease(path, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = lease.Close()
	if err := prepareGuardJournal(path, dir); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverDescriptions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Error("recovery left the description's sandbox temporary folder behind")
	}
	if _, err := os.Stat(sandbox.TempFolder(layout.state, "another-start")); err != nil {
		t.Fatal(err)
	}
}

func TestRefusedIsolationWinsBeforeSignIn(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home})
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateRefused})
	r := &Runner{opts: Options{Isolation: iso, Refresh: func() error {
		t.Error("the start prepared its checkout before checking isolation")
		return errors.New("checkout not ready")
	}}}
	l := newLead(runnerAgent, runnerStart, runnerRun)
	l.held = true
	request := &linkv1.StartAgent{AgentId: runnerAgent, Harness: "claude"}
	if got := r.prepareStart(t.Context(), l, request, func() bool { return true }); got !=
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE {
		t.Errorf("the start was refused as %s, want isolation unavailable", got)
	}
}

func TestSandboxStartReportsSkippedReadOnlyFolders(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the fixture uses bubblewrap's argument layout")
	}
	layout := newSandboxTestLayout(t)
	requireIsolationTestGuardState(t, layout.state)
	build := buildACPFixture(t)
	// The stand-in runs the real adapter after the guard has built its mount plan.
	boxProgram := isolationTestScript(t, layout.root, "bwrap", "while [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n")
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home})
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: boxProgram})
	if err := os.Mkdir(filepath.Join(layout.home, "present"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newRunnerFixture(t, build, 2, func(opts *Options) { opts.Isolation = iso })
	cmd := runnerStartCommand(runnerAgent, runnerStart, f.repo(t, "lead"), nil)
	cmd.GetStartAgent().ReadOnlyFolders = []string{"~/present", "~/missing"}
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}), false)
	f.admit(t, cmd, nil).require(t, runnerDone)
	for _, event := range f.reports.snapshot() {
		if started := event.GetAgentStarted(); started != nil {
			if got := started.GetSkippedReadOnlyFolders(); !slices.Equal(got, []string{"~/missing"}) {
				t.Errorf("the start reported skipped folders %q, want only ~/missing", got)
			}
			return
		}
	}
	t.Fatal("the runner did not emit a start report")
}

func TestSandboxMemoryLimitReportsStartupFailure(t *testing.T) {
	// Serial. A concurrent fork can retain the write descriptor of the fake scope controller until exec.
	if runtime.GOOS != "linux" {
		t.Skip("only Linux starts a systemd scope")
	}
	layout := newSandboxTestLayout(t)
	requireIsolationTestGuardState(t, layout.state)
	build := buildACPFixture(t)
	// This controller stands in for a user scope whose process ended before the session opened.
	ctl := isolationTestScript(t, layout.root, "systemctl", "echo ActiveState=failed\necho Result=oom-kill\n")
	f := newRunnerFixture(t, build, 2)
	dir := f.repo(t, "lead")
	f.script(t, runnerStart, acpAutoScript(), false)
	launch := f.launch[runnerStart]
	boxProgram := isolationTestScript(t, layout.root, "bwrap", "exit 1\n")
	data, err := os.ReadFile(boxProgram)
	if err != nil {
		t.Fatal(err)
	}
	launch.Members[boxProgram] = sha256.Sum256(data)
	scope := &sandboxScope{Prefix: []string{"/usr/bin/false", "--collect"}, Systemctl: ctl}
	launch.Sandbox = &sandboxLaunch{Program: boxProgram, StateFolder: layout.state, Home: layout.home,
		StartID: runnerStart, AgentFolder: dir, Scope: scope}
	f.launch[runnerStart] = launch
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerFail)
	requireRunnerStartReason(t, f, runnerStart, linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT)
}

func TestSandboxScopeAttributesItsOwnKill(t *testing.T) {
	// Serial. A concurrent fork can retain the write descriptor of the fake scope controller until exec.
	root := t.TempDir()
	ctl := isolationTestScript(t, root, "systemctl", `
case "$2" in
show)
	[ "$4" = "$SCOPE" ] || exit 2
	printf 'Result=%s\nActiveState=failed\n' "$RESULT"
	;;
reset-failed)
	[ "$3" = "$SCOPE" ] || exit 2
	printf '%s\n' "$3" > "$MARKER"
	;;
esac
`)
	for result, want := range map[string]bool{"oom-kill": true, "timeout": false} {
		scope := &sandboxScope{Prefix: []string{"/usr/bin/systemd-run", "--collect", "--", "env"}, Systemctl: ctl}
		nameGuardScope(&sandboxLaunch{Scope: scope})
		marker := filepath.Join(root, result)
		scope.Variables = []string{"SCOPE=" + scope.Unit, "RESULT=" + result, "MARKER=" + marker}
		prefix := scope.commandPrefix()
		if scope.Unit == "" || !slices.Contains(prefix, "--unit="+scope.Unit) || slices.Contains(prefix, "--collect") {
			t.Fatalf("scope arguments do not retain this unit's failed result: %v", prefix)
		}
		if memory, failed := scope.scopeEnd(); memory != want || !failed {
			t.Errorf("the scope reported %q, received memoryLimit=%v and failed=%v", result, memory, failed)
		}
		scope.resetFailed()
		if got, err := os.ReadFile(marker); err != nil || string(got) != scope.Unit+"\n" {
			t.Error("the supervisor did not release the exact failed scope")
		}
	}
}

func requireIsolationTestGuardState(t *testing.T, path string) {
	t.Helper()
	if err := state.CheckParents(path); err != nil {
		t.Skipf("the guard cannot use the fixture's state directory: %v", err)
	}
}

func isolationTestScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCodexStartExplainsMissingNestedSandbox(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		state sandbox.State
		want  string
	}{
		{"nested sandbox failed", sandbox.StateWorks, "Studio could not verify that Codex can run at this permission level. Choose another machine."},
		{"outer sandbox failed", sandbox.StateRefused, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			iso := NewIsolation(t.Context(), IsolationOptions{})
			iso.record(sandbox.Result{Kind: sandbox.KindSeatbelt, State: tc.state, Program: "/bin/sh"})
			r := &Runner{opts: Options{Isolation: iso, Refresh: func() error {
				t.Fatal("checked the folder after isolation was refused")
				return nil
			}}}
			l := newLead(runnerAgent, runnerStart, runnerRun)
			l.held = true
			l.worktree, l.record.Worktree = true, true
			request := &linkv1.StartAgent{Harness: codexHarness, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}
			if got := r.prepareStart(t.Context(), l, request, nil); got != errIsolationUnavailable.Reason() || l.preparationRefusal != tc.want {
				t.Fatalf("start returned %v with %q", got, l.preparationRefusal)
			}
			if l.worktree || l.record.Worktree || request.PermissionLevel != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
				t.Fatal("the refusal changed the level or claimed a worktree")
			}
		})
	}
}
