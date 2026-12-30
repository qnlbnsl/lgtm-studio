package linktest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks P1 to P6 of permissions, part 2 of stage 1, run the real server and the real
// runner against a real PostgreSQL, with the stand-in as the adapter of every agent
// (docs/specs/2026-12-01-permissions-design.md, "How the part is proven done"). The stand-in asks
// for permission in the shapes of both pinned adapters, withdraws a request, sends a form
// elicitation, offers only options of the kind allow_always, reports a mode of its own, and
// accepts or refuses a change of mode during a turn (testdata/stand-in/permissions.go).
//
// The fixture is the one of sprint 8, so a lead runs on Claude Code or on Codex. Each session
// offers every mode of its harness, so that each of the five levels has its mode.

// stageOnePermissionServer is the server name with which a call action of the stand-in becomes a
// step of the permission checks.
const stageOnePermissionServer = "stand-in-permissions"

// stageOneClaudeModes are Claude Code's five modes, one for each level.
var stageOneClaudeModes = []itemSevenOption{{"plan", "Plan"}, {"default", "Default"}, {"acceptEdits", "Accept edits"},
	{"auto", "Auto"}, {"bypassPermissions", "Bypass permissions"}}

// stageOneSessionOptions are the options of a session of the harness, without the modes named in
// drop.
func stageOneSessionOptions(harness string, drop ...string) []map[string]any {
	session := modelPolicySession()
	modes, current := stageOneClaudeModes, "auto"
	if harness == "codex" {
		modes, current = sprintEightCodexModes, "read-only"
	}
	session.modes = slices.DeleteFunc(slices.Clone(modes), func(mode itemSevenOption) bool { return slices.Contains(drop, mode.id) })
	return session.config(current, session.models[0].id, session.efforts[0].id, session.efforts)
}

type stageOnePermissionsFixture struct {
	*sprintEightFixture
	requests lgtmv1connect.RequestServiceClient
}

// newStageOnePermissionsFixture follows newSprintEightFixture with the fixture's options, and
// describes Claude Code with all five of its modes.
func newStageOnePermissionsFixture(t *testing.T, options lifecycleOptions) *stageOnePermissionsFixture {
	t.Helper()
	f := &stageOnePermissionsFixture{sprintEightFixture: &sprintEightFixture{sprintSevenFixture: newSprintSevenFixture(t, options)}}
	life := f.sprintSixFixture.lifecycleFixture
	life.mu.Lock()
	life.scenario = f.scenario
	life.mu.Unlock()
	f.requests = lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)

	describe := f.standIn("describe")
	describe.SessionID, describe.Journal = sprintSixDescribe, ""
	session := modelPolicySession()
	session.modes = append(slices.Clone(stageOneClaudeModes), sprintEightCodexModes...)
	describe.Options = session.config("auto", session.models[0].id, session.efforts[0].id, session.efforts)
	body, err := json.Marshal(describe)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
	program := "#!/bin/sh\nprintf '%s\\n' '" + sprintEightCodexVersion + "'\n"
	if os.WriteFile(filepath.Join(f.opts.Getenv("HOME"), "bin", "codex"), []byte(program), 0o700) != nil {
		t.Fatal("Could not install the Codex version probe.")
	}
	req := connect.NewRequest(&webv1.ScanRunnerHarnessesRequest{Id: f.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}
	waitFor(t, sprintSixWait, "signed-in descriptions of Codex and of Claude Code with all five modes", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := f.sprintSixFixture.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		var codex, claude bool
		for _, choice := range watch.Msg().GetAll().GetChoices() {
			description := choice.GetDescription()
			if choice.GetRunnerId() != f.id || !description.GetSignedIn() {
				continue
			}
			codex = codex || choice.GetHarness() == "codex"
			claude = claude || (choice.GetHarness() == "claude" && slices.ContainsFunc(description.GetModes(), func(mode *webv1.HarnessOption) bool {
				return mode.GetId() == "default"
			}))
		}
		return codex && claude
	})
	return f
}

