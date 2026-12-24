package agents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// testHookCommand is the hook command of a plan that a test prepares without a runner.
var testHookCommand = nativeHookCommand{
	Program: "/opt/lgtm-runner", Socket: "/state/runner/hooks.sock", Token: strings.Repeat("ab", nativeHookTokenBytes),
}

// TestNativeHooksCallTheRunnerProgram checks rule 25: every hook of the program runs the runner
// program by its full path and the hook's kind. Each hook takes its socket and token from the
// environment. The permission hook gets the gate's time limit, its
// failure or time-out denies the request (onFailure), and it runs only for the tools that the gate
// handles, so that a question to the owner and a plan keep the program's own dialog also when the
// keeper cannot be reached. A plan without a hook command is not launched.
func TestNativeHooksCallTheRunnerProgram(t *testing.T) {
	t.Parallel()
	home, checkout := t.TempDir(), t.TempDir()
	base := adapterLaunch{
		Program: "/cache/claude-agent-acp", ClaudeOverride: "/cache/claude",
		Members: map[string][32]byte{"/cache/claude-agent-acp": {1}, "/cache/claude": {2}},
		SignIn:  &harnessSignIn{Home: home},
	}
	plan, err := planNative(base, interactiveRequest(), checkout, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareClaudeNative(plan); err == nil {
		t.Fatal("a plan without a hook command was prepared")
	}
	plan.hook = testHookCommand
	if err := prepareClaudeNative(plan); err != nil {
		t.Fatal(err)
	}
	args := plan.launch.Args
	var settings struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Type, Command, OnFailure string
				Timeout                  int
			}
		}
	}
	if err := json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Hooks) != 8 {
		t.Fatalf("the program has the hooks %v", settings.Hooks)
	}
	for event, entries := range settings.Hooks {
		hook := entries[0].Hooks[0]
		want := "'/opt/lgtm-runner' hook " + event
		if hook.Command != want || strings.Contains(hook.Command, "cat") {
			t.Fatalf("the hook of %s runs %q, want %q", event, hook.Command, want)
		}
		if limit := hook.Timeout; event == "PermissionRequest" && limit != 86400 || event != "PermissionRequest" && limit != 0 {
			t.Fatalf("the hook of %s has the time limit %d", event, limit)
		}
		if failure := hook.OnFailure; event == "PermissionRequest" && failure != "block" || event != "PermissionRequest" && failure != "" {
			t.Fatalf("the hook of %s has the failure handling %q", event, failure)
		}
		if matcher := entries[0].Matcher; event == "PermissionRequest" && matcher == "" || event != "PermissionRequest" && matcher != "" {
			t.Fatalf("the hook of %s matches %q", event, matcher)
		}
	}
	env, ok := guardEnvironment(plan.hook.environment(AgentEnvironment([]string{
		NativeHookTokenVariable + "=ignored", "FIXTURE_ENV=kept",
	})), plan.launch)
	if !ok || !slices.Contains(env, NativeHookTokenVariable+"="+testHookCommand.Token) ||
		!slices.Contains(env, NativeHookSocketVariable+"="+testHookCommand.Socket) ||
		!slices.Contains(env, "FIXTURE_ENV=kept") || slices.Contains(env, NativeHookTokenVariable+"=ignored") {
		t.Fatal("The guard did not retain the keeper's hook environment and the unrelated variable.")
	}

	// The program with the keeper away: it runs the permission hook for a tool that its matcher
	// matches, and its blocking failure denies the call; any other tool keeps the program's own
	// dialog, a question to the owner and a plan among them.
	matcher := regexp.MustCompile(settings.Hooks["PermissionRequest"][0].Matcher)
	away := filepath.Join(t.TempDir(), "away.sock")
	decide := func(tool string) string {
		if !matcher.MatchString(tool) {
			return "dialog"
		}
		var stdout, stderr bytes.Buffer
		code := HookMain(t.Context(), "PermissionRequest", away, testHookCommand.Token,
			strings.NewReader(`{"hook_event_name":"PermissionRequest","tool_name":"`+tool+`","tool_input":{}}`), &stdout, &stderr)
		if code != 0 || !strings.Contains(stdout.String(), `"behavior":"deny"`) {
			return "failed"
		}
		return "deny"
	}
	for tool, want := range map[string]string{
		"AskUserQuestion": "dialog", "ExitPlanMode": "dialog", "Task": "dialog", "mcp__": "dialog",
		"Bash": "deny", "Edit": "deny", "WebFetch": "deny", "mcp__lgtm__post": "deny",
		"Grep": "dialog", "Glob": "dialog", "LS": "dialog",
	} {
		if got := decide(tool); got != want {
			t.Fatalf("with the keeper away, %s ends as %s, want %s", tool, got, want)
		}
	}
}

