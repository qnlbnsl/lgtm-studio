package agents

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// interactiveRequest is an interactive start of Claude Code with a terminal.
func interactiveRequest() *linkv1.StartAgent {
	return &linkv1.StartAgent{
		AgentId: "agent-1", Harness: claudeHarness, Goal: "Say hello",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		RunMode:         linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE,
		TerminalId:      proto.String("6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"), WriterFence: 3,
	}
}

func TestNativeProfileNeverFollowsAnEarlierStartsLinks(t *testing.T) {
	t.Parallel()
	home, checkout, outside := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "owner")
	const original = `{"theme":"light"}`
	if err := os.WriteFile(outside, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if err := seedClaudeProfile(home, checkout); !errors.Is(err, errHarnessHome) {
		t.Fatalf("a linked profile returned %v", err)
	}
	if err := writePrivateFile(home, ".claude.json", []byte("null")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, ".claude.json.new")); err != nil {
		t.Fatal(err)
	}
	if err := seedClaudeProfile(home, checkout); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(outside); err != nil || string(content) != original {
		t.Fatal("seeding the private profile modified an unrelated file")
	}
}

// TestInteractiveStartsOnlyProvenHarnesses checks the gate of the interactive mode: Claude Code on
// Linux and macOS; never Codex before its preflight; a terminal that is a lowercase
// UUID; a resumed session that is one; and no terminal on an ACP start.
func TestInteractiveStartsOnlyProvenHarnesses(t *testing.T) {
	t.Parallel()
	supported := runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	if got, want := InteractiveHarness(claudeHarness), supported; got != want {
		t.Fatalf("InteractiveHarness(claude) = %v on %s", got, runtime.GOOS)
	}
	if InteractiveHarness("") != InteractiveHarness(claudeHarness) {
		t.Fatal("the empty harness is Claude Code")
	}
	for _, harness := range []string{codexHarness, cursorHarness, antigravityHarness, "unknown"} {
		if InteractiveHarness(harness) {
			t.Errorf("InteractiveHarness(%s) is true before its preflight", harness)
		}
	}
	if !nativeAdapterOf(claudeHarness).offered("darwin") {
		t.Error("Claude Code is missing from the macOS interactive inventory")
	}
	if err := nativeAdapterOf(codexHarness).prepare(&nativePlan{}); !errors.Is(err, errInteractiveRefused) {
		t.Errorf("the Codex adapter prepared a launch: %v", err)
	}

	if supported && interactiveRefused(interactiveRequest()) {
		t.Fatal("a valid interactive start of Claude Code was refused")
	}
	for name, change := range map[string]func(*linkv1.StartAgent){
		"codex":            func(r *linkv1.StartAgent) { r.Harness = codexHarness },
		"no terminal":      func(r *linkv1.StartAgent) { r.TerminalId = nil },
		"upper terminal":   func(r *linkv1.StartAgent) { r.TerminalId = proto.String("6F1C2B3A-4D5E-4F60-8A7B-9C0D1E2F3A4B") },
		"short terminal":   func(r *linkv1.StartAgent) { r.TerminalId = proto.String("t-1") },
		"bad resumed":      func(r *linkv1.StartAgent) { r.ResumeSessionId = proto.String("session-1") },
		"acp and terminal": func(r *linkv1.StartAgent) { r.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_ACP },
	} {
		request := interactiveRequest()
		change(request)
		if !interactiveRefused(request) {
			t.Errorf("the start with %s was not refused", name)
		}
	}
	acp := interactiveRequest()
	acp.RunMode, acp.TerminalId = linkv1.AgentRunMode_AGENT_RUN_MODE_UNSPECIFIED, nil
	if interactiveRefused(acp) || interactiveStart(acp) {
		t.Fatal("an ACP start was treated as interactive")
	}
}

