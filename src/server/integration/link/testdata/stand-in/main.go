// Command stand-in plays a harness behind the Agent Client Protocol (ACP) for the paired checks.
//
// The scripted agent of the client plays one fixed sequence of frames. The stand-in instead
// behaves like an adapter: it answers each request when it arrives, runs one turn at a time, takes
// a steering message into the running turn, resumes or loads a saved session, and reports tool
// calls with long output. From sprint 7 it also starts the tool servers of the Model Context
// Protocol (MCP) that the opening request names, asks the client's permission for a tool as Claude
// Code does, calls LGTM Studio's tools, reports the Git worktree it runs in, and stalls. From
// sprint 8 it can play the pinned Codex adapter 2.12.1 instead (see codex.go). From sprint 9 it
// writes a file in its folder, as an agent's edit does, and it can outlive the end of its input. From
// sprint 10 it writes down the environment that its agent would inherit. Its single
// argument is a JSON file that describes one start. Every frame it receives is appended to a
// journal file, so a check can read what the harness was asked. Its reply to each prompt is
// appended too, marked as sent, before the reply leaves.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// config describes one start of the stand-in.
type config struct {
	// Version is the adapter version in the answer to initialize.
	Version string `json:"version"`
	// Journal is the file to which every received frame is appended as one line.
	Journal string `json:"journal"`
	// Marks is the prefix of the marker files that the turn actions write and wait for.
	Marks string `json:"marks"`
	// SignedOut makes the stand-in report that its harness is signed out.
	SignedOut bool `json:"signed_out"`
	// Steering advertises the steering method.
	Steering bool `json:"steering"`
	// AskTools asks the client's permission before every MCP tool call, as Claude Code does in
	// its plan mode. Without it the stand-in asks only when the opening request's options carry
	// no rule that allows the tool.
	AskTools bool `json:"ask_tools"`
	// Codex plays the pinned Codex adapter 2.12.1: it starts a tool server as Codex 0.172.0 does,
	// and reports a call of an MCP tool and asks to approve it in the adapter's frames.
	Codex bool `json:"codex"`
	// Resume advertises session/resume, and Load advertises session/load.
	Resume bool `json:"resume"`
	Load   bool `json:"load"`
	// SessionID is the session that session/new opens.
	SessionID string `json:"session_id"`
	// Sessions are the saved sessions that session/resume and session/load find.
	Sessions []string `json:"sessions"`
	// Replay is the saved conversation that session/load sends before it answers.
	Replay []string `json:"replay"`
	// Options are the session's configuration options in the shape of ACP.
	Options []map[string]any `json:"options"`
	// Turns holds the actions of each prompt in order. An unscripted prompt echoes its text
	// unless the prompt ends because the account has no usage left.
	Turns [][]action   `json:"turns"`
	Usage *promptUsage `json:"usage"`
}

// action is one step of a turn. Exactly one field is set.
type action struct {
	// Text writes an answer chunk.
	Text string `json:"text,omitempty"`
	// Mark writes the marker file Marks+Mark.
	Mark string `json:"mark,omitempty"`
	// Wait waits for the marker file Marks+Wait.
	Wait string `json:"wait,omitempty"`
	// Steered waits until this many messages entered the running turn.
	Steered int `json:"steered,omitempty"`
	// Echo writes Echo followed by each steered message not echoed yet, one chunk each.
	Echo string `json:"echo,omitempty"`
	// EndOnSteer keeps the turn running until a steering request arrives. The turn then ends
	// before the request is answered, and the request is answered that a prompt is required.
	EndOnSteer bool `json:"end_on_steer,omitempty"`
	// Tool reports one tool call and its result.
	Tool *tool `json:"tool,omitempty"`
	// Tools reports this many small completed tool calls.
	Tools int `json:"tools,omitempty"`
	// Exit ends the process with this status.
	Exit *int `json:"exit,omitempty"`
	// Call calls one tool of an MCP server that the opening request named.
	Call *call `json:"call,omitempty"`
	// Where writes the marker file Marks+Where with the folder and the Git branch and commit that
	// the stand-in sees, as JSON.
	Where string `json:"where,omitempty"`
	// Stall keeps the turn running and writes nothing until the turn is cancelled or the input
	// closes.
	Stall bool `json:"stall,omitempty"`
	// Report sends the turn's start report at this step, naming the folder that the opening
	// request named. A turn with this action sends no start report when its prompt arrives, so a
	// check can change the folder between the prompt and the report.
	Report bool `json:"report,omitempty"`
	// Write writes one file inside the session's folder, as an edit of the agent does.
	Write *writeFile `json:"write,omitempty"`
	// Linger keeps the process running after its input closes, for at most lingerLimit, as an
	// agent does that does not notice the end of its client. Only a signal ends it sooner.
	Linger bool `json:"linger,omitempty"`
	// Environment writes the marker file Marks+Environment with the stand-in's environment, as a
	// JSON list of NAME=value entries in order. An agent's commands inherit this environment.
	Environment string `json:"environment,omitempty"`
	// Follow takes the turn's actions from the marker files Marks+Follow+"-1", "-2" and so on, each
	// when it appears, until one holds End. The numbers continue in the next turn. A person or a
	// program can then decide each action after the result of the one before it.
	Follow string `json:"follow,omitempty"`
	// End ends the turn that follows marker files.
	End bool `json:"end,omitempty"`
	// Isolation tries what an agent's commands would try inside its sandbox, and writes down each
	// outcome (stage 2, part 12; see isolation.go).
	Isolation *isolationStep `json:"isolation,omitempty"`
}

