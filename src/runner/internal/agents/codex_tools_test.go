package agents

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The frames below copy the pinned Codex adapter 2.12.1 (`dist/index.js` of the npm package):
//
//   - An MCP tool call starts as McpToolReporter.started renders it: sessionUpdate first, then
//     toolCallId, kind execute, the title mcp.<server>.<tool>, the status, rawInput
//     {server, tool, arguments}, and _meta.is_mcp_tool_call.
//   - Codex then asks for its approval. The adapter's CodexElicitationHandler turns that question
//     into session/request_permission. When one call of the server waits, the request names that
//     call's toolCallId and nothing else, carries _meta.is_mcp_tool_approval, and offers
//     allow_once and cancel. When several calls of one server wait, the request names a call of
//     its own, elicitation:<session>:<server>:<n>, with rawInput.serverName and no tool.

// codexToolStart is the tool_call update of an MCP tool call. meta false leaves out the mark.
func codexToolStart(id, server, tool string, meta bool) acpFields {
	update := fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":%q,"kind":"execute","title":%q,"status":"in_progress","rawInput":{"server":%q,"tool":%q,"arguments":{"role":"builder"}}`,
		id, "mcp."+server+"."+tool, server, tool)
	if meta {
		update += `,"_meta":{"is_mcp_tool_call":true}`
	}
	return acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession + `","update":` + update + `}}`)}
}

// codexToolEnd is the update that ends an MCP tool call.
func codexToolEnd(id string) acpFields {
	return acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession +
		`","update":{"sessionUpdate":"tool_call_update","toolCallId":"` + id + `","status":"completed","_meta":{"is_mcp_tool_call":true}}}`)}
}

// codexApproval is the permission request of an MCP tool approval. toolCall is its toolCall
// object, and approval false leaves out the request's mark.
func codexApproval(id int, toolCall string, approval bool) acpFields {
	meta := ""
	if approval {
		meta = `,"_meta":{"is_mcp_tool_approval":true}`
	}
	return acpFields{"id": id, "method": "session/request_permission", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession +
		`","toolCall":` + toolCall + meta + `,"options":[{"optionId":"allow_once","name":"Allow","kind":"allow_once"},{"optionId":"cancel","name":"Cancel","kind":"reject_once"}]}`)}
}

func codexCorrelated(id string) string {
	return `{"toolCallId":"` + id + `","kind":"execute","status":"pending"}`
}

func codexStandalone(server string) string {
	return `{"toolCallId":"elicitation:` + acpFixtureSession + `:` + server + `:1","kind":"execute","status":"pending","title":"MCP tool call approval",` +
		`"rawInput":{"serverName":"` + server + `","description":"Allow the ` + server + ` MCP server to run tool \"read_worker\"?","schema":{"type":"object","properties":{}}}}`
}

// startCodexLead starts a Codex lead on the scripted agent, with LGTM Studio's tools when tools is true.
func startCodexLead(t *testing.T, f *runnerFixture, dir string, script acpScript, tools bool) {
	t.Helper()
	f.script(t, runnerStart, script, false)
	f.mu.Lock()
	launch := f.launch[runnerStart]
	launch.Harness = codexHarness
	f.launch[runnerStart] = launch
	f.mu.Unlock()
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().Harness = codexHarness
	if tools {
		command.GetStartAgent().ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
		withTools(command.GetStartAgent())
	}
	f.admit(t, command, nil).require(t, runnerDone)
}