// TestHookProgramFailsLoudly checks that a hook that cannot reach its keeper ends at once with a
// cause on its standard error. A permission hook prints a denial and ends with status 0, because the
// program reads no output of a failed hook whose failure blocks. A start hook tells the program to
// stop and ends with 1, as any other hook does. A token that no start holds is refused by a keeper
// that listens.
func TestHookProgramFailsLoudly(t *testing.T) {
	t.Parallel()
	socket := filepath.Join(t.TempDir(), "missing.sock")
	token := testHookCommand.Token
	for _, kind := range []string{"PermissionRequest", "SessionStart", "Stop"} {
		var stdout, stderr bytes.Buffer
		began := time.Now()
		code := HookMain(t.Context(), kind, socket, token, strings.NewReader(`{"hook_event_name":"`+kind+`"}`), &stdout, &stderr)
		want := 1
		if kind == "PermissionRequest" {
			want = 0
		}
		if code != want || !strings.Contains(stderr.String(), "did not reach the agent's keeper") || time.Since(began) > 5*time.Second {
			t.Fatalf("the %s hook ended with %d after %v: %q", kind, code, time.Since(began), stderr.String())
		}
		var out map[string]any
		switch kind {
		case "PermissionRequest":
			if json.Unmarshal(stdout.Bytes(), &out) != nil || !strings.Contains(stdout.String(), `"behavior":"deny"`) {
				t.Fatalf("the permission hook printed %q", stdout.String())
			}
		case "SessionStart":
			if json.Unmarshal(stdout.Bytes(), &out) != nil || out["continue"] != false {
				t.Fatalf("the start hook printed %q", stdout.String())
			}
		default:
			if stdout.Len() != 0 {
				t.Fatalf("the %s hook printed %q", kind, stdout.String())
			}
		}
	}

	r := &Runner{dir: shortTempDir(t), ctx: t.Context()}
	listening, err := r.openHookSocket()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := HookMain(t.Context(), "Stop", listening, token, strings.NewReader(`{}`), &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "start has ended") {
		t.Fatalf("a hook with an unknown token ended with %d: %q", code, stderr.String())
	}
}