// TestClaudeNativeLaunch checks the launch that K1 proved: the companion program, a chosen or a
// resumed session, the hooks and the settings on the command line, the first-run answers merged
// into the profile, the model, mode and instructions, and an API key under its own variable.
func TestClaudeNativeLaunch(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"userID":"kept","theme":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	checkout := t.TempDir()
	base := adapterLaunch{
		Program: "/cache/claude-agent-acp", ClaudeOverride: "/cache/claude",
		Members: map[string][32]byte{"/cache/claude-agent-acp": {1}, "/cache/claude": {2}},
		SignIn:  &harnessSignIn{Home: home, APIKey: "sk-test-key"},
	}
	request := interactiveRequest()
	request.ModelId = proto.String("haiku")
	plan, err := planNative(base, request, checkout, "Be brief.")
	if err != nil {
		t.Fatal(err)
	}
	plan.hook = testHookCommand
	if plan.resume || !validUUID(plan.session) || plan.session[14] != '4' {
		t.Fatalf("a new session got %q (resume %v), want a version 4 UUID", plan.session, plan.resume)
	}
	if err := prepareClaudeNative(plan); err != nil {
		t.Fatal(err)
	}
	launch := plan.launch
	if launch.Program != "/cache/claude" || launch.Native == nil || launch.Native.KeyVariable != nativeKeyVariable {
		t.Fatalf("the launch runs %q with %+v", launch.Program, launch.Native)
	}
	if !validGuardLaunch(launch) {
		t.Fatal("the guard refuses the native launch")
	}
	args := launch.Args
	if args[0] != "--session-id" || args[1] != plan.session {
		t.Fatalf("the program opens with %q", args[:2])
	}
	flag := func(name string) string {
		i := slices.Index(args, name)
		if i < 0 || i+1 >= len(args) {
			return "<missing>"
		}
		return args[i+1]
	}
	checkHelperDenials(t, strings.Split(flag("--disallowedTools"), ","))
	if flag("--setting-sources") != "" || !slices.Contains(args, "--strict-mcp-config") || flag("--model") != "haiku" ||
		flag("--permission-mode") != "auto" || flag("--append-system-prompt") != "Be brief." {
		t.Fatalf("the arguments are %q", args)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
		APIKeyHelper string `json:"apiKeyHelper"`
		Remote       *bool  `json:"disableRemoteControl"`
		SyncSkills   *bool  `json:"syncClaudeAiSkills"`
		SyncPlugins  *bool  `json:"syncClaudeAiPlugins"`
	}
	if err := json.Unmarshal([]byte(flag("--settings")), &settings); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "StopFailure", "SessionEnd", "PermissionRequest", "PostToolUse", "SubagentStart"} {
		hooks := settings.Hooks[event]
		if len(hooks) != 1 || len(hooks[0].Hooks) != 1 || hooks[0].Hooks[0].Type != "command" ||
			hooks[0].Hooks[0].Command != testHookCommand.command(event) {
			t.Fatalf("the hook of %s is %+v", event, hooks)
		}
	}
	if settings.APIKeyHelper != `printf %s "$LGTM_CLAUDE_API_KEY"` || settings.Remote == nil || !*settings.Remote {
		t.Fatalf("the settings are %+v", settings)
	}
	if settings.SyncSkills == nil || *settings.SyncSkills || settings.SyncPlugins == nil || *settings.SyncPlugins {
		t.Fatal("the interactive session must explicitly disable account skills and plugins")
	}
	if strings.Contains(flag("--settings"), "sk-test-key") {
		t.Fatal("the key is on the command line")
	}
	var profile map[string]any
	data, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatal(err)
	}
	project, _ := profile["projects"].(map[string]any)[checkout].(map[string]any)
	if profile["hasCompletedOnboarding"] != true || profile["theme"] != "light" || profile["userID"] != "kept" ||
		project["hasTrustDialogAccepted"] != true {
		t.Fatalf("the profile is %s", data)
	}

	env, ok := methodEnvironment(launch)
	if !ok || !slices.Contains(env, nativeKeyVariable+"=sk-test-key") || slices.ContainsFunc(env, func(e string) bool {
		return strings.HasPrefix(e, "ANTHROPIC_API_KEY=")
	}) {
		t.Fatalf("the program's key environment is %q", env)
	}

	resumed := interactiveRequest()
	resumed.ResumeSessionId = proto.String("0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d")
	base.SignIn = &harnessSignIn{Home: home, ClaudeToken: "sk-ant-oat-token"}
	plan, err = planNative(base, resumed, checkout, "")
	if err == nil {
		plan.hook = testHookCommand
	}
	if err != nil || prepareClaudeNative(plan) != nil {
		t.Fatal(err)
	}
	args = plan.launch.Args
	checkHelperDenials(t, strings.Split(flag("--disallowedTools"), ","))
	if plan.launch.Args[0] != "--resume" || plan.launch.Args[1] != "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d" ||
		slices.Contains(plan.launch.Args, "--append-system-prompt") || plan.launch.Native.KeyVariable != "" {
		t.Fatalf("the resumed launch is %q with %+v", plan.launch.Args, plan.launch.Native)
	}
	if strings.Contains(plan.launch.Args[slices.Index(plan.launch.Args, "--settings")+1], "apiKeyHelper") {
		t.Fatal("a token sign-in got an apiKeyHelper")
	}

	missing := base
	missing.ClaudeOverride = ""
	missing.Members = map[string][32]byte{"/cache/claude-agent-acp": {1}}
	plan, _ = planNative(missing, request, checkout, "")
	plan.hook = testHookCommand
	if err := prepareClaudeNative(plan); !errors.Is(err, errGuardAdapter) {
		t.Fatalf("a launch without the companion returned %v", err)
	}
	quoted := base
	quoted.SignIn = &harnessSignIn{Home: "/tmp/it's"}
	if _, err := planNative(quoted, request, checkout, ""); err == nil {
		t.Fatal("a harness folder with a quote was planned")
	}
	wrong := launch
	wrong.Program = "/cache/claude-agent-acp"
	if validGuardLaunch(wrong) {
		t.Fatal("the guard accepted a native launch of the adapter")
	}
}