// lingerLimit bounds how long a lingering stand-in outlives its input, so that a check that
// fails to end it leaves no process behind for long.
const lingerLimit = 2 * time.Minute

// writeFile is one file that an agent writes. Path is relative to the session's folder and may
// not leave it.
type writeFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// call is one call of an MCP tool.
type call struct {
	// Server is the name of the MCP server, lgtm by default.
	Server string `json:"server,omitempty"`
	// Tool is the tool's name on its server, such as start_worker.
	Tool string `json:"tool"`
	// Arguments are the tool's arguments. ArgumentsFile instead names a marker file that holds
	// them. The call waits for complete JSON so a check can supply values it learns later.
	// When Tool is empty, the file supplies both tool and arguments.
	Arguments     map[string]any `json:"arguments,omitempty"`
	ArgumentsFile string         `json:"arguments_file,omitempty"`
	// Result names a marker file to which the call's record is written as JSON.
	Result string `json:"result,omitempty"`
}

// callRecord is what a call did, as the Result file holds it.
type callRecord struct {
	// Given is true when the opening request named the server.
	Given bool `json:"given"`
	// Status is connected or failed: whether the server answered its MCP handshake.
	Status string `json:"status,omitempty"`
	// Asked is true when the stand-in asked the client's permission. Permission is the option
	// that the client selected, or cancelled.
	Asked      bool   `json:"asked"`
	Permission string `json:"permission,omitempty"`
	// Arguments are the arguments that were sent.
	Arguments map[string]any `json:"arguments,omitempty"`
	// Result is the MCP result of tools/call. Error is the JSON-RPC error, or the stand-in's
	// sentence when no answer came.
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// tool is one tool call in the shape of the pinned adapter for a client without a terminal.
type tool struct {
	Name  string `json:"name,omitempty"`
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Command is the command line of an execute call. Path is the place of any other call.
	Command string `json:"command,omitempty"`
	Path    string `json:"path,omitempty"`
	// Output is the result. OutputFile names a file that holds a longer result.
	Output     string `json:"output,omitempty"`
	OutputFile string `json:"output_file,omitempty"`
	// Status is the final status, completed by default.
	Status string `json:"status,omitempty"`
}

type frame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// turn is the state of the running turn. The stand-in's mutex guards it.
type turn struct {
	id        json.RawMessage
	actions   []action
	steered   []string
	echoed    int
	endOnStep bool
	cancelled bool
	finished  bool
	changed   chan struct{}
}

type standIn struct {
	cfg     config
	journal *os.File

	writeMu sync.Mutex
	out     io.Writer

	mu       sync.Mutex
	current  *turn
	session  string
	cwd      string
	reports  bool
	prompts  int
	turns    chan *turn
	finished sync.WaitGroup
	// linger keeps the process running after its input closes.
	linger bool

	// servers are the MCP servers of the opening request, and allowed holds its rules that allow
	// tools without asking.
	servers []mcpServer
	allowed []string
	// clients are the MCP servers by name, connected at the first prompt.
	clients   map[string]*mcpClient
	connected bool
	// requests counts the stand-in's own requests to the client, and waiting holds their answers.
	requests int
	calls    int
	// follows counts the actions taken from marker files. Only the running turn uses it.
	follows int
	waiting map[string]chan frame
}

func main() {
	if nativeMain(os.Args) { // The companion of Claude Code in the interactive run mode (native.go).
		return
	}
	if usageMain(os.Args) { // The roles of the checks of account usage (usage.go).
		return
	}
	if isolationMain(os.Args) { // The background process of the checks of isolation (isolation.go).
		return
	}
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Use stand-in with one configuration file.")
		os.Exit(2)
	}
	if os.Args[1] == echoServerArgument {
		// The control of the stand-in uses the stand-in itself as a small tool server.
		serveEcho(os.Stdin, os.Stdout)
		return
	}
	if os.Args[1] == "login" {
		if err := cursorLogin(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(os.Args[1], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, input io.Reader, output io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return errors.New("Could not read the configuration.")
	}
	var cfg config
	if json.Unmarshal(data, &cfg) != nil {
		return errors.New("The configuration is not valid JSON.")
	}
	signInStart(path, &cfg) // The checks of sign-ins held by the server (signins.go).
	if err := cursorSignInStart(data, &cfg); err != nil {
		return err
	}
	// The checks of guardrail files (agentfiles.go).
	agentFilesStart(path, &cfg)
	s := &standIn{cfg: cfg, out: output, turns: make(chan *turn, 64)}
	if cfg.Journal != "" {
		s.journal, err = os.OpenFile(cfg.Journal, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return errors.New("Could not open the journal.")
		}
		defer s.journal.Close()
	}
	s.waiting = make(map[string]chan frame)
	s.finished.Add(1)
	go s.playTurns()

	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if handleErr := s.handle(line); handleErr != nil {
				return handleErr
			}
		}
		if err != nil {
			s.mu.Lock()
			linger := s.linger
			s.mu.Unlock()
			if linger {
				time.Sleep(lingerLimit)
			}
			// The client closed the input. The running turn is abandoned.
			close(s.turns)
			s.mu.Lock()
			if s.current != nil {
				s.current.cancelled = true
				s.notify(s.current)
			}
			s.mu.Unlock()
			s.finished.Wait()
			s.closeClients()
			return nil
		}
	}
}

