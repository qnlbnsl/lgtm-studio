package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// LGTM Studio's tools reach an agent through a small tool server of the Model Context Protocol
// (MCP). The harness starts it as a child process: the client's own program in the role tools,
// with the address of the runner's local socket as its argument. The tool server reads the
// secret of its start from its environment, speaks MCP to the harness over standard input and
// output, and relays each call to the client over the socket. The client sends the call to the
// server beside the stream.

const (
	// ToolsRole is the program's argument that runs the tool server.
	ToolsRole = "tools"
	// toolsServerName is the name of the MCP server that the runner gives a session.
	toolsServerName = "lgtm"
	// toolsSecretVariable carries the secret of a start. The adapter receives it in its
	// environment, and the list of MCP servers names it by reference, because Claude Code passes
	// that list on its command line, which any process of the same user can read. Claude Code
	// expands the reference in the tool server's environment.
	toolsSecretVariable = "LGTM_TOOLS_SECRET"
	// toolsAllowRule is the rule of Claude Code that allows every tool of the server lgtm.
	toolsAllowRule = "mcp__" + toolsServerName

	// mcpLineLimit bounds one message of the harness. A task of 32 kibibytes fits with room for
	// its escaping.
	mcpLineLimit = 1 << 20
	// mcpDefaultVersion is the protocol revision offered when the harness asks for an unknown one.
	mcpDefaultVersion = "2025-06-18"
)

// mcpVersions are the protocol revisions whose messages the tool server can answer.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// ToolsMain runs the tool server of one start until the harness closes its input or ctx ends.
// socket is the absolute path of the runner's socket. It returns the process's exit code.
func ToolsMain(ctx context.Context, socket string, input io.Reader, output io.Writer, getenv func(string) string) int {
	secret := getenv(toolsSecretVariable)
	if !validToolsSocket(socket) || !validToolsSecret(secret) {
		return 2
	}
	server := &mcpToolServer{
		output: output,
		relay: func(ctx context.Context, call *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
			return dialToolRelay(ctx, socket, secret, call)
		},
	}
	done := make(chan int, 1)
	go func() { done <- server.serve(ctx, input) }()
	select {
	case code := <-done:
		return code
	case <-ctx.Done():
		// A signal ends the process. A reader of the input cannot be interrupted.
		return 0
	}
}

// mcpToolServer answers the harness's MCP requests. Calls run side by side, so that a slow call
// does not hold up a ping.
type mcpToolServer struct {
	output io.Writer
	relay  func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)

	writeMu sync.Mutex
	calls   sync.WaitGroup
}

type mcpMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (m *mcpToolServer) serve(ctx context.Context, input io.Reader) int {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer m.calls.Wait()
	reader := bufio.NewReaderSize(input, 64<<10)
	for {
		line, err := readBoundedLine(reader, mcpLineLimit)
		if len(bytes.TrimSpace(line)) > 0 {
			m.handle(ctx, line)
		}
		if err == errLineTooLong {
			continue
		}
		if err != nil {
			return 0
		}
	}
}

func (m *mcpToolServer) handle(ctx context.Context, line []byte) {
	var message mcpMessage
	if json.Unmarshal(line, &message) != nil {
		m.write(map[string]any{"jsonrpc": "2.0", "id": nil,
			"error": map[string]any{"code": -32700, "message": "Parse error"}})
		return
	}
	if len(message.ID) == 0 || string(message.ID) == "null" {
		// A notification, such as notifications/initialized, needs no answer.
		return
	}
	switch message.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(message.Params, &params)
		version := mcpDefaultVersion
		for _, known := range mcpVersions {
			if params.ProtocolVersion == known {
				version = known
			}
		}
		m.reply(message.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]string{"name": toolsServerName, "version": "1"},
		})
	case "ping":
		m.reply(message.ID, map[string]any{})
	case "tools/list":
		m.reply(message.ID, map[string]any{"tools": toolDefinitions()})
	case "tools/call":
		m.calls.Go(func() { m.reply(message.ID, m.call(ctx, message.Params)) })
	default:
		m.write(map[string]any{"jsonrpc": "2.0", "id": message.ID,
			"error": map[string]any{"code": -32601, "message": "Method not found"}})
	}
}