// codexOpen opens a Codex session in the mode of Automatic review. The answer to initialize has
// the shape of the pinned adapter's, which advertises steering under _meta when steering is true.
func codexOpen(steering bool) acpScript {
	meta := acpFields{"jetbrains": acpFields{"air": acpFields{"version": 1, "capabilities": []string{"sessionFailure"}}}}
	if steering {
		meta["steering"] = acpFields{"supported": true}
	}
	return acpScript{}.expect("initialize", nil).reply(acpFields{
		"protocolVersion": 1, "agentInfo": acpFields{"name": "@agentclientprotocol/codex-acp", "version": codexAdapterRelease},
		"agentCapabilities": acpFields{"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}}},
		"_meta":             meta,
	}).expect("session/new", nil).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": codexFixtureConfig("read-only")}).
		config("mode", "agent", codexFixtureConfig("agent"))
}

// TestCodexToolsSessionOptions covers item 1 of sprint 8, as issue 1861 changed it: a Codex start
// with tools names no MCP server in session/new. The adapter's CODEX_CONFIG holds the server lgtm,
// with the time limit of one call, because the pinned adapter passes on no limit of a session's
// server. Codex starts a tool server with an empty environment and does not expand a reference, so
// the ticket is its value. Codex gets no option of Claude Code.
func TestCodexToolsSessionOptions(t *testing.T) {
	t.Parallel()
	const ticket = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tools := &acpToolServer{Command: "/opt/lgtm-runner", Args: []string{ToolsRole, "/state/runner/tools.sock"}, Ticket: ticket}
	encode := func(s *acpSession) string {
		t.Helper()
		data, err := json.Marshal(s.sessionParams("/work"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	codex := func(tools *acpToolServer) *acpSession {
		return &acpSession{harness: codexHarness, setup: acpSessionSetup{Harness: codexHarness, Instructions: "the lead's instructions", Tools: tools}}
	}
	const prompt = `"systemPrompt":{"content":[{"text":"the lead's instructions","type":"text"}],"mode":"append"}`

	want := `{"cwd":"/work","mcpServers":[],` + prompt + `}`
	if text := encode(codex(tools)); text != want {
		t.Fatalf("a Codex start with tools opened with %s, want %s", text, want)
	}
	if text := encode(codex(nil)); text != want {
		t.Fatalf("a Codex start without tools opened with %s", text)
	}

	// The guard writes the server into the adapter's CODEX_CONFIG.
	launch := adapterLaunch{Program: "/cache/node", Harness: codexHarness, CodexOverride: "/cache/codex", Tools: tools,
		Members: map[string][32]byte{"/cache/node": {}, "/cache/codex": {}}}
	env, ok := guardEnvironment([]string{"HOME=/home/owner", "PATH=/usr/bin"}, launch)
	if !ok {
		t.Fatal("the guard refused the environment of a Codex start with tools")
	}
	var config string
	for _, value := range env {
		if rest, found := strings.CutPrefix(value, "CODEX_CONFIG="); found {
			config = rest
		}
	}
	wantConfig := `{"agents":{"enabled":false},"check_for_update_on_startup":false,"features":{"multi_agent":false,"multi_agent_v2":false,"multi_agent_v2_dynamic_tools":false},` +
		`"mcp_servers":{"lgtm":{"args":["tools","/state/runner/tools.sock"],"command":"/opt/lgtm-runner",` +
		`"env":{"LGTM_TOOLS_TICKET":"` + ticket + `"},"tool_timeout_sec":720}},"notify":[],"project_doc_max_bytes":0}`
	if config != wantConfig {
		t.Fatalf("the Codex adapter's configuration is %s, want %s", config, wantConfig)
	}
	if config := codexSessionConfig(nil); strings.Contains(config, "mcp_servers") {
		t.Fatalf("a Codex start without tools got the configuration %s", config)
	}
	// A Claude Code start keeps the reference, because Claude Code expands it.
	if text := encode(&acpSession{setup: acpSessionSetup{Tools: tools}}); strings.Contains(text, ticket) || !strings.Contains(text, "${"+toolsTicketVariable+"}") {
		t.Fatal("a Claude Code start lost the reference to the ticket, or carried its value")
	}
}

// TestCodexToolsPermission covers item 1 of sprint 8, as the permissions design of 2026-12-01
// changed it: the runner answers a Codex MCP tool approval with "allow once" only for one of the
// tools of the server lgtm that the runner gave the session, as the tool's own tool_call names it.
// A title, a tool name, or a mark of Claude Code alone never grants it. Every other request that
// the runner can describe is held for the owner and reported with RequestAsked, which names the
// thread item of the call that the turn reported. The owner's denial selects the adapter's cancel
// option. A request that the runner cannot describe is refused at once with that option.
func TestCodexToolsPermission(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	claudeMark := `{"toolCallId":"call-a","kind":"execute","status":"pending","_meta":{"claudeCode":{"mcpServer":{"name":"lgtm","source":"dynamic"}}}}`
	// What the runner does with a request: allow it at once, hold it for the owner, or refuse it.
	const (
		allow = iota
		hold
		refuse
	)
	cases := []struct {
		name   string
		frames []acpFields
		want   int
		// item says that the held request names the thread item of the case's first tool call.
		item bool
	}{
		{"a waiting call of a tool of lgtm", []acpFields{codexToolStart("call-a", "lgtm", "start_worker", true), codexApproval(101, codexCorrelated("call-a"), true)}, allow, true},
		// Without the mark, the request is an Execute request without a command, which the runner
		// cannot describe.
		{"a request without the approval mark", []acpFields{codexToolStart("call-b", "lgtm", "start_worker", true), codexApproval(102, codexCorrelated("call-b"), false)}, refuse, false},
		{"a tool that lgtm does not offer", []acpFields{codexToolStart("call-c", "lgtm", "run_shell", true), codexApproval(103, codexCorrelated("call-c"), true)}, hold, true},
		{"another server", []acpFields{codexToolStart("call-d", "owner", "start_worker", true), codexApproval(104, codexCorrelated("call-d"), true)}, hold, true},
		{"a call without the mark of an MCP tool", []acpFields{codexToolStart("call-e", "lgtm", "start_worker", false), codexApproval(105, codexCorrelated("call-e"), true)}, hold, true},
		{"a call that ended", []acpFields{codexToolStart("call-f", "lgtm", "stop_worker", true), codexToolEnd("call-f"), codexApproval(106, codexCorrelated("call-f"), true)}, hold, true},
		{"a call that the session never saw", []acpFields{codexApproval(107, codexCorrelated("call-g"), true)}, hold, false},
		{"a mark of Claude Code", []acpFields{codexApproval(108, claudeMark, true)}, hold, false},
		{"two waiting calls of tools of lgtm", []acpFields{codexToolStart("call-h", "lgtm", "list_workers", true), codexToolStart("call-i", "lgtm", "read_worker", true),
			codexApproval(109, codexStandalone("lgtm"), true)}, allow, false},
		{"two waiting calls, one a tool that lgtm does not offer", []acpFields{codexToolStart("call-j", "lgtm", "list_workers", true), codexToolStart("call-k", "lgtm", "run_shell", true),
			codexApproval(110, codexStandalone("lgtm"), true)}, hold, false},
		{"a question of another server", []acpFields{codexToolStart("call-l", "lgtm", "list_workers", true), codexApproval(111, codexStandalone("owner"), true)}, hold, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, tools := range []bool{true, false} {
				want := tc.want
				if !tools && want == allow {
					// A start without tools allows no request at once.
					want = hold
				}
				reply := "cancel"
				if want == allow {
					reply = "allow_once"
				}
				f := newRunnerFixture(t, build, 1, func(opts *Options) {
					opts.toolsSocket = shortRunnerSocket(t)
				})
				dir := f.repo(t, fmt.Sprintf("lead-%t", tools))
				script := codexOpen(true).turn(runnerGoal)
				for _, frame := range tc.frames {
					script = script.frame(frame)
				}
				script = script.permissionReply(reply).text("Codex answers.").
					reply(acpFields{"stopReason": "end_turn"}).wait("stay")
				startCodexLead(t, f, dir, script, tools)
				if want == hold {
					asked := f.waitReport(t, func(e *linkv1.Event) bool {
						return e.GetRequestAsked().GetStartId() == runnerStart
					}).GetRequestAsked()
					if asked.GetRequest() != 1 || asked.GetTurn() != 1 || asked.GetAgentId() != runnerAgent || asked.GetRunId() != runnerRun ||
						asked.GetPermission().GetAction() != linkv1.RequestAction_REQUEST_ACTION_TOOL {
						t.Fatalf("the held request was reported as %v", asked)
					}
					var item *string
					if tc.item {
						for _, row := range f.reports.snapshot() {
							if output := row.GetThreadOutput(); output.GetTool() != nil && output.GetStartId() == runnerStart {
								item = &output.ItemId
								break
							}
						}
						if item == nil {
							t.Fatal("the turn reported no revision of the tool call")
						}
					}
					if (item == nil) != (asked.ItemId == nil) || item != nil && *item != asked.GetItemId() {
						t.Fatalf("the held request names the item %q (present %t), want %v", asked.GetItemId(), asked.ItemId != nil, tc.item)
					}
					f.admit(t, &linkv1.Command{Id: fmt.Sprintf("answer-%t", tools), Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
						AgentId: runnerAgent, StartId: runnerStart, Request: asked.GetRequest(),
						Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY},
					}}}, nil).require(t, runnerDone)
				}
				f.turnEnded(t, runnerStart, 1, runnerFinished)
				for _, row := range f.reports.snapshot() {
					if want != hold && row.GetRequestAsked() != nil {
						t.Fatalf("a request that the runner answered at once was reported as %v", row.GetRequestAsked())
					}
				}
			}
		})
	}
}

