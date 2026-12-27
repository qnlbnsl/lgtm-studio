package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The stand-in plays the part of Claude Code that uses tool servers of the Model Context Protocol
// (MCP). The opening request names each server as ACP describes a server that runs as a child
// process: a name, a command, its arguments and its environment. Claude Code expands a reference
// such as ${NAME} in that environment from its own environment, and the stand-in does the same.

const (
	mcpProtocolVersion = "2025-06-18"
	mcpHandshakeLimit  = 20 * time.Second
	// mcpCallLimit is longer than the 30 seconds for which the client tries a call again.
	mcpCallLimit = 90 * time.Second
)

// mcpServer is one tool server of the opening request.
type mcpServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []mcpEnv `json:"env"`
}

type mcpEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// codexConfigServers returns the servers of the table mcp_servers in CODEX_CONFIG. The pinned
// Codex adapter 2.12.1 passes that configuration on as it is when a session names no server, and
// the client gives a Codex start its server lgtm in this way (issue 1861).
func codexConfigServers() []mcpServer {
	var config struct {
		Servers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcp_servers"`
	}
	if json.Unmarshal([]byte(os.Getenv("CODEX_CONFIG")), &config) != nil {
		return nil
	}
	var servers []mcpServer
	for name, entry := range config.Servers {
		server := mcpServer{Name: name, Command: entry.Command, Args: entry.Args}
		for key, value := range entry.Env {
			server.Env = append(server.Env, mcpEnv{Name: key, Value: value})
		}
		servers = append(servers, server)
	}
	slices.SortFunc(servers, func(a, b mcpServer) int { return strings.Compare(a.Name, b.Name) })
	return servers
}

// mcpLaunch is what the stand-in started for a server, as the marker file mcp-<name>.json holds
// it. A check can start the same tool process again after the start ended.
type mcpLaunch struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []string `json:"env"`
	Dir     string   `json:"dir"`
}

type mcpReply struct {
	Result json.RawMessage
	Error  json.RawMessage
}

// mcpClient speaks MCP to one tool process over its standard input and output.
type mcpClient struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	status string
	done   chan struct{}

	writeMu sync.Mutex
	mu      sync.Mutex
	next    int
	waiting map[int]chan mcpReply
}

// connectServers starts every server of the opening request once, at the first prompt.
func (s *standIn) connectServers(cwd string) {
	s.mu.Lock()
	if s.connected {
		s.mu.Unlock()
		return
	}
	s.connected = true
	servers := slices.Clone(s.servers)
	s.clients = make(map[string]*mcpClient, len(servers))
	s.mu.Unlock()
	for _, server := range servers {
		client := startMCP(server, cwd, s.cfg.Marks, s.cfg.Codex)
		s.mu.Lock()
		s.clients[server.Name] = client
		s.mu.Unlock()
	}
}

func startMCP(server mcpServer, cwd, marks string, codex bool) *mcpClient {
	client := &mcpClient{status: "failed", done: make(chan struct{}), waiting: make(map[int]chan mcpReply)}
	env := os.Environ()
	if codex {
		env = codexBaseEnvironment()
	}
	given := make([]string, 0, len(server.Env))
	for _, entry := range server.Env {
		value := entry.Name + "=" + os.Expand(entry.Value, os.Getenv)
		if codex {
			// Codex takes each value as it is.
			value = entry.Name + "=" + entry.Value
		}
		env = append(env, value)
		given = append(given, value)
	}
	if marks != "" {
		if data, err := json.Marshal(mcpLaunch{Command: server.Command, Args: server.Args, Env: given, Dir: cwd}); err == nil {
			_ = writeRecord(marks+"mcp-"+server.Name+".json", data)
		}
	}
	if server.Command == "" {
		close(client.done)
		return client
	}
	cmd := exec.Command(server.Command, server.Args...)
	cmd.Env, cmd.Dir = env, cwd
	input, err := cmd.StdinPipe()
	if err != nil {
		close(client.done)
		return client
	}
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		close(client.done)
		return client
	}
	client.cmd, client.input = cmd, input
	go client.read(output)
	reply, err := client.request("initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "stand-in", "version": "1"},
	}, mcpHandshakeLimit)
	if err != nil || reply.Error != nil {
		client.close()
		return client
	}
	if client.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}) != nil {
		client.close()
		return client
	}
	client.status = "connected"
	return client
}