// call runs one tools/call and returns its MCP result. Every failure is a result with isError,
// because the agent reads it.
func (m *mcpToolServer) call(ctx context.Context, raw json.RawMessage) map[string]any {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return toolError("The tool call could not be read.")
	}
	request, refusal := toolRequest(params.Name, params.Arguments)
	if refusal != "" {
		return toolError(refusal)
	}
	request.CallId = newToolCallID()
	response, err := m.relay(ctx, request)
	if err != nil {
		return toolError(err.Error())
	}
	return toolResult(response)
}

func (m *mcpToolServer) reply(id json.RawMessage, result any) {
	m.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (m *mcpToolServer) write(message any) {
	data, err := json.Marshal(message)
	if err != nil {
		return
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	_, _ = m.output.Write(append(data, '\n'))
}

func toolError(sentence string) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": sentence}},
		"isError": true,
	}
}

// toolResult turns the server's reply into the text that the agent reads. A refusal is an error
// with the server's sentence.
func toolResult(response *linkv1.CallToolResponse) map[string]any {
	var value any
	switch result := response.GetResult().(type) {
	case *linkv1.CallToolResponse_Refusal:
		sentence := result.Refusal.GetSentence()
		if sentence == "" {
			sentence = "LGTM Studio's server refused the call."
		}
		return toolError(sentence)
	case *linkv1.CallToolResponse_StartWorker:
		// An empty model or effort is the harness's default.
		fields := map[string]any{
			"worker_id": result.StartWorker.GetWorkerId(), "name": result.StartWorker.GetName(),
			"model_id": result.StartWorker.GetModelId(), "effort_id": result.StartWorker.GetEffortId(),
			// The harness is the one the worker starts on, which a usage limit may have changed.
			"harness": result.StartWorker.GetHarness(),
		}
		// The branch is absent for a worker in the lead's checkout.
		if result.StartWorker.Branch != nil {
			fields["branch"] = result.StartWorker.GetBranch()
		}
		value = fields
	case *linkv1.CallToolResponse_MessageWorker:
		value = map[string]any{
			"delivery": enumWord(result.MessageWorker.GetDelivery().String(), "MESSAGE_WORKER_DELIVERY_"),
			"turn":     result.MessageWorker.GetTurn(),
		}
	case *linkv1.CallToolResponse_ReadWorker:
		read := result.ReadWorker
		fields := map[string]any{
			"state":           enumWord(read.GetState().String(), "WORKER_STATE_"),
			"folder":          read.GetFolder(),
			"last_answer":     read.GetLastAnswer(),
			"last_answer_cut": read.GetLastAnswerCut(),
		}
		if read.ActiveTurn != nil {
			fields["active_turn"] = read.GetActiveTurn()
		}
		if read.Failure != nil {
			fields["failure"] = read.GetFailure()
		}
		if read.Branch != nil {
			fields["branch"] = read.GetBranch()
		}
		value = fields
	case *linkv1.CallToolResponse_StopWorker:
		value = map[string]any{"stop": "asked"}
	case *linkv1.CallToolResponse_ListWorkers:
		workers := make([]map[string]any, 0, len(result.ListWorkers.GetWorkers()))
		for _, worker := range result.ListWorkers.GetWorkers() {
			workers = append(workers, map[string]any{
				"worker_id": worker.GetWorkerId(),
				"name":      worker.GetName(),
				"role":      enumWord(worker.GetRole().String(), "WORKER_ROLE_"),
				"state":     enumWord(worker.GetState().String(), "WORKER_STATE_"),
			})
		}
		value = map[string]any{"workers": workers}
	default:
		return toolError("LGTM Studio's server returned no result.")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return toolError("LGTM Studio's server returned a result that could not be written.")
	}
	return map[string]any{"content": []map[string]string{{"type": "text", "text": string(data)}}, "isError": false}
}

// enumWord turns an enumeration's name into the word that a tool's argument uses.
func enumWord(name, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(name, prefix))
}

var workerRoles = map[string]linkv1.WorkerRole{
	"builder":     linkv1.WorkerRole_WORKER_ROLE_BUILDER,
	"test_writer": linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER,
	"reviewer":    linkv1.WorkerRole_WORKER_ROLE_REVIEWER,
}

var workerComplexities = map[string]linkv1.WorkerComplexity{
	"low":    linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
	"medium": linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
	"high":   linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH,
}

var permissionLevels = map[string]linkv1.PermissionLevel{
	"read_only":               linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
	"ask_before_every_change": linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
	"edit_without_asking":     linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
	"automatic_review":        linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
	"full_access":             linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS,
}