// TestCodexSteering covers item 2 of sprint 8: the runner reads the steering that the pinned Codex
// adapter advertises in its answer to initialize, and steers a running Codex turn with the method
// _session/steering. A Codex adapter that does not advertise it gets the held-message rule.
func TestCodexSteering(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("a message enters the running Codex turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		startCodexLead(t, f, dir, codexOpen(true).turn(runnerGoal).mark("first-read").
			steering("Turn left.").reply(acpFields{"outcome": "injected"}).
			text("Steered answer.").promptReply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.marker(t, dir, "first-read")
		f.steer(t, 1, 2, "Turn left.").require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		rows := f.reports.snapshot()
		requireSteerOrder(t, rows, steerDelivered(2, deliverySteered), steerEnded(1))
		if steerCount(rows, steerEnded(2)) != 0 || runnerTurnText(rows, 1) != "Steered answer." {
			t.Fatal("the steered message did not stay in the running Codex turn")
		}
	})

	t.Run("a Codex adapter without steering holds the message", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		startCodexLead(t, f, dir, codexOpen(false).turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).
			turn("Held.").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.marker(t, dir, "first-read")
		held := f.steer(t, 1, 2, "Held.")
		held.pending(t)
		f.release(t, dir, "first-reply")
		held.require(t, runnerDone)
		// The scripted agent expects the held prompt next, so a steering call would end the agent.
		f.turnEnded(t, runnerStart, 2, runnerFinished)
		requireSteerOrder(t, f.reports.snapshot(), steerEnded(1), steerDelivered(2, deliveryBeganTurn), steerEnded(2))
	})
}