func (s *standIn) record(line []byte) {
	if s.journal == nil {
		return
	}
	entry := append(bytes.TrimSpace(slices.Clone(line)), '\n')
	_, _ = s.journal.Write(entry)
}

func (s *standIn) handle(line []byte) error {
	s.record(line)
	var message frame
	if json.Unmarshal(line, &message) != nil {
		return errors.New("The input is not a valid protocol frame.")
	}
	if message.Method == "" {
		// A response to a request of the stand-in, such as a permission request.
		s.mu.Lock()
		answer, ok := s.waiting[string(message.ID)]
		delete(s.waiting, string(message.ID))
		s.mu.Unlock()
		if ok {
			answer <- message
		}
		return nil
	}
	switch message.Method {
	case "initialize":
		return s.initialize(message.ID)
	case "session/new":
		return s.open(message, true)
	case "session/resume":
		if !s.cfg.Resume {
			return s.fail(message.ID, -32601, "Method not found")
		}
		return s.open(message, false)
	case "session/load":
		if !s.cfg.Load {
			return s.fail(message.ID, -32601, "Method not found")
		}
		return s.open(message, false)
	case "session/set_config_option":
		if s.refusedOption(message) { // The checks of the extras of a conversation (extras.go).
			return s.fail(message.ID, -32602, "Invalid params")
		}
		return s.setOption(message)
	case "session/prompt":
		return s.prompt(message)
	case "_session/steering":
		if !s.cfg.Steering {
			return s.fail(message.ID, -32601, "Method not found")
		}
		if s.holdSteer(message) {
			return nil
		}
		return s.steer(message)
	case "session/cancel":
		s.mu.Lock()
		if s.current != nil && !s.current.finished {
			s.current.cancelled = true
			s.notify(s.current)
		}
		s.mu.Unlock()
		return nil
	}
	if len(message.ID) > 0 {
		return s.fail(message.ID, -32601, "Method not found")
	}
	return nil
}