// toolRequest turns a tool's name and arguments into the typed request of CallTool. A refusal is
// the sentence that the agent reads. The server checks every value against its rules; the tool
// server checks only the shape.
func toolRequest(name string, raw json.RawMessage) (*linkv1.CallToolRequest, string) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	request := &linkv1.CallToolRequest{}
	var arguments struct {
		Role            *string `json:"role"`
		Task            *string `json:"task"`
		Harness         *string `json:"harness"`
		ModelID         *string `json:"model_id"`
		EffortID        *string `json:"effort_id"`
		PermissionLevel *string `json:"permission_level"`
		Complexity      *string `json:"complexity"`
		Branch          *string `json:"branch"`
		InLeadCheckout  *bool   `json:"in_lead_checkout"`
		WorkerID        *string `json:"worker_id"`
		Text            *string `json:"text"`

		// FallbackHarnesses is the only argument that is a list.
		FallbackHarnesses []string `json:"fallback_harnesses"`
	}
	if err := json.Unmarshal(raw, &arguments); err != nil {
		return nil, "The arguments must be an object whose values are text, in_lead_checkout is true or false, " +
			"and fallback_harnesses is a list of text."
	}
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	optional := func(value *string) *string {
		if value == nil || *value == "" {
			return nil
		}
		return value
	}
	switch name {
	case "start_worker":
		role, known := workerRoles[text(arguments.Role)]
		if !known {
			return nil, "The argument role must be builder, test_writer or reviewer."
		}
		start := &linkv1.StartWorkerRequest{
			Role: role, Task: text(arguments.Task), Harness: text(arguments.Harness),
			ModelId: optional(arguments.ModelID), EffortId: optional(arguments.EffortID),
			Branch: optional(arguments.Branch), InLeadCheckout: arguments.InLeadCheckout != nil && *arguments.InLeadCheckout,
			FallbackHarnesses: arguments.FallbackHarnesses,
		}
		if level := optional(arguments.PermissionLevel); level != nil {
			value, known := permissionLevels[*level]
			if !known {
				return nil, "The argument permission_level must be read_only, ask_before_every_change, " +
					"edit_without_asking, automatic_review or full_access."
			}
			start.PermissionLevel = &value
		}
		if word := optional(arguments.Complexity); word != nil {
			value, known := workerComplexities[*word]
			if !known {
				return nil, "The argument complexity must be low, medium or high."
			}
			start.Complexity = value
		}
		request.Tool = &linkv1.CallToolRequest_StartWorker{StartWorker: start}
	case "message_worker":
		request.Tool = &linkv1.CallToolRequest_MessageWorker{MessageWorker: &linkv1.MessageWorkerRequest{
			WorkerId: text(arguments.WorkerID), Text: text(arguments.Text),
		}}
	case "read_worker":
		request.Tool = &linkv1.CallToolRequest_ReadWorker{ReadWorker: &linkv1.ReadWorkerRequest{WorkerId: text(arguments.WorkerID)}}
	case "stop_worker":
		request.Tool = &linkv1.CallToolRequest_StopWorker{StopWorker: &linkv1.StopWorkerRequest{WorkerId: text(arguments.WorkerID)}}
	case "list_workers":
		request.Tool = &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}}
	default:
		return nil, fmt.Sprintf("The tool %q does not exist.", strings.ToValidUTF8(truncateUTF8(name, 128), ""))
	}
	for _, value := range []*string{arguments.Task, arguments.Harness, arguments.ModelID, arguments.EffortID,
		arguments.Branch, arguments.WorkerID, arguments.Text} {
		if value != nil && strings.ContainsRune(*value, 0) {
			return nil, "An argument holds a zero byte."
		}
	}
	for _, value := range arguments.FallbackHarnesses {
		if strings.ContainsRune(value, 0) {
			return nil, "An argument holds a zero byte."
		}
	}
	return request, ""
}