// scenario writes the configuration of a start, and makes the stand-in play Codex for a Codex
// start. A plan starts from permissionConfig, which gives the session its harness's modes.
func (f *stageOnePermissionsFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	body := f.sprintSevenFixture.scenario(id, start)
	if start.GetHarness() != "codex" {
		return body
	}
	var config map[string]any
	if json.Unmarshal(body, &config) != nil {
		panic("the stand-in configuration cannot be decoded")
	}
	config["codex"] = true
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// claudeBuilders makes builders run on Claude Code, so that a worker asks in that adapter's shape
// and has its modes. The shipped Models ladder prefers Codex for a builder when both are signed in
// (docs/specs/2026-12-08-models-step-design.md).
func (f *stageOnePermissionsFixture) claudeBuilders(t *testing.T) {
	t.Helper()
	f.prepareProjectAccounts(t, false)
	saveSettingsModel(t, f.server, nil, &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_BUILDER,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_MEDIUM},
		"claude-sonnet-5-5", "medium")
}

// permissionConfig is the default configuration of a start, with every mode of its harness.
func (f *stageOnePermissionsFixture) permissionConfig(id string, start *linkv1.StartAgent) sprintSevenConfig {
	config := f.config(id)
	config.Options = stageOneSessionOptions(start.GetHarness())
	return config
}

