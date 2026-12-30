package agents

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of item s1-perm-C1: the agent supervisor holds and reports permission requests. The frames
// below follow the shapes that the pinned adapters send to the agent supervisor, an AIR runner: Claude Code
// 0.113.0 and Codex 2.12.1. The section on request shapes of the permissions design records them.

// requestTestPermission reads one permission request as the session's reader reads it in a proven
// turn.
func requestTestPermission(t *testing.T, params string) acpPermission {
	t.Helper()
	frame := `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":` + params + "}\n"
	pending := &acpPending{turn: make(chan linkv1.TurnOutcome, 1), proved: true, output: &acpTurnOutput{}}
	control, err := readACPControl(t.Context(), bufio.NewReaderSize(strings.NewReader(frame), acpReaderSize), acpPermissionMethod, pending)
	if err != nil {
		t.Fatalf("the permission request could not be read: %v", err)
	}
	return control.permission
}

// requestTestSession is a session with a folder and a filter that refuses keys with "secret".
func requestTestSession(t *testing.T, harness string) (*acpSession, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = folder.Close() })
	filter := fixtureFilter()
	filter.SafeKey = func(value string) bool { return !strings.Contains(value, "secret") }
	return &acpSession{dir: folder, harness: harness, filter: filter}, dir
}

func requestTestOptions(options ...string) string {
	var parts []string
	for i := 0; i+1 < len(options); i += 2 {
		parts = append(parts, `{"optionId":"`+options[i]+`","name":"`+options[i]+` label","kind":"`+options[i+1]+`"}`)
	}
	return `[` + strings.Join(parts, ",") + `]`
}