// TestCodexApprovesArchitectureTools reproduces the failed scan of 2026-12-18: Codex asked to
// approve each Architecture call and the runner held it for the owner, because the eight tools were
// missing from a hand-kept list. Approval now follows the start's own tool set. Codex asks about
// one call by its identifier, or about the server when several calls wait.
func TestCodexApprovesArchitectureTools(t *testing.T) {
	t.Parallel()
	offered := testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE}.names()
	var calls codexCalls
	for _, tool := range wantArchitectureTools {
		calls.observe(&toolFrame{id: tool, start: true, mcp: true, server: toolsServerName, tool: tool, status: "in_progress"})
		if !calls.approves(acpPermission{mcpApproval: true, callID: tool}, offered) {
			t.Errorf("a Codex call of %s was not approved", tool)
		}
	}
	// Eight calls wait together, and Codex asks about the server.
	several := acpPermission{mcpApproval: true, serverName: toolsServerName}
	if !calls.approves(several, offered) {
		t.Error("the waiting Architecture calls were not approved together")
	}
	// The Architecture tools are not approved for any other role, and no other role's tool is
	// approved for the Architecture agent.
	for number := range linkv1.AgentToolSet_name {
		set := linkv1.AgentToolSet(number)
		if set == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
			continue
		}
		for _, other := range []testScope{{toolSet: set}, {toolSet: set, repositoryChat: true}, {toolSet: set, importLead: true}} {
			if calls.approves(acpPermission{mcpApproval: true, callID: "architecture_submit_plan"}, other.names()) {
				t.Errorf("the set %s approved architecture_submit_plan", set)
			}
		}
	}
	for _, foreign := range []string{"start_worker", "post", "run_action", "openpencil"} {
		var one codexCalls
		one.observe(&toolFrame{id: "x", start: true, mcp: true, server: toolsServerName, tool: foreign, status: "in_progress"})
		if one.approves(acpPermission{mcpApproval: true, callID: "x"}, offered) {
			t.Errorf("the Architecture agent was approved %s", foreign)
		}
	}
	// A tool with the Architecture prefix that the set does not offer is held, alone or among
	// approved calls, and it does not make the earlier calls unapproved by their identifiers.
	calls.observe(&toolFrame{id: "unknown", start: true, mcp: true, server: toolsServerName, tool: "architecture_unknown", status: "in_progress"})
	if calls.approves(acpPermission{mcpApproval: true, callID: "unknown"}, offered) || calls.approves(several, offered) {
		t.Error("Codex approved an unknown tool with the Architecture prefix")
	}
	if !calls.approves(acpPermission{mcpApproval: true, callID: "architecture_show"}, offered) {
		t.Error("an unknown call made a known waiting call unapproved")
	}
	// Without the approval mark, or without an offered set, nothing is approved.
	if calls.approves(acpPermission{callID: "architecture_show"}, offered) || calls.approves(acpPermission{mcpApproval: true, callID: "architecture_show"}, nil) {
		t.Error("an unmarked request or a start without tools was approved")
	}
	// Another server's call with an Architecture name is not approved.
	var elsewhere codexCalls
	elsewhere.observe(&toolFrame{id: "o", start: true, mcp: true, server: "owner", tool: "architecture_overview", status: "in_progress"})
	if elsewhere.approves(acpPermission{mcpApproval: true, callID: "o"}, offered) ||
		elsewhere.approves(acpPermission{mcpApproval: true, serverName: "owner"}, offered) {
		t.Error("a call of another server was approved")
	}
}