// TestClaudeNativeSignals reads the hook records that the preflight observed.
func TestClaudeNativeSignals(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]nativeSignal{
		`{"hook_event_name":"SessionStart","session_id":"s","source":"resume"}`: {kind: nativeSignalReady, session: "s", source: "resume"},
		`{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"Hi"}`: {kind: nativeSignalPrompt, session: "s", prompt: "Hi"},
		`{"hook_event_name":"Stop","session_id":"s"}`:                           {kind: nativeSignalIdle, session: "s"},
		`{"hook_event_name":"StopFailure","session_id":"s","error":"rate"}`:     {kind: nativeSignalFailed, session: "s"},
		`{"hook_event_name":"SessionEnd","session_id":"s","reason":"other"}`:    {kind: nativeSignalEnding, session: "s"},
		`{"hook_event_name":"PreToolUse","session_id":"s"}`:                     {},
		`not json`: {},
	} {
		got, ok := claudeNativeSignal([]byte(line))
		if ok != (want.kind != nativeSignalNone) || got != want {
			t.Errorf("%s gave %+v %v, want %+v", line, got, ok, want)
		}
	}
}

// TestNativeInputTypesOnlyText checks that a prompt cannot press keys: control characters are
// dropped, and the text alone is pasted, with nothing added.
func TestNativeInputTypesOnlyText(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"\uFEFF/exit":                           "\\/exit",
		"\u200B!echo hi":                        " !echo hi",
		"\u2060/cost":                           "\\/cost",
		"\u200E\u200F /exit":                    " \\/exit",
		"\U000E0041/exit":                       "\\/exit",
		"\u00AD!rm -rf build":                   " !rm -rf build",
		"\uFE0F/model opus":                     "\\/model opus",
		"\u2028/exit":                           "\\/exit",
		"\u180E\u034F/exit":                     "\\/exit",
		"\U0001107F!echo again":                 " !echo again",
		"!rm -rf build":                         " !rm -rf build",
		"/cost":                                 "\\/cost",
		"  /model opus":                         "  \\/model opus",
		"\t!echo":                               "    !echo",
		"\n/exit":                               "\\/exit",
		"!a\nb\nc\nd":                           " !a\nb\nc\nd",
		"/cost " + strings.Repeat("word ", 200): "\\/cost " + strings.Repeat("word ", 200),
		"#note, ?help and &job":                 "#note, ?help and &job",
		"Use the value arr[I":                   "Use the value arr[I ",
		"Use the value arr[O":                   "Use the value arr[O ",
		"Fix the build.":                        "Fix the build.",
		"col1\tcol2":                            "col1    col2",
		"first\nsecond\n\n":                     "first\nsecond",
		"bell\x07 and escape\x1b":               "bell and escape",
		"Say hello":                             "Say hello",
		"Say hello\n":                           "Say hello",
		"a\x1b[201~\x03b\x7f\r":                 "a[201~b",
		"one\ntwo":                              "one\ntwo",
		"café\ttab":                             "café    tab",
	} {
		if got := string(newNativePrompt(text).input()); got != "\x1b[200~"+want+"\x1b[201~" {
			t.Errorf("The keeper types %q as %q, want %q.", text, got, want)
		}
	}
	if got := newNativePrompt("\x1b").input(); got != nil {
		t.Errorf("The keeper types an escape alone as %q.", got)
	}

	if got := newNativePrompt(" \x1b\n").input(); got != nil {
		t.Errorf("The keeper types an empty message as %q.", got)
	}
	if got := string(nativeCommand("/exit")); got != "/exit" {
		t.Errorf("The keeper types the command /exit as %q.", got)
	}

	if got := string(newNativePrompt("a\u200Bb\uFEFFc\u2029d").input()); got != "\x1b[200~abc\nd\x1b[201~" {
		t.Errorf("The keeper typed the invisible characters as %q.", got)
	}
}

// TestWriterFenceRefusesALowerFence checks that the runner keeps the highest fence of each agent
// and refuses a lower one, also after a restart of the agent supervisor.
func TestWriterFenceRefusesALowerFence(t *testing.T) {
	t.Parallel()
	r := &Runner{dir: t.TempDir()}
	for _, step := range []struct {
		fence uint64
		ok    bool
	}{{0, true}, {4, true}, {4, true}, {3, false}, {7, true}, {5, false}} {
		if err := r.acceptFence("agent-1", step.fence); (err == nil) != step.ok {
			t.Fatalf("fence %d returned %v", step.fence, err)
		}
	}
	again := &Runner{dir: r.dir}
	if got := again.acceptedFence("agent-1"); got != 7 {
		t.Fatalf("a new runner reads the fence %d, want 7", got)
	}
	if again.acceptFence("agent-2", 1) != nil {
		t.Fatal("another agent's fence was refused")
	}
}