func TestRequestShapesOfPinnedAdapters(t *testing.T) {
	t.Parallel()
	claudeOptions := requestTestOptions("allow-once", "allow_once", "allow-with-updates", "allow_always", "reject", "reject_once")
	codexCommand := requestTestOptions("allow_once", "allow_once", "allow_for_session", "allow_always",
		"accept_execpolicy_amendment", "allow_always", "decline", "reject_once", "cancel", "reject_once")
	planOptions := requestTestOptions("exit-plan-clear-auto", "allow_always", "exit-plan-auto", "allow_always",
		"exit-plan-bypass", "allow_always", "exit-plan-default", "allow_once", "reject", "reject_once")
	ask := linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	full := linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS

	type want struct {
		action      linkv1.RequestAction
		command     string
		folder      string
		host        string
		server      string
		tool        string
		files       []string
		unresolved  bool
		preview     string
		allow, deny string
		choices     []uint32
		refused     bool
	}
	for _, tc := range []struct {
		name    string
		harness string
		params  string
		call    requestCall
		level   linkv1.PermissionLevel
		want    want
	}{
		{"claude_shell_command_kind_from_its_tool_call", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_1","title":"go test ./src/x","rawInput":{"command":"go test ./src/x","description":"Run the tests"}},"options":` + claudeOptions + `}`,
			requestCall{kind: "execute"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, command: "go test ./src/x", preview: "Run the tests", allow: "allow-once", deny: "reject"}},
		{"claude_edit_of_a_new_file", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_2","title":"Write src/new.go","rawInput":{"file_path":"@dir@/src/new.go"}},"options":` + claudeOptions + `}`,
			requestCall{kind: "edit"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_EDIT, files: []string{"@dir@/src/new.go"}, allow: "allow-once", deny: "reject"}},
		{"claude_read_is_not_an_edit", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_3","title":"Read a.go","rawInput":{"file_path":"a.go"}},"options":` + claudeOptions + `}`,
			requestCall{kind: "read"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_READ, files: []string{"@dir@/a.go"}, allow: "allow-once", deny: "reject"}},
		{"claude_without_a_known_kind_is_refused", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_9","title":"Read a.go","rawInput":{"file_path":"a.go"}},"options":` + claudeOptions + `}`,
			requestCall{}, ask, want{refused: true}},
		{"claude_tool_of_a_tool_server", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_4","title":"github: create_issue","rawInput":{"title":"x"},"_meta":{"claudeCode":{"mcpServer":{"name":"github","source":"user"}}}},"options":` + claudeOptions + `}`,
			requestCall{kind: "other"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_TOOL, server: "github", tool: "create_issue", allow: "allow-once", deny: "reject"}},
		{"claude_leaving_plan_mode_within_ask", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_5","title":"Ready to code?","rawInput":{"plan":"1. Build it."}},"options":` + planOptions + `}`,
			requestCall{kind: "switch_mode"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_MODE, preview: "1. Build it.", allow: "exit-plan-default", deny: "reject", choices: []uint32{3, 4}}},
		{"claude_leaving_plan_mode_with_full_access", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_6","title":"Ready to code?","rawInput":{"plan":"1. Build it."}},"options":` + planOptions + `}`,
			requestCall{kind: "switch_mode"}, full,
			want{action: linkv1.RequestAction_REQUEST_ACTION_MODE, preview: "1. Build it.", allow: "exit-plan-default", deny: "reject", choices: []uint32{1, 2, 3, 4}}},
		{"claude_leaving_plan_mode_at_read_only_is_refused", claudeHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"toolu_7","title":"Ready to code?","rawInput":{"plan":"1."}},"options":` + planOptions + `}`,
			requestCall{kind: "switch_mode"}, linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, want{refused: true}},
		{"codex_command_with_its_folder", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"item_1","kind":"execute","status":"pending","title":"go test ./...","rawInput":{"command":"go test ./...","cwd":"/work/repo"}},"options":` + codexCommand + `}`,
			requestCall{}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, command: "go test ./...", folder: "/work/repo", allow: "allow_once", deny: "decline"}},
		{"codex_started_command_names_no_kind", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"item_2","title":"Run go vet","rawInput":{"command":"go vet ./...","cwd":"/work/repo"}},"options":` + codexCommand + `}`,
			requestCall{}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, command: "go vet ./...", folder: "/work/repo", allow: "allow_once", deny: "decline"}},
		{"codex_network_access", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"item_3","title":"https network access to example.com","rawInput":{"command":"curl https://example.com/a","cwd":"/work/repo","url":"https://example.com"},"content":[{"type":"content","content":{"type":"text","text":"https access to example.com"}}]},"options":` +
				requestTestOptions("allow_once", "allow_once", "allow_for_session", "allow_always", "decline", "reject_once", "cancel", "reject_once") + `}`,
			requestCall{kind: "execute"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_FETCH, host: "example.com", preview: "https access to example.com", allow: "allow_once", deny: "decline"}},
		{"codex_started_file_change", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"item_4","title":"Edit files","locations":[{"path":"@dir@/a.go"},{"path":"@dir@/b.go"}]},"options":` +
				requestTestOptions("allow_once", "allow_once", "allow_for_session", "allow_always", "cancel", "reject_once") + `}`,
			requestCall{kind: "edit"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_EDIT, files: []string{"@dir@/a.go", "@dir@/b.go"}, allow: "allow_once", deny: "cancel"}},
		{"codex_more_sandbox_permissions", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"item_5","name":"request_permissions","kind":"other","status":"pending","title":"Additional sandbox permissions","rawInput":{"permissions":{},"cwd":"/work/repo"}},"options":` +
				requestTestOptions("allow_permissions_turn", "allow_once", "allow_permissions_turn_strict_auto_review", "allow_once",
					"allow_permissions_session", "allow_always", "reject_permissions", "reject_once") + `}`,
			requestCall{}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX, allow: "allow_permissions_turn", deny: "reject_permissions"}},
		{"codex_tool_approval_names_its_call", codexHarness,
			`{"sessionId":"s","toolCall":{"toolCallId":"call_9","kind":"execute","status":"pending"},"_meta":{"is_mcp_tool_approval":true},"options":` +
				requestTestOptions("allow_once", "allow_once", "allow_session", "allow_always", "allow_always", "allow_always", "decline", "reject_once", "cancel", "reject_once") + `}`,
			requestCall{server: "github", tool: "create_issue"}, ask,
			want{action: linkv1.RequestAction_REQUEST_ACTION_TOOL, server: "github", tool: "create_issue", allow: "allow_once", deny: "decline"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session, dir := requestTestSession(t, tc.harness)
			if err := os.Mkdir(filepath.Join(dir, "src"), 0o700); err != nil {
				t.Fatal(err)
			}
			request := requestTestPermission(t, strings.ReplaceAll(tc.params, "@dir@", dir))
			asked, held := session.describePermission(&request, tc.call, tc.level)
			if tc.want.refused {
				if asked != nil {
					t.Fatalf("the request was reported as %s, want a refusal by the runner", asked.GetAction())
				}
				return
			}
			if asked == nil || held == nil {
				t.Fatal("the runner refused a request of a known shape")
			}
			w := tc.want
			if asked.GetAction() != w.action || asked.GetCommand() != w.command || asked.GetFolder() != w.folder ||
				asked.GetHost() != w.host || asked.GetTool().GetServer() != w.server || asked.GetTool().GetName() != w.tool ||
				asked.GetPreview() != w.preview {
				t.Fatalf("the request read as %v", asked)
			}
			var files []string
			for _, path := range w.files {
				files = append(files, strings.ReplaceAll(path, "@dir@", dir))
			}
			if strings.Join(asked.GetFiles().GetPaths(), "\n") != strings.Join(files, "\n") || asked.GetFiles().GetUnresolved() != w.unresolved {
				t.Fatalf("the request's files are %v, want %v", asked.GetFiles(), files)
			}
			if held.allow != w.allow || held.deny != w.deny {
				t.Fatalf("the request holds allow %q and deny %q, want %q and %q", held.allow, held.deny, w.allow, w.deny)
			}
			var choices []uint32
			for _, choice := range asked.GetChoices() {
				choices = append(choices, choice.GetId())
				if choice.GetAllows() && choice.GetLevel() > tc.level {
					t.Fatalf("the choice %d is above the agent's level", choice.GetId())
				}
			}
			if !slices.Equal(choices, w.choices) {
				t.Fatalf("the request offers the choices %v, want %v", choices, w.choices)
			}
		})
	}
}