func (s *standIn) initialize(id json.RawMessage) error {
	capabilities := map[string]any{"loadSession": s.cfg.Load}
	if s.cfg.Resume {
		capabilities["sessionCapabilities"] = map[string]any{"resume": map[string]any{}}
	}
	result := map[string]any{
		"protocolVersion":   1,
		"agentInfo":         map[string]string{"name": "stand-in", "version": s.cfg.Version},
		"agentCapabilities": capabilities,
	}
	if s.cfg.Steering {
		result["_meta"] = map[string]any{"steering": map[string]bool{"supported": true}}
	}
	if err := s.reply(id, result); err != nil {
		return err
	}
	if s.cfg.SignedOut {
		return s.write(map[string]any{"jsonrpc": "2.0", "method": "auth/status_update",
			"params": map[string]string{"state": "unauthenticated"}})
	}
	return nil
}

// open answers session/new, session/resume and session/load.
func (s *standIn) open(message frame, fresh bool) error {
	var params struct {
		SessionID  string          `json:"sessionId"`
		CWD        string          `json:"cwd"`
		Meta       json.RawMessage `json:"_meta"`
		MCPServers []mcpServer     `json:"mcpServers"`
	}
	_ = json.Unmarshal(message.Params, &params)
	selectSignInProject(params.CWD)
	session := s.cfg.SessionID
	if !fresh {
		if !slices.Contains(s.cfg.Sessions, params.SessionID) && !signInSessionSaved(params.SessionID) {
			return s.write(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{
				"code": -32002, "message": "Resource not found", "data": map[string]string{"sessionId": params.SessionID},
			}})
		}
		session = params.SessionID
	}
	s.mu.Lock()
	s.session, s.cwd, s.reports = session, params.CWD, asksForStartReport(params.Meta)
	signInRecord(session, message.Method, "")
	if len(params.MCPServers) == 0 {
		params.MCPServers = codexConfigServers()
	}
	s.servers, s.allowed = params.MCPServers, allowRules(params.Meta)
	if len(s.servers) == 0 && os.Getenv("CURSOR_CONFIG_DIR") != "" {
		s.servers, s.allowed = cursorToolConfig()
	}
	s.mu.Unlock()
	agentFilesOpen(message) // The checks of guardrail files (agentfiles.go).
	if message.Method == "session/load" {
		// A load replays the saved conversation before it answers.
		for _, text := range s.cfg.Replay {
			if err := s.chunk(session, text); err != nil {
				return err
			}
		}
	}
	result := map[string]any{"configOptions": s.options()}
	if fresh {
		result["sessionId"] = session
	}
	return s.reply(message.ID, result)
}

// options encodes the current options while the mutex keeps them still.
func (s *standIn) options() json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Options == nil {
		return json.RawMessage("[]")
	}
	data, err := json.Marshal(s.cfg.Options)
	if err != nil {
		return json.RawMessage("[]")
	}
	return data
}

func (s *standIn) setOption(message frame) error {
	var params struct {
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
	}
	_ = json.Unmarshal(message.Params, &params)
	s.mu.Lock()
	found := false
	for _, option := range s.cfg.Options {
		if option["id"] != params.ConfigID {
			continue
		}
		values, _ := option["options"].([]any)
		for _, value := range values {
			if entry, ok := value.(map[string]any); ok && entry["value"] == params.Value {
				option["currentValue"] = params.Value
				found = true
			}
		}
	}
	s.mu.Unlock()
	if !found {
		return s.fail(message.ID, -32602, "Invalid params")
	}
	return s.reply(message.ID, map[string]any{"configOptions": s.options()})
}

func (s *standIn) prompt(message frame) error {
	var params struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	_ = json.Unmarshal(message.Params, &params)
	var text strings.Builder
	for _, block := range params.Prompt {
		text.WriteString(block.Text)
	}
	s.mu.Lock()
	if params.SessionID == "" || params.SessionID != s.session {
		// Both pinned adapters refuse a prompt for a session that this process has not opened.
		s.mu.Unlock()
		return s.write(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{
			"code": -32002, "message": "Resource not found", "data": map[string]string{"sessionId": params.SessionID},
		}})
	}
	signInRecord(params.SessionID, "prompt", text.String())
	index := s.prompts
	s.prompts++
	reports, cwd := s.reports, s.cwd
	s.mu.Unlock()
	// Claude Code connects its MCP servers when its session begins, and its start report lists them.
	s.connectServers(cwd)
	actions := []action{{Text: "answer: " + text.String()}}
	if index < len(s.cfg.Turns) {
		actions = s.cfg.Turns[index]
	} else if s.cfg.Usage.exhausted(index) {
		actions = nil
	} else if text.String() == compactCommand { // The harness's own compaction (extras.go).
		actions = compactActions()
	}
	if slices.ContainsFunc(actions, func(step action) bool { return step.Report }) {
		reports = false
	}
	if reports {
		if err := s.startReport(params.SessionID, cwd); err != nil {
			return err
		}
	}
	s.turns <- &turn{id: message.ID, actions: actions, changed: make(chan struct{})}
	return nil
}