// read dispatches the tool process's answers. A request of the tool process gets "method not
// found", because the stand-in offers no client feature.
func (c *mcpClient) read(output io.Reader) {
	defer close(c.done)
	reader := bufio.NewReaderSize(output, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var message struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(line, &message) == nil {
				switch {
				case message.Method != "" && message.ID != nil:
					_ = c.send(map[string]any{"jsonrpc": "2.0", "id": *message.ID,
						"error": map[string]any{"code": -32601, "message": "Method not found"}})
				case message.Method == "" && message.ID != nil:
					c.mu.Lock()
					answer, ok := c.waiting[*message.ID]
					delete(c.waiting, *message.ID)
					c.mu.Unlock()
					if ok {
						answer <- mcpReply{Result: message.Result, Error: message.Error}
					}
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *mcpClient) send(message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.input.Write(append(data, '\n'))
	return err
}

func (c *mcpClient) request(method string, params any, limit time.Duration) (mcpReply, error) {
	c.mu.Lock()
	c.next++
	id := c.next
	answer := make(chan mcpReply, 1)
	c.waiting[id] = answer
	c.mu.Unlock()
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return mcpReply{}, errors.New("The tool process did not take the request.")
	}
	select {
	case reply := <-answer:
		return reply, nil
	case <-c.done:
		return mcpReply{}, errors.New("The tool process ended before it answered.")
	case <-time.After(limit):
		return mcpReply{}, errors.New("The tool process did not answer in time.")
	}
}

// requestInTurn calls a tool and gives the call up when its turn is cancelled, as the harness does.
// The tool process then still finishes the call.
func (s *standIn) requestInTurn(current *turn, client *mcpClient, params map[string]any) (mcpReply, error) {
	type answer struct {
		reply mcpReply
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		reply, err := client.request("tools/call", params, mcpCallLimit)
		answers <- answer{reply, err}
	}()
	var got answer
	if !s.await(current, func() bool {
		select {
		case got = <-answers:
			return true
		default:
			return false
		}
	}) {
		return mcpReply{}, errors.New("The turn was cancelled before the tool answered.")
	}
	return got.reply, got.err
}

// close ends the tool process: its input closes, and it is killed when it does not exit.
func (c *mcpClient) close() {
	if c.cmd == nil {
		return
	}
	_ = c.input.Close()
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.done
	}
	_ = c.cmd.Wait()
}

func (s *standIn) closeClients() {
	s.mu.Lock()
	clients := make([]*mcpClient, 0, len(s.clients))
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	s.mu.Unlock()
	for _, client := range clients {
		client.close()
	}
}

// callTool runs one call action. It returns false when the turn ended or was cancelled.
func (s *standIn) callTool(current *turn, c call) bool {
	server := c.Server
	if server == "" {
		server = "lgtm"
	}
	arguments := c.Arguments
	if c.ArgumentsFile != "" {
		path := s.cfg.Marks + c.ArgumentsFile
		// The writer can create the marker before it finishes the JSON. Wait for
		// a complete value instead of dispatching a call with empty arguments.
		if !s.await(current, func() bool {
			data, err := os.ReadFile(path)
			if err != nil {
				return false
			}
			if c.Tool != "" {
				return json.Unmarshal(data, &arguments) == nil
			}
			// Only an unnamed call takes its tool name from the marker.
			var next call
			if json.Unmarshal(data, &next) != nil || next.Tool == "" {
				return false
			}
			c.Tool, arguments = next.Tool, next.Arguments
			return true
		}) {
			return false
		}
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	record := callRecord{Arguments: arguments}
	if c.Result != "" {
		defer func() {
			if data, err := json.Marshal(record); err == nil {
				_ = writeRecord(s.cfg.Marks+c.Result, data)
			}
		}()
	}
	s.mu.Lock()
	client := s.clients[server]
	record.Given = slices.ContainsFunc(s.servers, func(given mcpServer) bool { return given.Name == server })
	s.calls++
	id := fmt.Sprintf("toolu_stand_in_%d", s.calls)
	s.mu.Unlock()
	if client == nil {
		return true
	}
	record.Status = client.status
	if client.status != "connected" {
		return true
	}
	if s.cfg.Codex {
		return s.callCodexTool(current, c, server, client, id, arguments, &record)
	}
	name := "mcp__" + server + "__" + c.Tool
	meta := object{{"claudeCode", object{{"toolName", name}}}}
	// The pinned adapter marks a permission request for a tool of an MCP server with that server.
	permission := object{{"claudeCode", object{{"mcpServer", object{{"name", server}, {"source", "dynamic"}}}}}}
	if !s.locked(current, func(session string) error {
		return s.update(session, object{{"sessionUpdate", "tool_call"}, {"toolCallId", id}, {"title", name},
			{"kind", "other"}, {"status", "pending"}, {"rawInput", arguments}, {"_meta", meta}})
	}) {
		return false
	}
	if s.cfg.AskTools || !s.allows(server, name) {
		record.Asked = true
		answer, running := s.ask(current, id, name, arguments, permission)
		record.Permission = answer
		if answer != "allow" && answer != "allow_always" {
			if !running {
				return false
			}
			return s.locked(current, func(session string) error {
				return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", "failed"}})
			})
		}
	}
	reply, err := s.requestInTurn(current, client, map[string]any{"name": c.Tool, "arguments": arguments})
	status := "completed"
	switch {
	case err != nil:
		record.Error, _ = json.Marshal(err.Error())
		status = "failed"
	case reply.Error != nil:
		record.Error = reply.Error
		status = "failed"
	default:
		record.Result = reply.Result
		if mcpIsError(reply.Result) {
			status = "failed"
		}
	}
	return s.locked(current, func(session string) error {
		update := object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", status}}
		if text := mcpText(reply.Result); text != "" {
			update = append(update, field{"content", []object{{{"type", "content"}, {"content", object{{"type", "text"}, {"text", text}}}}}})
		}
		return s.update(session, update)
	})
}

// ask sends the client a permission request in the shape of the pinned adapter and returns the
// selected option, or cancelled. running is false when the turn ended while the stand-in waited.
func (s *standIn) ask(current *turn, id, name string, arguments map[string]any, meta object) (answer string, running bool) {
	s.mu.Lock()
	s.requests++
	key := fmt.Sprintf("%q", fmt.Sprintf("stand-in-%d", s.requests))
	reply := make(chan frame, 1)
	s.waiting[key] = reply
	session := s.session
	s.mu.Unlock()
	options := []object{
		{{"kind", "allow_always"}, {"name", "Always Allow"}, {"optionId", "allow_always"}},
		{{"kind", "allow_once"}, {"name", "Allow"}, {"optionId", "allow"}},
		{{"kind", "reject_once"}, {"name", "Reject"}, {"optionId", "reject"}},
	}
	request := object{{"jsonrpc", "2.0"}, {"id", json.RawMessage(key)}, {"method", "session/request_permission"},
		{"params", object{{"sessionId", session}, {"toolCall", object{{"toolCallId", id}, {"title", name},
			{"kind", "other"}, {"status", "pending"}, {"rawInput", arguments}, {"_meta", meta}}}, {"options", options}}}}
	if s.write(request) != nil {
		return "cancelled", false
	}
	for {
		select {
		case message := <-reply:
			var result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			}
			if message.Error != nil || json.Unmarshal(message.Result, &result) != nil || result.Outcome.Outcome != "selected" {
				return "cancelled", true
			}
			return result.Outcome.OptionID, true
		case <-time.After(5 * time.Millisecond):
			s.mu.Lock()
			ended := current.finished || current.cancelled
			s.mu.Unlock()
			if ended {
				return "cancelled", false
			}
		}
	}
}

// allows reports whether a rule of the opening request allows the tool without asking. A rule
// names one tool, every tool of a server, or every tool of a server with a wildcard.
func (s *standIn) allows(server, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := "mcp__" + server
	return slices.ContainsFunc(s.allowed, func(rule string) bool {
		return rule == name || rule == prefix || rule == prefix+"__*"
	})
}

// allowRules reads the rules that allow tools from the session's options: the option
// allowedTools, and the settings' list of allowed permissions.
func allowRules(meta json.RawMessage) []string {
	var request struct {
		ClaudeCode struct {
			Options struct {
				AllowedTools json.RawMessage `json:"allowedTools"`
				Settings     json.RawMessage `json:"settings"`
			} `json:"options"`
		} `json:"claudeCode"`
	}
	if json.Unmarshal(meta, &request) != nil {
		return nil
	}
	var rules, allowed []string
	if json.Unmarshal(request.ClaudeCode.Options.AllowedTools, &allowed) == nil {
		rules = append(rules, allowed...)
	}
	var settings struct {
		Permissions struct {
			Allow json.RawMessage `json:"allow"`
		} `json:"permissions"`
	}
	if json.Unmarshal(request.ClaudeCode.Options.Settings, &settings) == nil &&
		json.Unmarshal(settings.Permissions.Allow, &allowed) == nil {
		rules = append(rules, allowed...)
	}
	return rules
}

func mcpIsError(result json.RawMessage) bool {
	var parsed struct {
		IsError bool `json:"isError"`
	}
	return json.Unmarshal(result, &parsed) == nil && parsed.IsError
}

// mcpText joins the text blocks of an MCP result.
func mcpText(result json.RawMessage) string {
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(result, &parsed) != nil {
		return ""
	}
	var text strings.Builder
	for _, block := range parsed.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

// where is what the stand-in sees of its folder. It reads Git's files itself, because the
// adapter's environment need not hold a Git program.
type where struct {
	// Folder is the session's working directory, and Process the stand-in's own.
	Folder  string `json:"folder"`
	Process string `json:"process"`
	// GitDir is the folder of the checkout's own Git data, and CommonDir the repository's shared
	// one. They differ in a worktree.
	GitDir    string `json:"git_dir"`
	CommonDir string `json:"common_dir"`
	// Branch is the checked-out branch, empty when the head is detached. Head is its commit.
	Branch string `json:"branch"`
	Head   string `json:"head"`
	// Error says what could not be read.
	Error string `json:"error,omitempty"`
}

func gitWhere(folder string) where {
	w := where{Folder: folder}
	w.Process, _ = os.Getwd()
	dotGit := filepath.Join(folder, ".git")
	info, err := os.Lstat(dotGit)
	switch {
	case err != nil:
		w.Error = "The folder has no .git entry."
		return w
	case info.IsDir():
		w.GitDir = dotGit
	default:
		data, err := os.ReadFile(dotGit)
		path, found := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if err != nil || !found {
			w.Error = "The .git file names no Git folder."
			return w
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(folder, path)
		}
		w.GitDir = filepath.Clean(path)
	}
	w.CommonDir = w.GitDir
	if data, err := os.ReadFile(filepath.Join(w.GitDir, "commondir")); err == nil {
		path := strings.TrimSpace(string(data))
		if !filepath.IsAbs(path) {
			path = filepath.Join(w.GitDir, path)
		}
		w.CommonDir = filepath.Clean(path)
	}
	data, err := os.ReadFile(filepath.Join(w.GitDir, "HEAD"))
	if err != nil {
		w.Error = "The head could not be read."
		return w
	}
	head := strings.TrimSpace(string(data))
	ref, symbolic := strings.CutPrefix(head, "ref: ")
	if !symbolic {
		w.Head = head
		return w
	}
	w.Branch = strings.TrimPrefix(ref, "refs/heads/")
	for _, dir := range []string{w.GitDir, w.CommonDir} {
		if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ref))); err == nil {
			w.Head = strings.TrimSpace(string(data))
			return w
		}
	}
	if data, err := os.ReadFile(filepath.Join(w.CommonDir, "packed-refs")); err == nil {
		for line := range strings.Lines(string(data)) {
			commit, name, found := strings.Cut(strings.TrimSpace(line), " ")
			if found && name == ref {
				w.Head = commit
				return w
			}
		}
	}
	w.Error = "The branch has no commit."
	return w
}