// requestList reads one snapshot of the requests: every open one and the newest closed ones.
func stageOneRequestList(t *testing.T, client lgtmv1connect.RequestServiceClient) []*webv1.Request {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := client.WatchRequests(ctx, connect.NewRequest(&webv1.WatchRequestsRequest{}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	return watch.Msg().GetAll().GetRequests()
}

// stageOneWaitRequest waits until the watch of requests holds a request that matches.
func stageOneWaitRequest(t *testing.T, client lgtmv1connect.RequestServiceClient, what string, match func(*webv1.Request) bool) *webv1.Request {
	t.Helper()
	var found *webv1.Request
	waitFor(t, sprintSixWait, what, func() bool {
		for _, request := range stageOneRequestList(t, client) {
			if match(request) {
				found = request
				return true
			}
		}
		return false
	})
	return found
}

func (f *stageOnePermissionsFixture) waitRequest(t *testing.T, what string, match func(*webv1.Request) bool) *webv1.Request {
	t.Helper()
	return stageOneWaitRequest(t, f.requests, what, match)
}

// matching lists the requests of the snapshot that match.
func (f *stageOnePermissionsFixture) matching(t *testing.T, match func(*webv1.Request) bool) []*webv1.Request {
	t.Helper()
	return slices.DeleteFunc(stageOneRequestList(t, f.requests), func(request *webv1.Request) bool { return !match(request) })
}

// stageOneCommand matches a permission request of the agent to run the command.
func stageOneCommand(agentID, command string) func(*webv1.Request) bool {
	return func(request *webv1.Request) bool {
		return request.GetAgentId() == agentID && request.GetPermission().GetCommand() == command
	}
}

// stageOneOpen matches an open request that also matches the rest.
func stageOneOpen(match func(*webv1.Request) bool) func(*webv1.Request) bool {
	return func(request *webv1.Request) bool {
		return request.GetState() == webv1.RequestState_REQUEST_STATE_OPEN && match(request)
	}
}

// stageOneClosed matches a request that closed with the outcome and also matches the rest.
func stageOneClosed(outcome webv1.RequestOutcome, match func(*webv1.Request) bool) func(*webv1.Request) bool {
	return func(request *webv1.Request) bool {
		return request.GetState() == webv1.RequestState_REQUEST_STATE_CLOSED && request.GetOutcome() == outcome && match(request)
	}
}

// stageOneAnswer answers a request through the public interface with a fresh request key.
func stageOneAnswer(t *testing.T, client lgtmv1connect.RequestServiceClient, answer *webv1.AnswerRequestRequest) (*webv1.Request, error) {
	t.Helper()
	req := connect.NewRequest(answer)
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := client.AnswerRequest(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return reply.Msg.GetRequest(), nil
}

// decide answers a permission request with a decision, and with a rule when rule is set. It fails
// the check when the server refuses the answer.
func (f *stageOnePermissionsFixture) decide(t *testing.T, request *webv1.Request, decision webv1.RequestDecision, rule *uint32) *webv1.Request {
	t.Helper()
	answered, err := stageOneAnswer(t, f.requests, &webv1.AnswerRequestRequest{RequestId: request.GetId(),
		Answer: &webv1.AnswerRequestRequest_Decision{Decision: decision}, RuleOption: rule})
	if err != nil {
		t.Fatalf("The server refused the answer %s to the request %q (%s: %v).", decision, request.GetPermission().GetTitle(), connect.CodeOf(err), err)
	}
	return answered
}

// ruleOption returns the identifier of the request's rule choice that matches.
func stageOneRuleOption(t *testing.T, request *webv1.Request, match func(*webv1.RuleMatch) bool) *uint32 {
	t.Helper()
	for _, option := range request.GetRuleOptions() {
		if match(option.GetMatch()) {
			id := option.GetId()
			return &id
		}
	}
	t.Fatalf("The request %q offers no such rule choice among %v.", request.GetPermission().GetTitle(), request.GetRuleOptions())
	return nil
}

// setRules sets the switch of standing rules, with the default levels.
func (f *stageOnePermissionsFixture) setRules(t *testing.T, on bool) {
	t.Helper()
	req := connect.NewRequest(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
		LeadLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, WorkerLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		RulesAnswer: on}})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.requests.SetPermissionSettings(t.Context(), req); err != nil {
		t.Fatalf("The server refused the permission settings (%s).", connect.CodeOf(err))
	}
}

// setLevel sets an agent's level through the public interface.
func (f *stageOnePermissionsFixture) setLevel(t *testing.T, agentID string, level webv1.PermissionLevel) {
	t.Helper()
	req := connect.NewRequest(&webv1.SetAgentLevelRequest{AgentId: agentID, Level: level})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.sprintSixFixture.agents.SetAgentLevel(t.Context(), req); err != nil {
		t.Fatalf("The server refused the level %s (%s).", level, connect.CodeOf(err))
	}
}

// stageOneStepRecord is what one permission step of the stand-in did.
type stageOneStepRecord struct {
	Asked     bool            `json:"asked"`
	Outcome   string          `json:"outcome"`
	Option    string          `json:"option"`
	Withdrawn bool            `json:"withdrawn"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
	Ended     bool            `json:"ended"`
}

// step waits for the record of a permission step of the stand-in of a start.
func (f *stageOnePermissionsFixture) step(t *testing.T, startID, name string) stageOneStepRecord {
	t.Helper()
	f.waitMarker(t, startID, name)
	return readSprintSevenFile[stageOneStepRecord](t, f.marker(startID, name))
}

// The steps of the stand-in.

func stageOneAsk(result string, arguments map[string]any) sprintSevenAction {
	return sevenCall(sprintSevenCall{Server: stageOnePermissionServer, Tool: "ask", Arguments: arguments, Result: result})
}

func stageOneElicit(result string, arguments map[string]any) sprintSevenAction {
	return sevenCall(sprintSevenCall{Server: stageOnePermissionServer, Tool: "elicit", Arguments: arguments, Result: result})
}

// stageOneMode makes the session report its own mode, in the shape current_mode_update or
// config_option_update.
func stageOneMode(result, mode, shape string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Server: stageOnePermissionServer, Tool: "mode", Result: result,
		Arguments: map[string]any{"mode": mode, "shape": shape}})
}

func stageOneOptions(pairs ...string) []map[string]any {
	options := make([]map[string]any, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		options = append(options, map[string]any{"optionId": pairs[index], "name": pairs[index], "kind": pairs[index+1]})
	}
	return options
}

// stageOneCodexCommand asks to run a command in the session's folder in the shape of the Codex
// adapter 2.12.1: the command's tool call, then a request with its kind, its command and its
// folder, and the options allow_once, allow_for_session, accept_execpolicy_amendment, decline and
// cancel.
func stageOneCodexCommand(call, command string) map[string]any {
	input := map[string]any{"command": command, "cwd": "@cwd@"}
	return map[string]any{
		"update":    map[string]any{"toolCallId": call, "title": command, "kind": "execute", "status": "pending", "rawInput": input},
		"tool_call": map[string]any{"toolCallId": call, "kind": "execute", "status": "pending", "title": command, "rawInput": input},
		"options": stageOneOptions("allow_once", "allow_once", "allow_for_session", "allow_always",
			"accept_execpolicy_amendment", "allow_always", "decline", "reject_once", "cancel", "reject_once"),
	}
}

// stageOneClaudeCommand asks to run a command in the shape of the Claude Code adapter 0.113.0: the
// tool call with its kind, then a request without a kind or a folder, and the options allow-once,
// allow-with-updates and reject.
func stageOneClaudeCommand(call, command string) map[string]any {
	input := map[string]any{"command": command, "description": "Run the command"}
	return map[string]any{
		"update":    map[string]any{"toolCallId": call, "title": command, "kind": "execute", "status": "pending", "rawInput": input},
		"tool_call": map[string]any{"toolCallId": call, "title": command, "rawInput": input},
		"options":   stageOneOptions("allow-once", "allow_once", "allow-with-updates", "allow_always", "reject", "reject_once"),
	}
}

// stageOneClaudeAlwaysOnly is a Claude Code command whose request offers no option of the kind
// allow_once.
func stageOneClaudeAlwaysOnly(call, command string) map[string]any {
	arguments := stageOneClaudeCommand(call, command)
	arguments["options"] = stageOneOptions("allow-with-updates", "allow_always", "reject", "reject_once")
	return arguments
}

// stageOneLeavePlan asks to leave plan mode in the shape of Claude Code 0.113.0. The runner numbers
// the options from 0: exit-plan-auto, exit-plan-bypass, exit-plan-accept-edits, exit-plan-default
// and reject.
func stageOneLeavePlan(call string) map[string]any {
	input := map[string]any{"plan": "1. Build the change."}
	return map[string]any{
		"update":    map[string]any{"toolCallId": call, "title": "Ready to code?", "kind": "switch_mode", "status": "pending", "rawInput": input},
		"tool_call": map[string]any{"toolCallId": call, "title": "Ready to code?", "rawInput": input},
		"options": stageOneOptions("exit-plan-auto", "allow_always", "exit-plan-bypass", "allow_always",
			"exit-plan-accept-edits", "allow_always", "exit-plan-default", "allow_once", "reject", "reject_once"),
	}
}

// stageOneBypassChoice is the runner's number of the option exit-plan-bypass of stageOneLeavePlan.
const stageOneBypassChoice = 1

func stageOneChoice(value, description string) map[string]any {
	choice := map[string]any{"const": value, "title": value}
	if description != "" {
		choice["description"] = description
	}
	return choice
}

func stageOneOwnText(question string) map[string]any {
	mark := map[string]any{"questionId": question, "isCustomAnswer": true}
	return map[string]any{"type": "string", "title": "Other",
		"description": "Type your own answer, or add a note to the option you chose above (optional).",
		"_meta": map[string]any{"_askUserQuestionCustomAnswer": mark,
			"jetbrains": map[string]any{"air": map[string]any{"version": 1, "customAnswer": mark}}}}
}

// stageOneTwoQuestions is Claude Code's tool that asks the user two questions, as a form: one with
// several choices, and one with one choice, each with text of the owner's own.
func stageOneTwoQuestions(call string) map[string]any {
	return map[string]any{
		"update": map[string]any{"toolCallId": call, "title": "Ask the owner", "kind": "other", "status": "pending",
			"rawInput": map[string]any{"questions": 2}},
		"params": map[string]any{"mode": "form", "toolCallId": call, "message": "Please answer the following questions.",
			"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{
				"question_0": map[string]any{"type": "array", "title": "Checks", "description": "Which checks run?",
					"items": map[string]any{"anyOf": []any{stageOneChoice("Vet", ""), stageOneChoice("Race", "With -race"), stageOneChoice("Lint", "")}}},
				"question_0_custom": stageOneOwnText("question_0"),
				"question_1": map[string]any{"type": "string", "title": "Ship", "description": "Ship it now?",
					"oneOf": []any{stageOneChoice("Yes", ""), stageOneChoice("No", "Wait for review")}},
				"question_1_custom": stageOneOwnText("question_1"),
			}}},
	}
}

// stageOneURLElicitation is an elicitation of another kind, which the runner declines.
func stageOneURLElicitation(call string) map[string]any {
	return map[string]any{"params": map[string]any{"mode": "url", "toolCallId": call, "elicitationId": "stage-one-url",
		"url": "https://example.com/sign-in", "message": "Sign in"}}
}

// stageOneOpeningFolder returns the folder that opened the stand-in's session.
func stageOneOpeningFolder(t *testing.T, journal []sprintSixFrame) string {
	t.Helper()
	var params struct {
		CWD string `json:"cwd"`
	}
	if json.Unmarshal(sprintSevenOpening(t, journal).Params, &params) != nil || params.CWD == "" {
		t.Fatal("The stand-in's session was opened without a folder.")
	}
	return params.CWD
}

// stageOneModeChoices returns every value of the option mode that the runner set on the session,
// in order.
func stageOneModeChoices(t *testing.T, journal []sprintSixFrame) []string {
	t.Helper()
	var values []string
	for _, frame := range sprintSixCalls(journal, "session/set_config_option") {
		var params struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		if json.Unmarshal(frame.Params, &params) != nil {
			t.Fatal("A choice of the session is not an object.")
		}
		if params.ConfigID == "mode" {
			values = append(values, params.Value)
		}
	}
	return values
}

// stageOneThreadItem returns the first item of the thread that matches, or nil.
func stageOneThreadItem(items []*webv1.ThreadItem, match func(*webv1.ThreadItem) bool) *webv1.ThreadItem {
	return sprintSixItem(items, match)
}

// stageOneText matches an item whose text is the given one.
func stageOneText(text string) func(*webv1.ThreadItem) bool {
	return func(item *webv1.ThreadItem) bool { return item.GetText() == text }
}

// checkStageOnePermissionsStandIn proves the stand-in's permission steps, so that a paired check
// that fails names the product and not the stand-in. It needs no database.
func checkStageOnePermissionsStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	withdrawn := stageOneClaudeCommand("toolu_withdrawn", "make publish")
	withdrawn["withdraw"] = "withdraw-now"
	config := sprintSevenControlConfig([]sprintSevenAction{
		stageOneAsk("codex", stageOneCodexCommand("call-1", "go test ./src/x")),
		stageOneAsk("withdrawn", withdrawn),
		stageOneElicit("questions", stageOneTwoQuestions("toolu_ask")),
		stageOneMode("mode", "bypassPermissions", "current_mode_update"),
		sevenText("done"),
	})
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.open(t)
	id := d.prompt("goal")
	d.startReport(t)

	// The Codex command: its tool call, then the request with its folder.
	update := d.read()
	if update.Params.Update.Kind != "tool_call" || update.Params.Update.ToolCallID != "call-1" || update.Params.Update.Kind2 != "execute" {
		t.Fatalf("The command's tool call is not in the adapter's shape: %s", update.raw)
	}
	type asked struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ToolCall struct {
				ToolCallID string `json:"toolCallId"`
				Kind       string `json:"kind"`
				RawInput   struct {
					Command string `json:"command"`
					CWD     string `json:"cwd"`
				} `json:"rawInput"`
			} `json:"toolCall"`
			Options []struct {
				OptionID string `json:"optionId"`
				Kind     string `json:"kind"`
			} `json:"options"`
			Mode    string `json:"mode"`
			Message string `json:"message"`
		} `json:"params"`
	}
	readAsked := func(method string) asked {
		t.Helper()
		var request asked
		line := receive(t, d.lines, "the stand-in's request "+method)
		if json.Unmarshal(line, &request) != nil || request.Method != method {
			t.Fatalf("The stand-in did not send %s: %s", method, line)
		}
		return request
	}
	answer := func(request asked, result any) {
		d.notify(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}
	codex := readAsked("session/request_permission")
	if codex.Params.ToolCall.RawInput.Command != "go test ./src/x" || codex.Params.ToolCall.RawInput.CWD != "/fixture/checkout" ||
		codex.Params.ToolCall.Kind != "execute" || len(codex.Params.Options) != 5 || codex.Params.Options[3].OptionID != "decline" {
		t.Fatalf("The Codex request is not in the adapter's shape: %+v", codex.Params)
	}
	answer(codex, map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": "decline"}})

	// The Claude Code command names no kind, and is withdrawn once the marker exists.
	d.read()
	claude := readAsked("session/request_permission")
	if claude.Params.ToolCall.Kind != "" || claude.Params.ToolCall.RawInput.CWD != "" || claude.Params.Options[1].Kind != "allow_always" {
		t.Fatalf("The Claude Code request is not in the adapter's shape: %+v", claude.Params)
	}
	if os.WriteFile(d.marks+"withdraw-now", nil, 0o600) != nil {
		t.Fatal("Could not write the marker of the withdrawal.")
	}
	var cancel struct {
		Method string `json:"method"`
		Params struct {
			RequestID json.RawMessage `json:"requestId"`
		} `json:"params"`
	}
	if line := receive(t, d.lines, "the withdrawal"); json.Unmarshal(line, &cancel) != nil || cancel.Method != "$/cancel_request" ||
		!bytes.Equal(cancel.Params.RequestID, claude.ID) {
		t.Fatalf("The stand-in did not withdraw its request: %s", line)
	}
	answer(claude, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}})

	// The form of two questions names its tool call.
	d.read()
	form := readAsked("elicitation/create")
	if form.Params.Mode != "form" || form.Params.Message != "Please answer the following questions." {
		t.Fatalf("The form is not in the adapter's shape: %+v", form.Params)
	}
	answer(form, map[string]any{"action": "accept", "content": map[string]any{"question_0": []string{"Vet"}}})

	// The session reports a mode of its own.
	if mode := d.read(); mode.Params.Update.Kind != "current_mode_update" || !bytes.Contains(mode.raw, []byte(`"currentModeId":"bypassPermissions"`)) {
		t.Fatalf("The stand-in did not report its mode: %s", mode.raw)
	}
	d.chunk("done")
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the permission steps did not end.")
	}
	records := map[string]stageOneStepRecord{}
	for _, name := range []string{"codex", "withdrawn", "questions", "mode"} {
		records[name] = readSprintSevenFile[stageOneStepRecord](t, d.marks+name)
	}
	if records["codex"].Option != "decline" || !records["withdrawn"].Withdrawn || records["withdrawn"].Outcome != "cancelled" ||
		!bytes.Contains(records["questions"].Result, []byte(`"accept"`)) || !records["mode"].Asked {
		t.Fatalf("The records of the steps do not hold their answers: %+v", records)
	}
}