func (s *standIn) steer(message frame) error {
	var params struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
		Meta struct {
			Steering struct {
				IdleBehavior string `json:"idleBehavior"`
			} `json:"steering"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(message.Params, &params)
	var text strings.Builder
	for _, block := range params.Prompt {
		text.WriteString(block.Text)
	}
	required := map[string]string{"outcome": "promptRequired", "reason": "noRunningTurn"}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.current
	switch {
	case current != nil && !current.finished && !current.cancelled && current.endOnStep:
		// The turn ends at this moment, before the message could join it.
		if err := s.finish(current, "end_turn"); err != nil {
			return err
		}
		return s.reply(message.ID, required)
	case current != nil && !current.finished && !current.cancelled:
		current.steered = append(current.steered, text.String())
		s.notify(current)
		return s.reply(message.ID, map[string]string{"outcome": "injected"})
	case params.Meta.Steering.IdleBehavior == "promptRequired":
		return s.reply(message.ID, required)
	default:
		// The pinned adapter would start a detached turn here. The runner must opt into the
		// answer that a prompt is required, so the stand-in refuses instead.
		return s.fail(message.ID, -32602, "The stand-in requires idleBehavior promptRequired.")
	}
}

// playTurns runs the turns one after another, in the order of their prompts.
func (s *standIn) playTurns() {
	defer s.finished.Done()
	for current := range s.turns {
		s.mu.Lock()
		s.current = current
		s.mu.Unlock()
		reason := s.play(current)
		s.mu.Lock()
		if !current.finished {
			_ = s.finish(current, reason)
		}
		s.current = nil
		s.mu.Unlock()
	}
}

// play runs the actions of one turn and returns its stop reason.
func (s *standIn) play(current *turn) string {
	for _, step := range current.actions {
		if !s.step(current, step) {
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current.cancelled {
		return "cancelled"
	}
	return "end_turn"
}

// writeRecord puts a whole record in place at once, because a test reads it as soon as the file exists.
func writeRecord(path string, data []byte) error {
	if err := os.WriteFile(path+".next", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".next", path)
}

// step runs one action. It returns false when the turn ended or was cancelled.
func (s *standIn) step(current *turn, step action) bool {
	switch {
	case step.Text != "":
		return s.locked(current, func(session string) error { return s.chunk(session, step.Text) })
	case step.Mark != "":
		_ = os.WriteFile(s.cfg.Marks+step.Mark, nil, 0o600)
	case step.Wait != "":
		return s.await(current, func() bool {
			_, err := os.Stat(s.cfg.Marks + step.Wait)
			return err == nil
		})
	case step.Steered > 0:
		return s.await(current, func() bool { return len(current.steered) >= step.Steered })
	case step.Echo != "":
		return s.locked(current, func(session string) error {
			for ; current.echoed < len(current.steered); current.echoed++ {
				if err := s.chunk(session, step.Echo+current.steered[current.echoed]); err != nil {
					return err
				}
			}
			return nil
		})
	case step.EndOnSteer:
		s.mu.Lock()
		current.endOnStep = true
		s.mu.Unlock()
		s.await(current, func() bool { return false })
		return false
	case step.Tool != nil:
		return s.locked(current, func(session string) error { return s.tool(session, *step.Tool) })
	case step.Tools > 0:
		for index := range step.Tools {
			call := tool{ID: fmt.Sprintf("bulk-%05d", index+1), Kind: "read", Title: fmt.Sprintf("Read file-%05d", index+1)}
			if !s.locked(current, func(session string) error { return s.bulkTool(session, call) }) {
				return false
			}
		}
	case step.Exit != nil:
		os.Exit(*step.Exit)
	case step.Call != nil && isCursorStep(*step.Call):
		return s.cursorStep(current, *step.Call)
	case step.Call != nil && step.Call.Server == permissionServer: // The permission checks (permissions.go).
		return s.permissionStep(current, *step.Call)
	case step.Call != nil && step.Call.Server == extrasServer: // The extras of a conversation (extras.go).
		return s.extrasStep(current, *step.Call)
	case step.Call != nil && step.Call.Tool == listToolsTool:
		return s.listTools(current, *step.Call)
	case step.Call != nil:
		return s.callTool(current, *step.Call)
	case step.Follow != "":
		return s.follow(current, step.Follow)
	case step.Isolation != nil:
		return s.runIsolation(current, *step.Isolation)
	case step.Environment != "":
		env := os.Environ()
		slices.Sort(env)
		if data, err := json.Marshal(env); err == nil {
			_ = writeRecord(s.cfg.Marks+step.Environment, data)
		}
	case step.Where != "":
		s.mu.Lock()
		cwd := s.cwd
		s.mu.Unlock()
		if data, err := json.Marshal(gitWhere(cwd)); err == nil {
			_ = writeRecord(s.cfg.Marks+step.Where, data)
		}
	case step.Stall:
		s.await(current, func() bool { return false })
		return false
	case step.Report:
		s.mu.Lock()
		session, cwd, reports, done := s.session, s.cwd, s.reports, current.finished || current.cancelled
		s.mu.Unlock()
		if done || !reports {
			return !done
		}
		return s.startReport(session, cwd) == nil
	case step.Linger:
		s.mu.Lock()
		s.linger = true
		s.mu.Unlock()
	case step.Write != nil:
		s.mu.Lock()
		cwd := s.cwd
		s.mu.Unlock()
		path := filepath.Join(cwd, step.Write.Path)
		if inside, err := filepath.Rel(cwd, path); cwd == "" || err != nil || !filepath.IsLocal(inside) {
			return true
		}
		if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
			_ = os.WriteFile(path, []byte(step.Write.Text), 0o600)
		}
	}
	return true
}

// follow runs the actions of the marker files until one ends the turn.
func (s *standIn) follow(current *turn, name string) bool {
	for {
		path := fmt.Sprintf("%s%s-%d", s.cfg.Marks, name, s.follows+1)
		var next action
		if !s.await(current, func() bool {
			data, err := os.ReadFile(path)
			return err == nil && json.Unmarshal(data, &next) == nil
		}) {
			return false
		}
		s.follows++
		if next.End {
			return true
		}
		if !s.step(current, next) {
			return false
		}
	}
}

// locked runs write while the turn is known to run, so no write follows the turn's end.
func (s *standIn) locked(current *turn, write func(session string) error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current.finished || current.cancelled {
		return false
	}
	return write(s.session) == nil
}

// await waits until ready holds, or the turn ended or was cancelled.
func (s *standIn) await(current *turn, ready func() bool) bool {
	for {
		s.mu.Lock()
		if current.finished || current.cancelled {
			s.mu.Unlock()
			return false
		}
		if ready() {
			s.mu.Unlock()
			return true
		}
		changed := current.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// notify wakes the waiters of the turn. The caller holds the mutex.
func (s *standIn) notify(current *turn) {
	close(current.changed)
	current.changed = make(chan struct{})
}

// finish answers the turn's prompt. The caller holds the mutex.
func (s *standIn) finish(current *turn, reason string) error {
	current.finished = true
	s.notify(current)
	// The journal records the reply before it leaves, marked as sent, so a check can tell
	// whether the next prompt arrived after it.
	if line, err := json.Marshal(map[string]any{"sent": true, "id": current.id, "result": map[string]string{"stopReason": reason}}); err == nil {
		s.record(line)
	}
	return s.reply(current.id, map[string]string{"stopReason": reason})
}

func (s *standIn) chunk(session, text string) error {
	return s.update(session, object{{"sessionUpdate", "agent_message_chunk"},
		{"content", object{{"type", "text"}, {"text", text}}}})
}

func (s *standIn) tool(session string, call tool) error {
	output := call.Output
	if call.OutputFile != "" {
		data, err := os.ReadFile(call.OutputFile)
		if err != nil {
			return errors.New("Could not read the tool output.")
		}
		output = string(data)
	}
	start := object{{"sessionUpdate", "tool_call"}, {"toolCallId", call.ID}, {"title", call.Title},
		{"kind", call.Kind}, {"status", "in_progress"}}
	if call.Name != "" {
		start = append(start, field{"_meta", object{{"claudeCode", object{{"toolName", call.Name}}}}})
	}
	switch {
	case call.Command != "":
		start = append(start, field{"rawInput", object{{"command", call.Command}}})
	case call.Path != "":
		start = append(start, field{"rawInput", object{{"file_path", call.Path}}},
			field{"locations", []object{{{"path", call.Path}}}})
	}
	if err := s.update(session, start); err != nil {
		return err
	}
	if call.Name == "Agent" {
		if err := s.write(object{{"jsonrpc", "2.0"}, {"method", "_claude/sdkMessage"}, {"params", object{
			{"sessionId", session}, {"message", object{{"type", "system"}, {"subtype", "task_started"}, {"task_type", "local_agent"}, {"subagent_type", "Explore"}, {"tool_use_id", call.ID}}}}}}); err != nil {
			return err
		}
	}
	status := call.Status
	if status == "" {
		status = "completed"
	}
	end := object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", call.ID}, {"status", status}}
	if output != "" {
		if call.Kind == "execute" {
			// The pinned adapter fences the output of a command for a client without a terminal.
			output = "```console\n" + strings.TrimRight(output, "\n") + "\n```"
		}
		// The content comes last, after every small field.
		end = append(end, field{"content", []object{{{"type", "content"}, {"content", object{{"type", "text"}, {"text", output}}}}}})
	}
	return s.update(session, end)
}

func (s *standIn) bulkTool(session string, call tool) error {
	return s.update(session, object{{"sessionUpdate", "tool_call"}, {"toolCallId", call.ID},
		{"title", call.Title}, {"kind", call.Kind}, {"status", "completed"}})
}

// update writes a session update. The runner reads the method, the session and the kind of
// update before a long text, so every field is written in the order given.
func (s *standIn) update(session string, update object) error {
	return s.write(object{{"jsonrpc", "2.0"}, {"method", "session/update"},
		{"params", object{{"sessionId", session}, {"update", update}}}})
}

// startReport sends the adapter's start report for a session in its working directory. It lists
// each MCP server of the opening request with its status, as Claude Code does, and no plugin or
// skill.
func (s *standIn) startReport(session, cwd string) error {
	servers := []any{}
	s.mu.Lock()
	for _, server := range s.servers {
		status := "failed"
		if client := s.clients[server.Name]; client != nil {
			status = client.status
		}
		servers = append(servers, object{{"name", server.Name}, {"status", status}})
	}
	s.mu.Unlock()
	return s.write(object{{"jsonrpc", "2.0"}, {"method", "_claude/sdkMessage"}, {"params", object{
		{"sessionId", session},
		{"message", object{{"type", "system"}, {"subtype", "init"}, {"cwd", cwd},
			{"mcp_servers", servers}, {"plugins", []any{}}, {"skills", agentFilesSkills()}}},
	}}})
}

func (s *standIn) reply(id json.RawMessage, result any) error {
	return s.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (s *standIn) fail(id json.RawMessage, code int, message string) error {
	return s.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

func (s *standIn) write(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return errors.New("Could not encode an output frame.")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.out.Write(append(data, '\n')); err != nil {
		return errors.New("Could not write an output frame.")
	}
	return nil
}

// asksForStartReport reports whether the opening request asked for the start report, as the
// client asks the pinned adapter for its raw initial message.
func asksForStartReport(meta json.RawMessage) bool {
	var request struct {
		ClaudeCode struct {
			Filters []messageFilter `json:"emitRawSDKMessages"`
		} `json:"claudeCode"`
	}
	if json.Unmarshal(meta, &request) != nil {
		return false
	}
	return slices.Contains(request.ClaudeCode.Filters, messageFilter{Type: "system", Subtype: "init"})
}

// object is a JSON object whose fields are written in their order.
type object []field

type field struct {
	key   string
	value any
}

func (o object) MarshalJSON() ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, entry := range o {
		if index > 0 {
			buffer.WriteByte(',')
		}
		key, err := json.Marshal(entry.key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(entry.value)
		if err != nil {
			return nil, err
		}
		buffer.Write(key)
		buffer.WriteByte(':')
		buffer.Write(value)
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}

type messageFilter struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
}