// echoServerArgument makes the stand-in a small MCP tool server for its own control. It offers
// one tool, echo, whose result holds the tool's name, its arguments and the variable
// STAND_IN_SECRET of the server's environment. An argument fail that is true makes the result an
// error.
const echoServerArgument = "--mcp-echo"

func serveEcho(input io.Reader, output io.Writer) {
	reader := bufio.NewReader(input)
	reply := func(id json.RawMessage, result any) {
		data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
		if err == nil {
			_, _ = output.Write(append(data, '\n'))
		}
	}
	for {
		line, err := reader.ReadBytes('\n')
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if len(bytes.TrimSpace(line)) > 0 && json.Unmarshal(line, &message) == nil && message.ID != nil {
			switch message.Method {
			case "initialize":
				reply(message.ID, map[string]any{"protocolVersion": mcpProtocolVersion,
					"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "echo", "version": "1"}})
			case "tools/list":
				reply(message.ID, map[string]any{"tools": []map[string]any{{"name": "echo", "inputSchema": map[string]string{"type": "object"}}}})
			case "tools/call":
				text, _ := json.Marshal(map[string]any{"name": message.Params.Name, "arguments": message.Params.Arguments,
					"secret": os.Getenv("STAND_IN_SECRET")})
				reply(message.ID, map[string]any{"content": []map[string]string{{"type": "text", "text": string(text)}},
					"isError": message.Params.Arguments["fail"] == true})
			default:
				data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message.ID,
					"error": map[string]any{"code": -32601, "message": "Method not found"}})
				_, _ = output.Write(append(data, '\n'))
			}
		}
		if err != nil {
			return
		}
	}
}