// shortTempDir returns a temporary folder whose path fits a socket's address.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "lgtm-hook-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// TestNativePermissionDescribesClaudeTools checks rules 21 and 22: a permission hook's input
// becomes the request that the ACP runner reports for the same tool. A folder rule answers an
// absolute path, resolved with its links followed in the order that the file system follows them.
// A relative path without a working folder and an input with two targets leave the files
// unresolved, so that no folder rule answers the request. A tool of a tool server names its server
// in the pinned program's mcp_server object. A question to the owner and a change of mode are left
// to the program's own dialog.
func TestNativePermissionDescribesClaudeTools(t *testing.T) {
	t.Parallel()
	checkout, outside := t.TempDir(), t.TempDir()
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	resolved, _ := filepath.EvalSymlinks(checkout)
	away, _ := filepath.EvalSymlinks(outside)
	// checkout/link leads to outside/deep, so checkout/link/../x is outside/x for the file system
	// and checkout/x for a path that is cleaned first.
	if err := os.MkdirAll(filepath.Join(outside, "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(outside, "x"), filepath.Join(checkout, "x")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "deep"), filepath.Join(checkout, "link")); err != nil {
		t.Fatal(err)
	}
	describer := &acpSession{harness: claudeHarness, filter: outputFixtureOptions(&outputEventRecorder{}).Filter, dir: dir}
	describe := func(input string) *linkv1.PermissionAsked {
		t.Helper()
		// An input that the gate cannot read gets no decision, as the gate gives none.
		var hook nativePermissionInput
		if err := json.Unmarshal([]byte(input), &hook); err != nil {
			return nil
		}
		p, ok := nativePermission(hook, checkout)
		if !ok {
			return nil
		}
		asked, _ := describer.describePermission(p, requestCall{}, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		return asked
	}

	bash := describe(`{"tool_name":"Bash","tool_input":{"command":"make check","description":"Run the checks"},"cwd":"` + checkout + `"}`)
	if bash.GetAction() != linkv1.RequestAction_REQUEST_ACTION_EXECUTE || bash.GetCommand() != "make check" ||
		bash.GetFolder() != checkout || bash.GetPreview() != "Run the checks" {
		t.Fatalf("Bash is described as %v", bash)
	}
	edit := describe(`{"tool_name":"Edit","tool_input":{"file_path":"` + filepath.Join(checkout, "notes", "plan.md") + `","old_string":"a","new_string":"b"}}`)
	if edit.GetAction() != linkv1.RequestAction_REQUEST_ACTION_EDIT || edit.GetFiles().GetUnresolved() ||
		!slices.Equal(edit.GetFiles().GetPaths(), []string{filepath.Join(resolved, "notes", "plan.md")}) {
		t.Fatalf("Edit is described as %v", edit)
	}
	// Absolute paths resolve, a parent component after a link as the file system follows it.
	for input, want := range map[string]string{
		`{"tool_name":"Read","tool_input":{"file_path":"` + checkout + `/link/../x"}}`:                 filepath.Join(away, "x"),
		`{"tool_name":"Write","tool_input":{"file_path":"` + filepath.Join(checkout, "new.md") + `"}}`: filepath.Join(resolved, "new.md"),
	} {
		files := describe(input).GetFiles()
		if files.GetUnresolved() || !slices.Equal(files.GetPaths(), []string{want}) {
			t.Fatalf("%s is described with the files %v, want %s", input, files, want)
		}
	}
	// A relative path without a reported working folder, two targets and a parent component that
	// does not resolve leave the files unresolved. TestNativePermissionResolvesRelativePaths covers
	// a relative path with a working folder.
	for _, input := range []string{
		`{"tool_name":"Edit","tool_input":{"file_path":"notes/plan.md"}}`,
		`{"tool_name":"Edit","tool_input":{"file_path":"` + checkout + `/x","path":"` + checkout + `/y"}}`,
		`{"tool_name":"Write","tool_input":{"file_path":"` + checkout + `/missing/../new.md"}}`,
	} {
		files := describe(input).GetFiles()
		if !files.GetUnresolved() || len(files.GetPaths()) != 0 {
			t.Fatalf("%s is described with the files %v, want unresolved", input, files)
		}
	}
	fetch := describe(`{"tool_name":"WebFetch","tool_input":{"url":"https://example.com/page","prompt":"read"}}`)
	if fetch.GetAction() != linkv1.RequestAction_REQUEST_ACTION_FETCH || fetch.GetHost() != "example.com" {
		t.Fatalf("WebFetch is described as %v", fetch)
	}
	tool := describe(`{"tool_name":"mcp__lgtm__post","tool_input":{"text":"done"},"mcp_server":{"name":"lgtm","source":"sdk"}}`)
	if tool.GetAction() != linkv1.RequestAction_REQUEST_ACTION_TOOL || tool.GetTool().GetServer() != "lgtm" || tool.GetTool().GetName() != "post" {
		t.Fatalf("an MCP tool is described as %v", tool)
	}
	dotted := describe(`{"tool_name":"mcp__my_tools__post","tool_input":{},"mcp_server":{"name":"my.tools","source":"project"}}`)
	if dotted.GetTool().GetServer() != "my.tools" || dotted.GetTool().GetName() != "post" {
		t.Fatalf("a tool of a server with a dot in its name is described as %v", dotted)
	}
	// A rule is tested only against a subject that the report marks whole (subject_whole): a
	// command, resolved files, a host and a tool of a tool server are whole as the hook names them.
	for name, asked := range map[string]*linkv1.PermissionAsked{"Bash": bash, "Edit": edit, "WebFetch": fetch, "an MCP tool": tool, "a tool of a server with a dot": dotted} {
		if !asked.GetSubjectWhole() {
			t.Fatalf("the subject of %s is not marked whole: %v", name, asked)
		}
	}
	// An address cut inside its authority names a shorter host than the one fetched.
	long := describe(`{"tool_name":"WebFetch","tool_input":{"url":"https://example.com:` + strings.Repeat("1", requestURLRead) + `@other.example/page"}}`)
	if long.GetHost() != "" && long.GetSubjectWhole() {
		t.Fatalf("the host %q of an address cut inside its authority is marked whole", long.GetHost())
	}
	for _, input := range []string{
		`{"tool_name":"AskUserQuestion","tool_input":{"questions":[]}}`,
		`{"tool_name":"ExitPlanMode","tool_input":{}}`,
		`{"tool_name":"mcp__broken","tool_input":{}}`,
		`{"tool_name":"mcp__lgtm__post","tool_input":{},"mcp_server":{"name":"other","source":"user"}}`,
		`{"tool_name":"mcp__lgtm__post","tool_input":{},"mcp_server":"lgtm"}`,
		`{"tool_name":"","tool_input":{}}`,
	} {
		if asked := describe(input); asked != nil {
			t.Fatalf("%s is described as %v, want the program's own dialog", input, asked)
		}
	}
}

// TestNativeReadsNoUnapprovedInstructionFile checks rule 29. The program starts with the setting
// sources that the adapter's SDK passes for an ACP session's empty settingSources, which the SDK's
// documentation says loads no CLAUDE.md, names no further folder, and gets the repository file in
// its system prompt only when the owner approved it.
func TestNativeReadsNoUnapprovedInstructionFile(t *testing.T) {
	t.Parallel()
	home, checkout := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(checkout, "CLAUDE.md"), []byte("Unapproved rules."), 0o600); err != nil {
		t.Fatal(err)
	}
	base := adapterLaunch{
		Program: "/cache/claude-agent-acp", ClaudeOverride: "/cache/claude",
		Members: map[string][32]byte{"/cache/claude-agent-acp": {1}, "/cache/claude": {2}},
		SignIn:  &harnessSignIn{Home: home},
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, approved := range []bool{false, true} {
		var approvals [][]byte
		if approved {
			sum := sha256.Sum256([]byte("Unapproved rules."))
			approvals = [][]byte{sum[:]}
		}
		_, given := readRepositoryFile(dir, claudeHarness, approvals)
		plan, err := planNative(base, interactiveRequest(), checkout, withRepositoryFile("Server instructions.", given))
		if err != nil {
			t.Fatal(err)
		}
		plan.hook = testHookCommand
		if err := prepareClaudeNative(plan); err != nil {
			t.Fatal(err)
		}
		args := plan.launch.Args
		sources := slices.Index(args, "--setting-sources")
		if sources < 0 || args[sources+1] != "" || slices.Contains(args, "--add-dir") {
			t.Fatalf("the program reads settings and folders by %q", args)
		}
		prompt := args[slices.Index(args, "--append-system-prompt")+1]
		if strings.Contains(prompt, "Unapproved rules.") != approved {
			t.Fatalf("approved %v gave the system prompt %q", approved, prompt)
		}
	}
}

// TestInteractiveGateAndInbox checks rules 11, 13, 21 and 23 with the real guard, the built runner
// program as the hooks' program, and the stand-in program. A tool call of a typed turn opens a
// request; an allowing answer lets the call run; a message steered into the turn arrives through
// the hook after the tool call; a denying answer reaches the program with its reason, and a message
// that waits at the end of the turn is handed over there and the turn continues; a request that
// outlives the gate's limit is denied with a text that says so and closes. A turn that the owner
// types in the terminal opens a request and takes a steered message as a typed turn does.
func TestInteractiveGateAndInbox(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
		o.nativeGateLimit = 2 * time.Second
	})
	dir := f.repo(t, "lead")
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, dir, "Say hello"
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
	home, err := agentHarnessHome(f.root, runnerAgent)
	if err != nil {
		t.Fatal(err)
	}

	asked := func(number uint64) *linkv1.RequestAsked {
		t.Helper()
		return waitRow(t, f, "a RequestAsked", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == number }).GetRequestAsked()
	}
	answer := func(number uint64, decision linkv1.RequestDecision) *runnerAction {
		return f.admit(t, &linkv1.Command{Id: "answer-" + decision.String() + string(rune('0'+number)), Action: &linkv1.Command_AnswerRequest{
			AnswerRequest: &linkv1.AnswerRequest{AgentId: runnerAgent, StartId: runnerStart, Request: number,
				Answer: &linkv1.AnswerRequest_Decision{Decision: decision}},
		}}, nil)
	}
	steer := func(turn, item uint64, text string) *runnerAction {
		t.Helper()
		action := f.admit(t, &linkv1.Command{Id: "steer-" + text, Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
			AgentId: runnerAgent, StartId: runnerStart, Turn: turn, Item: item, Text: text, SteerOnly: true,
		}}}, nil)
		deadline := time.Now().Add(10 * time.Second)
		for {
			h := f.runner.hookStateOf(runnerStart)
			h.mu.Lock()
			waiting := len(h.inbox)
			h.mu.Unlock()
			if waiting == 1 {
				return action
			}
			if time.Now().After(deadline) {
				t.Fatal("the steered message never waited in the inbox")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	outputs := func(event string) []string {
		t.Helper()
		data, _ := os.ReadFile(filepath.Join(home, "fake-outputs.jsonl"))
		var seen []string
		scanner := bufio.NewScanner(bytes.NewReader(data))
		for scanner.Scan() {
			var row struct{ Event, Output string }
			if json.Unmarshal(scanner.Bytes(), &row) == nil && row.Event == event {
				seen = append(seen, row.Output)
			}
		}
		return seen
	}
	// settled waits until the program logged the outputs of an event that ok accepts: the keeper
	// reports a turn's end before the program logs the last hook's output.
	settled := func(event string, ok func([]string) bool) []string {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			got := outputs(event)
			if ok(got) || time.Now().After(deadline) {
				return got
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	index := func(match func(*linkv1.Event) bool) int {
		return slices.IndexFunc(f.reports.snapshot(), match)
	}
	// prompt types a prompt once the program waits for one: a turn's end precedes its idle report.
	prompt := func(turn uint64, text string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			f.runner.mu.Lock()
			l := f.runner.leads[runnerStart]
			idle := l != nil && l.native != nil && l.native.idleLocked()
			f.runner.mu.Unlock()
			if idle {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the program did not become idle")
			}
			time.Sleep(10 * time.Millisecond)
		}
		f.prompt(t, runnerStart, turn, text).require(t, runnerDone)
	}

	// An allowed call, with a message that arrives after it.
	prompt(2, "ASK first")
	first := asked(1)
	permission := first.GetPermission()
	if first.GetTurn() != 2 || permission.GetAction() != linkv1.RequestAction_REQUEST_ACTION_EXECUTE || permission.GetCommand() != "make check" {
		t.Fatalf("the first request is %v", first)
	}
	notes := steer(2, 3, "Also update the notes.")
	answer(1, linkv1.RequestDecision_REQUEST_DECISION_ALLOW).require(t, runnerDone)
	notes.require(t, runnerDone)
	waitRow(t, f, "the second turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 2 })
	steered := index(func(e *linkv1.Event) bool {
		return e.GetMessageDelivered().GetItem() == 3 &&
			e.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED
	})
	if steered < 0 || steered > index(func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 2 }) {
		t.Fatalf("the message was not steered before the turn's end: %v", f.reports.snapshot())
	}
	if got := outputs("PermissionRequest"); len(got) != 1 || !strings.Contains(got[0], `"behavior":"allow"`) {
		t.Fatalf("the permission hook printed %q", got)
	}
	if got := settled("PostToolUse", func(got []string) bool { return len(got) >= 1 }); len(got) != 1 || !strings.Contains(got[0], "additionalContext") || !strings.Contains(got[0], "Also update the notes.") {
		t.Fatalf("the hook after the tool call printed %q", got)
	}

	// A denied call, with a message that waits until the end of the turn.
	prompt(4, "ASK second")
	asked(2)
	tests := steer(4, 5, "Run the tests too.")
	answer(2, linkv1.RequestDecision_REQUEST_DECISION_DENY).require(t, runnerDone)
	tests.require(t, runnerDone)
	ended := waitRow(t, f, "the fourth turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 4 }).GetTurnEnded()
	if ended.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("the continued turn ended with %v", ended)
	}
	if got := outputs("PermissionRequest"); len(got) != 2 || !strings.Contains(got[1], `"behavior":"deny"`) || !strings.Contains(got[1], nativeDeniedText) {
		t.Fatalf("the permission hook printed %q", got)
	}
	stops := settled("Stop", func(got []string) bool { return len(got) >= 4 })
	if len(stops) < 3 || !strings.Contains(stops[len(stops)-2], `"decision":"block"`) ||
		!strings.Contains(stops[len(stops)-2], "Run the tests too.") || stops[len(stops)-1] != "" {
		t.Fatalf("the Stop hooks printed %q", stops)
	}
	model, err := os.ReadFile(filepath.Join(home, "fake-model.jsonl"))
	hook := f.runner.hookStateOf(runnerStart).command
	if err != nil || !bytes.Contains(model, []byte(" hook Stop")) ||
		bytes.Contains(model, []byte(hook.Token)) || bytes.Contains(model, []byte(hook.Socket)) {
		t.Fatal("The model's Stop feedback omitted the hook command or exposed its endpoint.")
	}
	if outputs := outputs("PostToolUse"); len(outputs) != 1 {
		t.Fatalf("a denied call ran its hook after the tool call: %q", outputs)
	}

	// A request that outlives the gate's limit.
	prompt(6, "ASK third")
	asked(3)
	waitRow(t, f, "the third request's close", func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 3 })
	waitRow(t, f, "the sixth turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 6 })
	if got := outputs("PermissionRequest"); len(got) != 3 || !strings.Contains(got[2], `"behavior":"deny"`) ||
		!strings.Contains(got[2], "time limit of 2 seconds") {
		t.Fatalf("the expired request printed %q", got)
	}
	answer(3, linkv1.RequestDecision_REQUEST_DECISION_ALLOW).require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)

	// A turn that the owner types in the terminal is a turn for the gate and for the inbox (rule 15).
	// The server numbers that turn, so the request names it by the identifier of its opening report.
	deadline := time.Now().Add(10 * time.Second)
	for {
		f.runner.mu.Lock()
		session := f.runner.leads[runnerStart].native
		idle := session.idleLocked()
		f.runner.mu.Unlock()
		if idle {
			if err := session.host.Write([]byte("ASK owner\r")); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the program did not become idle before the owner's prompt")
		}
		time.Sleep(10 * time.Millisecond)
	}
	opened := waitRow(t, f, "the opening of the owner's turn", func(e *linkv1.Event) bool {
		return e.GetThreadOutput().GetOwnerPrompt() == "ASK owner"
	}).GetThreadOutput().GetTerminalTurnId()
	fourth := asked(4)
	if opened == "" || fourth.GetTurn() != 0 || fourth.GetTerminalTurnId() != opened {
		t.Fatalf("the request of the owner's turn %q is %v", opened, fourth)
	}
	owners := steer(8, 9, "And the owner's notes.")
	answer(4, linkv1.RequestDecision_REQUEST_DECISION_ALLOW).require(t, runnerDone)
	owners.require(t, runnerDone)
	waitRow(t, f, "the end of the owner's turn", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTerminalTurnId() == opened })
	if index(func(e *linkv1.Event) bool {
		return e.GetMessageDelivered().GetItem() == 9 &&
			e.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED
	}) < 0 {
		t.Fatalf("the message was not steered into the owner's turn: %v", f.reports.snapshot())
	}

	// A message for a turn that does not run stays with the server.
	f.admit(t, &linkv1.Command{Id: "steer-idle", Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 6, Item: 7, Text: "Later.", SteerOnly: true,
	}}}, nil).require(t, runnerDone)
	if index(func(e *linkv1.Event) bool { return e.GetMessageDelivered().GetItem() == 7 }) >= 0 {
		t.Fatal("a message for an ended turn was reported as delivered")
	}

	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
}