func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// toolDefinitions lists the five tools with the schemas of their arguments.
func toolDefinitions() []map[string]any {
	str := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	worker := map[string]any{"worker_id": str("The identifier of one of your workers.")}
	object := func(description string, properties map[string]any, required ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			schema["required"] = required
		}
		return map[string]any{"description": description, "inputSchema": schema}
	}
	tools := []struct {
		name   string
		schema map[string]any
	}{
		{"start_worker", object("Start a worker on your machine, in a worktree of your repository on a branch of its own, "+
			"or in your checkout beside you. Returns its identifier, its name, the branch of its worktree, and the harness, "+
			"model and effort it starts with; an empty model_id or effort_id is the harness's default.", map[string]any{
			"role":    map[string]any{"type": "string", "enum": []string{"builder", "test_writer", "reviewer"}, "description": "The worker's role."},
			"task":    map[string]any{"type": "string", "maxLength": 32768, "description": "The worker's task. It is the worker's first message."},
			"harness": map[string]any{"type": "string", "description": "The harness, claude or codex. It may differ from your own."},
			"fallback_harnesses": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 8,
				"description": "The harnesses to try in order when every choice of harness is close to a usage limit. " +
					"Absent for harness only. Not with model_id or effort_id."},
			"complexity": map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}, "description": "How demanding the task is: " +
				"low for a small, mechanical task, medium for an ordinary one, high for design, a subtle fault or a hard review. " +
				"LGTM Studio chooses the model and effort from it. Absent for medium."},
			"model_id":  str("The model. Absent for LGTM Studio's choice by complexity."),
			"effort_id": str("The effort. Absent for LGTM Studio's choice by complexity."),
			"permission_level": map[string]any{"type": "string", "enum": []string{"read_only", "ask_before_every_change",
				"edit_without_asking", "automatic_review", "full_access"}, "description": "At most your own level. Absent for automatic_review, or your level when that is narrower."},
			"branch": str("The branch of the worker's worktree. Absent for a branch that LGTM Studio chooses."),
			"in_lead_checkout": map[string]any{"type": "boolean", "description": "True for a worker that works in your checkout " +
				"beside you and makes no worktree. Not with branch."},
		}, "role", "task", "harness")},
		{"message_worker", object("Send a message to one of your workers. It steers a running turn or begins a turn.", map[string]any{
			"worker_id": worker["worker_id"],
			"text":      map[string]any{"type": "string", "maxLength": 32768, "description": "The message."},
		}, "worker_id", "text")},
		{"read_worker", object("Read a worker's state, its active turn, its failure, its branch and folder, and its last answer.", worker, "worker_id")},
		{"stop_worker", object("Ask one of your workers to stop.", worker, "worker_id")},
		{"list_workers", object("List your workers with their identifier, name, role and state.", map[string]any{})},
	}
	list := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		definition := map[string]any{"name": tool.name}
		for key, value := range tool.schema {
			definition[key] = value
		}
		list = append(list, definition)
	}
	return list
}

var errLineTooLong = fmt.Errorf("runner: a line is longer than its limit")

// readBoundedLine reads one line without its ending. A longer line is dropped whole and reported
// with errLineTooLong.
func readBoundedLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit+1 {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			if err == nil {
				err = errLineTooLong
			}
			return nil, err
		}
		return bytes.TrimRight(line, "\r\n"), err
	}
}

// readToolMark reads the MCP server that the adapter marks a tool with in a permission request:
// `toolCall._meta.claudeCode.mcpServer.name`. The pinned adapter 0.113.0 sends this mark for a
// tool of an MCP server. A title or a tool name never sets it.
func (p *acpPermission) readToolMark(d *acpDecoder) error {
	return acpReadFields(d, 3, func(key string) (bool, error) {
		if key != "claudeCode" {
			return false, nil
		}
		return true, acpReadFields(d, 4, func(key string) (bool, error) {
			if key != "mcpServer" {
				return false, nil
			}
			return true, acpReadFields(d, 5, func(key string) (bool, error) {
				if key != "name" {
					return false, nil
				}
				if next, err := d.peek(); err != nil || next != '"' {
					return false, err
				}
				name, err := d.boundedString(64, false)
				p.server = name
				return true, err
			})
		})
	})
}

// allowsTool says whether the runner answers a permission request with "allow once": the
// runner gave this session the server lgtm itself, and the adapter marks the tool as one of that
// server. Claude Code marks the tool in the request. On Codex the request names a call of the
// turn, which codexCalls remembers with its server and tool. Every other request is refused.
func (s *acpSession) allowsTool(pending *acpPending, request acpPermission) bool {
	if s.setup.Tools == nil || request.allow == "" {
		return false
	}
	if s.harness != codexHarness {
		return request.server == toolsServerName
	}
	return pending != nil && pending.output != nil && pending.output.sink.calls.approves(request)
}