// TestToolInventoryHasNoDrift keeps the three lists of a tool together: every tool that a set
// offers has a definition that the tool server lists, every definition is offered by some set, and
// Codex approves every offered tool of every set by its call. A new tool that misses one of them
// fails here, not in an owner's session.
func TestToolInventoryHasNoDrift(t *testing.T) {
	t.Parallel()
	defined := map[string]bool{}
	for _, definition := range toolDefinitions() {
		name, _ := definition["name"].(string)
		defined[name] = true
	}
	offered := map[string]bool{}
	for number := range linkv1.AgentToolSet_name {
		set := linkv1.AgentToolSet(number)
		for _, scope := range []testScope{{toolSet: set}, {toolSet: set, repositoryChat: true}, {toolSet: set, importLead: true}, {toolSet: set, mapTools: true}, {toolSet: set, steps: true}, {toolSet: set, explorer: true}, {toolSet: set, importWorker: true, importReviewer: true}} {
			names := scope.names()
			for _, name := range names {
				offered[name] = true
				if !defined[name] {
					t.Errorf("the set %s offers %s, which has no definition", set, name)
				}
				var calls codexCalls
				calls.observe(&toolFrame{id: "c", start: true, mcp: true, server: toolsServerName, tool: name, status: "in_progress"})
				if !calls.approves(acpPermission{mcpApproval: true, callID: "c"}, names) {
					t.Errorf("Codex does not approve %s for the set %s", name, set)
				}
			}
			if len(scope.definitions()) != len(names) {
				t.Errorf("the set %s lists %d definitions for %d names", set, len(scope.definitions()), len(names))
			}
		}
	}
	for name := range defined {
		if !offered[name] {
			t.Errorf("the definition %s is offered by no set", name)
		}
	}
}