func TestRequestPathsResolveThroughLinks(t *testing.T) {
	t.Parallel()
	session, dir := requestTestSession(t, claudeHarness)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if os.Symlink(outside, filepath.Join(dir, "elsewhere")) != nil || os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dead")) != nil {
		t.Fatal("could not make the links of the test")
	}
	for _, tc := range []struct {
		name, path string
		want       []string
		unresolved bool
	}{
		{"a_link_resolves_to_its_target", "elsewhere/f.go", []string{filepath.Join(outside, "f.go")}, false},
		{"a_link_to_nothing_is_unresolved", "dead/f.go", nil, true},
		{"a_path_that_holds_a_secret_is_left_out", "secret.txt", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases use the same session.
			request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"t","title":"Edit","rawInput":{"file_path":"`+tc.path+`"}},"options":`+
				requestTestOptions("allow-once", "allow_once", "reject", "reject_once")+`}`)
			asked, _ := session.describePermission(&request, requestCall{kind: "edit"}, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
			files := asked.GetFiles()
			if strings.Join(files.GetPaths(), "\n") != strings.Join(tc.want, "\n") || files.GetUnresolved() != tc.unresolved {
				t.Fatalf("the files are %v, want %v with unresolved %t", files, tc.want, tc.unresolved)
			}
		})
	}
}

// TestRequestHeldUntilAnswered holds three requests of one turn on a scripted adapter. The first is
// allowed once, the second denied once with Codex's decline, and the adapter withdraws the third.
// A fourth waits when the turn is cancelled and is answered with the outcome cancelled.
func TestRequestHeldUntilAnswered(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	codexOptions := []acpFields{
		acpPermissionOption("allow_once", "allow_once"), acpPermissionOption("allow_for_session", "allow_always"),
		acpPermissionOption("decline", "reject_once"), acpPermissionOption("cancel", "reject_once"),
	}
	request := func(id int, command string) acpFields {
		return acpFields{"id": id, "method": "session/request_permission", "params": acpFields{
			"sessionId": acpFixtureSession, "options": codexOptions,
			"toolCall": acpFields{"toolCallId": "call-" + command, "title": command,
				"rawInput": acpFields{"command": command, "cwd": "/work/repo"}},
		}}
	}
	script := acpAutoScript().turn(acpFixtureGoal).
		frame(acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": acpFields{
			"sessionUpdate": "tool_call", "toolCallId": "call-go test ./src/x", "title": "go test ./src/x", "kind": "execute", "status": "pending",
		}}}).
		frame(request(41, "go test ./src/x")).permissionReply("allow_once").mark("allowed").
		frame(request(42, "rm -rf build")).permissionReply("decline").mark("denied").
		frame(request(43, "make all")).
		frame(acpFields{"method": acpCancelRequestMethod, "params": acpFields{"requestId": 43}}).
		permissionReply("").mark("withdrawn").
		frame(request(44, "make lint")).
		expect("session/cancel", acpFields{"sessionId": acpFixtureSession}).
		permissionReply("").mark("cancelled").
		reply(acpFields{"stopReason": "cancelled"})
	f := build.start(t, script)
	session := f.autoSession(t)
	reports := make(chan *linkv1.Event, 16)
	session.requests.beginTurn(requestTurn{agent: "fixture-agent", start: "fixture-start", run: "fixture-run", number: 1,
		emit: func(_ context.Context, event *linkv1.Event) error {
			reports <- event
			return nil
		}})
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))

	next := func() *linkv1.Event {
		t.Helper()
		select {
		case event := <-reports:
			return event
		case <-time.After(5 * time.Second):
			t.Fatal("the runner reported no request")
			return nil
		}
	}
	answer := func(number uint64, decision linkv1.RequestDecision) bool {
		t.Helper()
		answered, err := session.answerRequest(f.ctx, &linkv1.AnswerRequest{AgentId: "fixture-agent", StartId: "fixture-start",
			Request: number, Answer: &linkv1.AnswerRequest_Decision{Decision: decision}})
		if err != nil {
			t.Fatalf("the answer could not be written: %v", err)
		}
		return answered
	}

	first := next().GetRequestAsked()
	permission := first.GetPermission()
	if first.GetRequest() != 1 || first.GetTurn() != 1 || first.GetAgentId() != "fixture-agent" || first.GetRunId() != "fixture-run" ||
		permission.GetAction() != linkv1.RequestAction_REQUEST_ACTION_EXECUTE ||
		permission.GetCommand() != "go test ./src/x" || permission.GetFolder() != "/work/repo" {
		t.Fatalf("the first request was reported as %v", first)
	}
	if !answer(1, linkv1.RequestDecision_REQUEST_DECISION_ALLOW) {
		t.Fatal("the runner did not take the answer to a waiting request")
	}
	f.requirePermissionReply(t, "41", "allow_once")
	f.requireMarker(t, "allowed")
	if answer(1, linkv1.RequestDecision_REQUEST_DECISION_DENY) {
		t.Fatal("the runner took a second answer to a request that no longer waits")
	}

	if second := next().GetRequestAsked(); second.GetRequest() != 2 || second.GetPermission().GetCommand() != "rm -rf build" {
		t.Fatalf("the second request was reported as %v", second)
	}
	if !answer(2, linkv1.RequestDecision_REQUEST_DECISION_DENY) {
		t.Fatal("the runner did not take the denial")
	}
	f.requirePermissionReply(t, "42", "decline")
	f.requireMarker(t, "denied")

	if third := next().GetRequestAsked(); third.GetRequest() != 3 {
		t.Fatalf("the third request was reported as %v", third)
	}
	if closed := next().GetRequestClosed(); closed.GetRequest() != 3 || closed.GetStartId() != "fixture-start" {
		t.Fatalf("the withdrawn request closed as %v", closed)
	}
	f.requirePermissionReply(t, "43", "")
	f.requireMarker(t, "withdrawn")
	if answer(3, linkv1.RequestDecision_REQUEST_DECISION_ALLOW) {
		t.Fatal("the runner took an answer to a withdrawn request")
	}

	if fourth := next().GetRequestAsked(); fourth.GetRequest() != 4 {
		t.Fatalf("the fourth request was reported as %v", fourth)
	}
	if err := session.cancel(f.ctx); err != nil {
		t.Fatal("the session did not write the cancellation")
	}
	if err := session.cancelRequests(f.ctx, 1); err != nil {
		t.Fatalf("the waiting request could not be answered at the turn's end: %v", err)
	}
	f.requirePermissionReply(t, "44", "")
	f.requireMarker(t, "cancelled")
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	if answer(4, linkv1.RequestDecision_REQUEST_DECISION_ALLOW) {
		t.Fatal("the runner took an answer after the turn ended")
	}
	if events := recorded.snapshot(); len(events) != 1 || events[0].GetThreadOutput().GetTool() == nil {
		t.Fatalf("the turn's output holds %d events, want only the tool call and no refusal note", len(events))
	}
}

// A level refusal arrives as a denial. Codex can continue only if it offered decline.
func TestCodexCommandRefusal(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name, want string
		extra      int
	}{
		{"decline after cancel", "decline", 0},
		{"decline outside the displayed list", "decline", requestOptionLimit},
		{"only cancel", "cancel", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := []acpFields{acpPermissionOption("allow_once", "allow_once"), acpPermissionOption("cancel", "reject_once")}
			for i := range tc.extra {
				options = append(options, acpPermissionOption("policy-"+string(rune('a'+i)), "allow_always"))
			}
			if tc.want == "decline" {
				options = append(options, acpPermissionOption("decline", "reject_once"))
			}
			request := acpFields{"id": 41, "method": "session/request_permission", "params": acpFields{
				"sessionId": acpFixtureSession, "options": options,
				"toolCall": acpFields{"toolCallId": "check", "title": "Check files", "kind": "execute", "rawInput": acpFields{"command": "node scripts/check-private.mjs", "cwd": "/work"}},
			}}
			stop, outcome := "cancelled", linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
			script := acpScript{}.initialize().expect("session/new", nil).
				reply(acpFields{"sessionId": acpFixtureSession, "configOptions": codexFixtureConfig("read-only")}).
				config("mode", "read-only", codexFixtureConfig("read-only")).
				turn(acpFixtureGoal).frame(request).permissionReply(tc.want)
			if tc.want == "decline" {
				stop, outcome = "end_turn", linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
				script = script.frame(runnerText("The check was refused."))
			}
			f := build.start(t, script.promptReply(acpFields{"stopReason": stop}))
			session, err := openHarnessSession(f.ctx, f.guard, f.dir, codexHarness, "")
			requireACPSession(t, session, err)
			session.filter = fixtureFilter()
			start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
			start.Harness = codexHarness
			choices, err := session.configure(f.ctx, start)
			requireACPChoices(t, choices, err, "read-only", "gpt-fixture", "medium")
			asked := make(chan *linkv1.RequestAsked, 1)
			session.requests.beginTurn(requestTurn{number: 1, emit: func(_ context.Context, e *linkv1.Event) error { asked <- e.GetRequestAsked(); return nil }})
			recorded := new(outputEventRecorder)
			end := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))
			select {
			case req := <-asked:
				ok, err := session.answerRequest(f.ctx, &linkv1.AnswerRequest{Request: req.Request, Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY}})
				if err != nil || !ok {
					t.Fatalf("Denial failed: %v", err)
				}
			case <-f.ctx.Done():
				t.Fatal("No permission request.")
			}
			f.requirePermissionReply(t, "41", tc.want)
			requireACPOutcome(t, f.ctx, end, outcome)
			if tc.want == "decline" && runnerTurnText(recorded.snapshot(), 1) != "The check was refused." {
				t.Fatal("The answer after the denial was lost.")
			}
		})
	}
}
