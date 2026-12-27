package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestToolsSessionOptions checks the session's options of item C7-1: a Claude Code start with
// tools gets the MCP server lgtm, which names the ticket by reference, and the rule that
// allows its tools. The role instructions are an addition to the system prompt. A start without
// tools gets no server. Codex gets its instructions without Claude Code's option; its tools are checked by
// TestCodexToolsSessionOptions of sprint 8.
func TestToolsSessionOptions(t *testing.T) {
	t.Parallel()
	const instructions = "the builder's instructions"
	tools := &acpToolServer{Command: "/opt/lgtm-runner", Args: []string{ToolsRole, "/state/runner/tools.sock"}}
	var params struct {
		MCPServers []struct {
			Name    string   `json:"name"`
			Type    *string  `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Env     []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"env"`
		} `json:"mcpServers"`
		Meta struct {
			SystemPrompt struct {
				Append string `json:"append"`
			} `json:"systemPrompt"`
			ClaudeCode struct {
				Options struct {
					AllowedTools    []string `json:"allowedTools"`
					StrictMcpConfig bool     `json:"strictMcpConfig"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	decode := func(s *acpSession) string {
		t.Helper()
		data, err := json.Marshal(s.sessionParams("/work"))
		if err != nil {
			t.Fatal(err)
		}
		params.MCPServers, params.Meta.SystemPrompt.Append, params.Meta.ClaudeCode.Options.AllowedTools = nil, "", nil
		if err := json.Unmarshal(data, &params); err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	decode(&acpSession{setup: acpSessionSetup{Instructions: instructions, Tools: tools}})
	if len(params.MCPServers) != 1 {
		t.Fatalf("a start with tools got %d MCP servers, want lgtm only", len(params.MCPServers))
	}
	server := params.MCPServers[0]
	if server.Name != "lgtm" || server.Type != nil || server.Command != tools.Command || !slices.Equal(server.Args, tools.Args) {
		t.Fatalf("the MCP server is %+v, want the runner's program in the role tools as a child process", server)
	}
	if len(server.Env) != 1 || server.Env[0].Name != "LGTM_TOOLS_TICKET" || server.Env[0].Value != "${"+toolsTicketVariable+"}" {
		t.Fatalf("the MCP server's environment is %+v, want the ticket by reference", server.Env)
	}
	if !slices.Equal(params.Meta.ClaudeCode.Options.AllowedTools, []string{"mcp__lgtm"}) || !params.Meta.ClaudeCode.Options.StrictMcpConfig {
		t.Fatal("the session's options do not allow the tools of lgtm alone")
	}
	if params.Meta.SystemPrompt.Append != instructions {
		t.Fatal("the instructions are not an addition to the session's system prompt")
	}

	decode(&acpSession{setup: acpSessionSetup{Instructions: instructions}})
	if len(params.MCPServers) != 0 || params.Meta.ClaudeCode.Options.AllowedTools != nil || params.Meta.SystemPrompt.Append != instructions {
		t.Fatal("a start without tools got a tool server or a rule, or lost its instructions")
	}
	// A Codex session gets the instructions as its system prompt; TestCodexStart checks their shape.
	if text := decode(&acpSession{harness: codexHarness, setup: acpSessionSetup{Harness: codexHarness, Instructions: instructions, Tools: tools}}); params.Meta.SystemPrompt.Append != "" || !strings.Contains(text, instructions) {
		t.Fatal("a Codex session lost its instructions or got Claude Code's option for them")
	}

	const ticket = "issued-ticket"
	ambient := []string{"PATH=/usr/bin", "LGTM_TOOLS_SECRET=old-secret", "LGTM_TOOLS_TICKET=old-ticket"}
	env, ok := guardEnvironment(ambient, adapterLaunch{Tools: &acpToolServer{Ticket: ticket}})
	if !ok || !slices.Contains(env, "LGTM_TOOLS_TICKET="+ticket) ||
		slices.Contains(env, "LGTM_TOOLS_TICKET=old-ticket") || slices.Contains(env, "LGTM_TOOLS_SECRET=old-secret") {
		t.Fatal("The Claude Code launch did not replace ambient credentials with its issued ticket.")
	}
}

func TestToolTicketRedemption(t *testing.T) {
	t.Parallel()
	const set = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	r, err := New(t.Context(), Options{StateDir: t.TempDir(), RunID: "run", Limit: 1, toolsSocket: shortRunnerSocket(t),
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		r.workers.Wait()
	})
	l := newLead("agent", "start", "run")
	l.toolScope = testScope{toolSet: set}.scope()
	r.mu.Lock()
	r.leads[l.id] = l
	r.mu.Unlock()
	grant := func() *acpToolServer {
		t.Helper()
		server, err := r.grantTools(l)
		if err != nil {
			t.Fatal(err)
		}
		return server
	}

	server := grant()
	socket := server.Args[1]
	if _, err := dialToolSet(t.Context(), socket, server.Ticket); err == nil {
		t.Fatal("The pending ticket authenticated as a relay secret.")
	}
	type redemption struct {
		secret string
		err    error
	}
	results := make(chan redemption, 2)
	for range 2 {
		go func() {
			secret, err := dialToolTicket(t.Context(), socket, server.Ticket)
			results <- redemption{secret, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !validToolsSecret(first.secret) || first.secret == server.Ticket ||
		second.secret != "" || !errors.Is(second.err, errToolsEnded) {
		t.Fatal("Concurrent redemption must issue one fresh relay secret.")
	}
	if got, err := dialToolSet(t.Context(), socket, first.secret); err != nil || !reflect.DeepEqual(got, testScope{toolSet: set}.scope()) {
		t.Fatalf("The redeemed secret returned tool set %v and error %v.", got, err)
	}

	expired := grant()
	if _, err := dialToolSet(t.Context(), socket, first.secret); err == nil {
		t.Fatal("A replacement grant left the previous relay secret active.")
	}
	r.mu.Lock()
	l.toolTicketUntil = time.Now()
	r.mu.Unlock()
	if _, err := dialToolTicket(t.Context(), socket, expired.Ticket); !errors.Is(err, errToolsEnded) {
		t.Fatal("An expired ticket was accepted.")
	}
	pending := grant()
	r.mu.Lock()
	r.signalEndLocked(l, reasonStopped, false)
	r.mu.Unlock()
	if _, err := dialToolTicket(t.Context(), socket, pending.Ticket); !errors.Is(err, errToolsEnded) {
		t.Fatal("A ticket issued to a stopped start was accepted.")
	}
}

// TestToolsPermission checks the approval of item C7-1: the runner answers "allow once" only
// when the adapter marks the tool as one of the server lgtm that the runner gave the session. A
// title or a tool name alone never grants it.
func TestToolsPermission(t *testing.T) {
	t.Parallel()
	const (
		marked = `"_meta":{"claudeCode":{"mcpServer":{"name":"lgtm","source":"dynamic"}}}`
		named  = `"_meta":{"claudeCode":{"toolName":"mcp__lgtm__start_worker"}},"title":"mcp__lgtm__start_worker"`
		other  = `"_meta":{"claudeCode":{"mcpServer":{"name":"lgtmx","source":"dynamic"}}}`
	)
	tools := &acpToolServer{Command: "/opt/lgtm-runner", Args: []string{ToolsRole, "/tmp/tools.sock"}}
	for _, tc := range []struct {
		name     string
		tools    *acpToolServer
		toolCall string
		want     string
	}{
		{"marked_tool_of_given_server", tools, marked, "allow"},
		{"tool_name_alone", tools, named, "deny"},
		{"other_server", tools, other, "deny"},
		{"server_not_given", nil, marked, "deny"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			answer := permissionAnswer(t, tc.tools, tc.toolCall)
			if answer != tc.want {
				t.Fatalf("the runner answered %q, want %q", answer, tc.want)
			}
		})
	}
}

// permissionAnswer sends one permission request to a session within a proven turn and returns
// the option that the runner selected.
func permissionAnswer(t *testing.T, tools *acpToolServer, toolCall string) string {
	t.Helper()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	s := &acpSession{
		process: &guardProcess{Input: inputWriter, Output: outputReader},
		writer:  make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
		id: "session-1", setup: acpSessionSetup{Tools: tools},
		pending: &acpPending{id: 1, turn: make(chan linkv1.TurnOutcome, 1), proved: true},
	}
	go s.read()
	defer func() {
		_ = outputWriter.Close()
		_ = inputReader.Close()
		<-s.drained
	}()
	reply := make(chan []byte, 1)
	go func() {
		line, _ := bufio.NewReader(inputReader).ReadBytes('\n')
		reply <- line
	}()
	frame := `{"jsonrpc":"2.0","id":9,"method":"session/request_permission","params":{"sessionId":"session-1",` +
		`"toolCall":{"toolCallId":"call-1",` + toolCall + `},"options":[` +
		`{"optionId":"always","kind":"allow_always"},{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}]}}` + "\n"
	if _, err := outputWriter.Write([]byte(frame)); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-reply:
		var answer struct {
			Result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &answer) != nil || answer.Result.Outcome.Outcome != "selected" {
			t.Fatalf("the permission request got %q", line)
		}
		return answer.Result.Outcome.OptionID
	case <-time.After(10 * time.Second):
		t.Fatal("the permission request got no answer")
		return ""
	}
}

// fakeToolCaller records the calls that reach the link and returns the given replies in order.
type fakeToolCaller struct {
	mu      sync.Mutex
	calls   []*linkv1.CallToolRequest
	replies []*linkv1.CallToolResponse
}

func (f *fakeToolCaller) CallTool(_ context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, request)
	reply := f.replies[0]
	f.replies = f.replies[1:]
	return reply, nil
}

func (f *fakeToolCaller) recorded() []*linkv1.CallToolRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// mcpHarness plays the harness's side of the tool server over its standard input and output.
type mcpHarness struct {
	t      *testing.T
	input  io.WriteCloser
	output *bufio.Reader
	next   int
}

func (h *mcpHarness) request(method string, params any) json.RawMessage {
	h.t.Helper()
	h.next++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": h.next, "method": method, "params": params})
	if _, err := h.input.Write(append(data, '\n')); err != nil {
		h.t.Fatal(err)
	}
	line, err := h.output.ReadBytes('\n')
	if err != nil {
		h.t.Fatalf("the tool server did not answer %s: %v", method, err)
	}
	var reply struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(line, &reply) != nil || reply.ID != h.next || reply.Result == nil {
		h.t.Fatalf("the tool server answered %s with %q", method, line)
	}
	return reply.Result
}

func (h *mcpHarness) call(tool string, arguments map[string]any) (text string, isError bool) {
	h.t.Helper()
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if json.Unmarshal(h.request("tools/call", map[string]any{"name": tool, "arguments": arguments}), &result) != nil || len(result.Content) != 1 {
		h.t.Fatalf("the tool %s returned no text", tool)
	}
	return result.Content[0].Text, result.IsError
}

// TestToolsRelay checks the relay of item C7-1 end to end inside the runner: the tool server of
// a start speaks MCP, relays each call over the agent supervisor's socket with the start's secret, and the
// agent supervisor sends it to the link with the agent, the start and the run of that secret. A refusal
// reaches the agent as an error. A call after the start ended never reaches the link.
func TestToolsRelay(t *testing.T) {
	t.Parallel()
	const agent, start = "agent-1", "start-1"
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{WorkerId: "worker-1", Name: "Builder 1"}}},
		{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, Sentence: "The worker is not yours."}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 4, Tools: caller,
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	l := newLead(agent, start, "run-1")
	// Since stage 1 a start lists the tools of its set; this start is a lead's.
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD}.scope()
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatalf("the start's tools were not granted: %v", err)
	}
	if len(server.Args) != 2 || server.Args[0] != ToolsRole {
		t.Fatalf("the tool server's arguments are %q", server.Args)
	}
	getenv := func(name string) string {
		if name == toolsTicketVariable {
			return server.Ticket
		}
		return ""
	}

	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	exited := make(chan int, 1)
	go func() { exited <- ToolsMain(t.Context(), server.Args[1], inputReader, outputWriter, getenv) }()
	h := &mcpHarness{t: t, input: inputWriter, output: bufio.NewReader(outputReader)}
	defer func() {
		_ = inputWriter.Close()
		go func() { _, _ = io.Copy(io.Discard, outputReader) }()
		if code := <-exited; code != 0 {
			t.Errorf("the tool server exited with %d", code)
		}
	}()

	var initialized struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(h.request("initialize", map[string]any{"protocolVersion": "2025-06-18"}), &initialized) != nil ||
		initialized.ProtocolVersion != "2025-06-18" || initialized.Capabilities.Tools == nil {
		t.Fatal("the tool server did not offer tools in its answer to initialize")
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if json.Unmarshal(h.request("tools/list", map[string]any{}), &listed) != nil {
		t.Fatal("the tool server's list could not be read")
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, wantLeadTools) {
		t.Fatalf("the tool server lists %q, want %q", names, wantLeadTools)
	}

	text, isError := h.call("start_worker", map[string]any{"role": "test_writer", "task": "write the tests",
		"harness": "claude", "model_id": "model", "permission_level": "edit_without_asking", "branch": "feature"})
	if isError || !strings.Contains(text, `"worker_id":"worker-1"`) || !strings.Contains(text, `"name":"Builder 1"`) {
		t.Fatalf("start_worker returned %q", text)
	}
	calls := caller.recorded()
	if len(calls) != 1 {
		t.Fatalf("the link received %d calls, want 1", len(calls))
	}
	first := calls[0]
	worker := first.GetStartWorker()
	if first.GetAgentId() != agent || first.GetStartId() != start || first.GetRunId() != "run-1" ||
		len(first.GetCallId()) != 36 || first.GetCallId()[14] != '7' {
		t.Fatal("the call did not name the agent, the start and the run of the secret, with a version 7 call identifier")
	}
	if worker.GetRole() != linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER || worker.GetTask() != "write the tests" ||
		worker.GetHarness() != "claude" || worker.GetModelId() != "model" || worker.EffortId != nil ||
		worker.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING || worker.GetBranch() != "feature" {
		t.Fatal("the typed request of start_worker does not hold the agent's arguments")
	}

	text, isError = h.call("read_worker", map[string]any{"worker_id": "worker-2"})
	if !isError || text != "The worker is not yours." {
		t.Fatalf("a refusal reached the agent as %q, error %t", text, isError)
	}
	if text, isError = h.call("start_worker", map[string]any{"role": "lead", "task": "x", "harness": "claude"}); !isError ||
		len(caller.recorded()) != 2 {
		t.Fatalf("an unknown role was not refused before the link: %q", text)
	}

	r.mu.Lock()
	r.signalEndLocked(l, reasonStopped, false)
	r.mu.Unlock()
	if text, isError = h.call("list_workers", nil); !isError || text != errToolsEnded.Error() || len(caller.recorded()) != 2 {
		t.Fatalf("a call after the start ended returned %q, error %t", text, isError)
	}
}