func TestNativeStartRequiresPermissionMode(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for _, level := range []linkv1.PermissionLevel{0, 99} {
		request := interactiveRequest()
		request.PermissionLevel = level
		plan, err := planNative(adapterLaunch{
			Program: "/cache/claude-agent-acp", ClaudeOverride: "/cache/claude",
			Members: map[string][32]byte{"/cache/claude": {1}},
			SignIn:  &harnessSignIn{Home: home},
		}, request, home, "")
		if err != nil {
			t.Fatal(err)
		}
		plan.hook = testHookCommand
		if err := prepareClaudeNative(plan); err == nil {
			t.Fatalf("a start with level %s was prepared", level)
		}
	}
}

func TestNativePlanDescriptionUsesTerminal(t *testing.T) {
	t.Parallel()
	permission, ok := nativePermission(nativePermissionInput{Tool: "ExitPlanMode", Input: json.RawMessage(`{"plan":"untrusted text"}`)}, "")
	if !ok || permission.text != "A plan waits in the terminal." || permission.input.plan != "" {
		t.Fatalf("unexpected plan description: %+v", permission)
	}
}

func TestNativeHookTokenIsScreenedBeforeReporting(t *testing.T) {
	t.Parallel()
	filter := new(keeperFilter)
	r := &Runner{dir: shortTempDir(t), ctx: t.Context(), opts: Options{
		Filter: filter.outputFilter(), maskAntigravity: func(values ...string) { filter.add(stringBytes(values)) },
	}}
	hook, err := r.bindNativeHooks(&lead{id: "fixture"}, &nativePlan{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.hooks.listener.Close()
	defer hook.close()
	token := hook.command.Token
	if got := r.opts.Filter.Display("hook output: "+token, 100); got != "hook output: [redacted]" {
		t.Fatal("The hook token survived display screening.")
	}
	stream := r.opts.Filter.NewText()
	got := stream.Push([]byte(token[:len(token)/2])) + stream.Push([]byte(token[len(token)/2:])) + stream.Flush()
	if got != keeperRedacted {
		t.Fatal("The hook token survived stream screening.")
	}
}
