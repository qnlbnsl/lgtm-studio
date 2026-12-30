package linktest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired checks of sprint 7 run the real server and the real runner against a real
// PostgreSQL, with the stand-in of sprint 6 as the adapter of every agent. A lead's stand-in calls
// LGTM Studio's tools through the real tool process that the runner gives its session.
//
// The sprint 7 checks use these names:
//   - The arguments of a tool are the fields of its request in tools.proto, by their names in the
//     proto file. A role is one of builder, test_writer and reviewer. A permission level is the
//     name of its value without the prefix, in lower case, such as automatic_review.
//   - The time after which a worker stalls is set through the field WorkerStall of the server's
//     test limits.

const (
	sprintSevenTask   = "sprint seven builder task"
	sprintSevenBranch = "sprint-seven/feature"
)

// sprintSevenConfig is the stand-in's configuration of sprint 6 with the additions of sprint 7.
type sprintSevenConfig struct {
	sprintSixConfig
	AskTools bool                  `json:"ask_tools,omitempty"`
	Turns    [][]sprintSevenAction `json:"turns,omitempty"`
}

// sprintSevenAction mirrors one step of a turn of the stand-in. Exactly one field is set.
type sprintSevenAction struct {
	sprintSixAction
	Call  *sprintSevenCall `json:"call,omitempty"`
	Where string           `json:"where,omitempty"`
	Stall bool             `json:"stall,omitempty"`
}

// The actions of sprint 6, as actions of sprint 7.
func sevenText(text string) sprintSevenAction {
	return sprintSevenAction{sprintSixAction: sprintSixAction{Text: text}}
}

func sevenMark(name string) sprintSevenAction {
	return sprintSevenAction{sprintSixAction: sprintSixAction{Mark: name}}
}

func sevenWait(name string) sprintSevenAction {
	return sprintSevenAction{sprintSixAction: sprintSixAction{Wait: name}}
}

func sevenSteered(count int) sprintSevenAction {
	return sprintSevenAction{sprintSixAction: sprintSixAction{Steered: count}}
}

func sevenEcho(prefix string) sprintSevenAction {
	return sprintSevenAction{sprintSixAction: sprintSixAction{Echo: prefix}}
}

func sevenCall(call sprintSevenCall) sprintSevenAction {
	return sprintSevenAction{Call: &call}
}

// sprintSevenCall mirrors one MCP tool call of the stand-in.
type sprintSevenCall struct {
	Server        string         `json:"server,omitempty"`
	Tool          string         `json:"tool"`
	Arguments     map[string]any `json:"arguments,omitempty"`
	ArgumentsFile string         `json:"arguments_file,omitempty"`
	Result        string         `json:"result,omitempty"`
}

// sprintSevenRecord is what one call of the stand-in did.
type sprintSevenRecord struct {
	Given      bool            `json:"given"`
	Status     string          `json:"status"`
	Asked      bool            `json:"asked"`
	Permission string          `json:"permission"`
	Arguments  map[string]any  `json:"arguments"`
	Result     json.RawMessage `json:"result"`
	Error      json.RawMessage `json:"error"`
}

// succeeded reports a call whose tool answered with a result that is not an error.
func (r sprintSevenRecord) succeeded() bool {
	return r.Result != nil && r.Error == nil && !sprintSevenIsError(r.Result)
}

// refused reports a call that reached the tool, which answered with an error the agent reads.
func (r sprintSevenRecord) refused() bool {
	return r.Given && r.Status == "connected" && (r.Error != nil || sprintSevenIsError(r.Result))
}

// text joins the text blocks of the call's result.
func (r sprintSevenRecord) text() string {
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(r.Result, &parsed) != nil {
		return ""
	}
	var text strings.Builder
	for _, block := range parsed.Content {
		text.WriteString(block.Text)
	}
	return text.String()
}

func sprintSevenIsError(result json.RawMessage) bool {
	var parsed struct {
		IsError bool `json:"isError"`
	}
	return json.Unmarshal(result, &parsed) == nil && parsed.IsError
}

// sprintSevenWhere is what the stand-in saw of its folder.
type sprintSevenWhere struct {
	Folder    string `json:"folder"`
	Process   string `json:"process"`
	GitDir    string `json:"git_dir"`
	CommonDir string `json:"common_dir"`
	Branch    string `json:"branch"`
	Head      string `json:"head"`
	Error     string `json:"error"`
}

// sprintSevenLaunch is how the stand-in started a tool server.
type sprintSevenLaunch struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []string `json:"env"`
	Dir     string   `json:"dir"`
}

// sprintSevenFixture is the fixture of sprint 6 with a plan of sprint 7 for each start.
type sprintSevenFixture struct {
	*sprintSixFixture

	planMu        sync.Mutex
	plan7         func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig
	startCommands map[string]*linkv1.StartAgent
}

func newSprintSevenFixture(t *testing.T, options lifecycleOptions) *sprintSevenFixture {
	t.Helper()
	six := newSprintSixFixture(t, options)
	f := &sprintSevenFixture{sprintSixFixture: six, startCommands: make(map[string]*linkv1.StartAgent)}
	// No start has been offered yet: the fixture has created no project.
	six.lifecycleFixture.mu.Lock()
	six.lifecycleFixture.scenario = f.scenario
	six.lifecycleFixture.mu.Unlock()
	return f
}

// scenario writes the stand-in's configuration of each start, in the order of the starts.
func (f *sprintSevenFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	f.sprintSixFixture.planMu.Lock()
	n := len(f.sprintSixFixture.starts)
	f.sprintSixFixture.starts = append(f.sprintSixFixture.starts, id)
	f.sprintSixFixture.planMu.Unlock()
	f.planMu.Lock()
	f.startCommands[id] = start
	plan := f.plan7
	f.planMu.Unlock()
	config := f.config(id)
	if plan != nil {
		config = plan(n, id, start)
	}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// config is the default configuration of a start, which answers each prompt. Each start opens a
// session of its own, because a lead and its workers run side by side.
func (f *sprintSevenFixture) config(id string) sprintSevenConfig {
	config := sprintSevenConfig{sprintSixConfig: f.standIn(id)}
	config.SessionID = "sprint-seven-session-" + id
	config.Sessions = []string{config.SessionID}
	return config
}

// startAgentOf returns the latest StartAgent of an agent that the runner received.
func (f *sprintSevenFixture) startAgentOf(t *testing.T, agentID string) (string, *linkv1.StartAgent) {
	t.Helper()
	var id string
	var start *linkv1.StartAgent
	waitFor(t, sprintSixWait, "the start of the agent", func() bool {
		f.sprintSixFixture.planMu.Lock()
		starts := slices.Clone(f.sprintSixFixture.starts)
		f.sprintSixFixture.planMu.Unlock()
		f.planMu.Lock()
		defer f.planMu.Unlock()
		for _, candidate := range starts {
			if f.startCommands[candidate].GetAgentId() == agentID {
				id, start = candidate, f.startCommands[candidate]
			}
		}
		return start != nil
	})
	return id, start
}

// agents returns the latest record of every agent that matches.
func (f *sprintSevenFixture) agentsWhere(match func(*webv1.Agent) bool) []*webv1.Agent {
	f.log.mu.Lock()
	var ids []string
	for _, record := range f.log.records {
		if !slices.Contains(ids, record.GetId()) {
			ids = append(ids, record.GetId())
		}
	}
	f.log.mu.Unlock()
	var found []*webv1.Agent
	for _, id := range ids {
		if latest := f.log.latest(id); latest != nil && match(latest) {
			found = append(found, latest)
		}
	}
	return found
}

func sprintSevenWorkerOf(lead string) func(*webv1.Agent) bool {
	return func(agent *webv1.Agent) bool { return agent.GetStartedByAgentId() == lead }
}

// worker waits for the first worker that the lead started, as the server's watch shows it.
func (f *sprintSevenFixture) worker(t *testing.T, lead string) *webv1.Agent {
	t.Helper()
	var worker *webv1.Agent
	waitFor(t, sprintSixWait, "a worker of the lead in the watch of agents", func() bool {
		workers := f.agentsWhere(sprintSevenWorkerOf(lead))
		if len(workers) > 0 {
			worker = workers[0]
		}
		return worker != nil
	})
	return worker
}

// record waits for the record of a call of the stand-in of a start.
func (f *sprintSevenFixture) record(t *testing.T, startID, name string) sprintSevenRecord {
	t.Helper()
	f.waitMarker(t, startID, name)
	var record sprintSevenRecord
	data, err := os.ReadFile(f.marker(startID, name))
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("Could not read the record of a tool call of the stand-in.")
	}
	return record
}

// requireSprintSevenGiven fails when the stand-in's call did not reach LGTM Studio's tool server.
func requireSprintSevenGiven(t *testing.T, record sprintSevenRecord) {
	t.Helper()
	if !record.Given {
		t.Fatal("The lead's session was given no MCP server lgtm.")
	}
	if record.Status != "connected" {
		t.Fatal("The MCP server lgtm of the lead's session did not answer its handshake.")
	}
	if record.Asked && record.Permission != "allow" && record.Permission != "allow_always" {
		t.Fatalf("The runner answered the permission request for its own tool with %q.", record.Permission)
	}
}

// writeArguments gives a waiting call of the stand-in its arguments.
func (f *sprintSevenFixture) writeArguments(t *testing.T, startID, name string, arguments map[string]any) {
	t.Helper()
	body, err := json.Marshal(arguments)
	if err != nil || writeLifecycleFile(f.marker(startID, name), body) != nil {
		t.Fatal("Could not write the arguments of a tool call.")
	}
}

// where reads what the stand-in of a start saw of its folder.
func (f *sprintSevenFixture) where(t *testing.T, startID, name string) sprintSevenWhere {
	t.Helper()
	f.waitMarker(t, startID, name)
	var seen sprintSevenWhere
	data, err := os.ReadFile(f.marker(startID, name))
	if err != nil || json.Unmarshal(data, &seen) != nil {
		t.Fatal("Could not read what the stand-in saw of its folder.")
	}
	return seen
}

// createLeadOn creates a project on a repository with a permission level, and returns its lead.
func (f *sprintSevenFixture) createLeadOn(t *testing.T, repositoryID, goal string, level *webv1.PermissionLevel) string {
	t.Helper()
	f.waitChoice(t)
	var lead string
	waitFor(t, sprintSixWait, "the machine to accept the project", func() bool {
		req := connect.NewRequest(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: repositoryID, Goal: goal,
			Harness: "claude", PermissionLevel: level})
		req.Header().Set("Lgtm-Request-Key", newPairedID())
		reply, err := f.projects.CreateProject(t.Context(), req)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a lead that should start (%s).", connect.CodeOf(err))
		}
		lead = reply.Msg.GetLeadAgentId()
		return true
	})
	return lead
}

// opening returns the request that opened the stand-in's session.
func sprintSevenOpening(t *testing.T, journal []sprintSixFrame) sprintSixFrame {
	t.Helper()
	index := slices.IndexFunc(journal, func(frame sprintSixFrame) bool {
		return frame.Method == "session/new" || frame.Method == "session/resume" || frame.Method == "session/load"
	})
	if index < 0 {
		t.Fatal("The stand-in's session was never opened.")
	}
	return journal[index]
}

// sprintSevenServers returns the names of the MCP servers of an opening request.
func sprintSevenServers(t *testing.T, opening sprintSixFrame) []string {
	t.Helper()
	var params struct {
		Servers []struct {
			Name string `json:"name"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(opening.Params, &params) != nil {
		t.Fatal("The opening request's MCP servers are not a list.")
	}
	names := make([]string, 0, len(params.Servers))
	for _, server := range params.Servers {
		names = append(names, server.Name)
	}
	return names
}

// sprintSevenInstructions returns the text of the opening request whose SHA-256 is the start's,
// or an empty text. The design gives the instructions to the session through its options, so
// the check looks at every text in the request's parameters.
func sprintSevenInstructions(t *testing.T, opening sprintSixFrame, digest []byte) string {
	t.Helper()
	var params any
	if json.Unmarshal(opening.Params, &params) != nil {
		t.Fatal("The opening request's parameters are not JSON.")
	}
	var found string
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case string:
			// The runner adds the guide to the start's tools behind the server's instructions.
			text, _, guided := strings.Cut(value, "\n\n# Your LGTM Studio tools\n")
			if sum := sha256.Sum256([]byte(text)); guided && len(digest) == sha256.Size && bytes.Equal(sum[:], digest) {
				found = value
			}
		case []any:
			for _, entry := range value {
				walk(entry)
			}
		case map[string]any:
			for _, entry := range value {
				walk(entry)
			}
		}
	}
	walk(params)
	return found
}

// sprintSevenChoices returns the values that the runner set on the stand-in's session, by option.
func sprintSevenChoices(t *testing.T, journal []sprintSixFrame) map[string]string {
	t.Helper()
	choices := make(map[string]string)
	for _, frame := range sprintSixCalls(journal, "session/set_config_option") {
		var params struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		if json.Unmarshal(frame.Params, &params) != nil {
			t.Fatal("A choice of the session is not an object.")
		}
		choices[params.ConfigID] = params.Value
	}
	return choices
}

// sprintSevenNotices returns the notices of the lead's thread that name the worker.
func sprintSevenNotices(items []*webv1.ThreadItem, worker string) []*webv1.ThreadItem {
	var notices []*webv1.ThreadItem
	for _, item := range items {
		if item.GetOriginAgentId() == worker && (item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE || item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT && item.GetPostId() != "") {
			notices = append(notices, item)
		}
	}
	return notices
}

func sprintSevenStartArguments(role, task string, extra map[string]any) map[string]any {
	arguments := modelPolicyWorkerArguments(role, task)
	for key, value := range extra {
		arguments[key] = value
	}
	return arguments
}

// realPath resolves a folder for comparison.
func sprintSevenRealPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("Could not resolve the folder %s.", filepath.Base(path))
	}
	return resolved
}

func sprintSevenGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = fixtureGitEnv()
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Git %s failed: %v. %s", args[0], err, output)
	}
	return strings.TrimSpace(string(output))
}

// setServerField sets an exported field of the server's options by its path, and reports whether
// the field exists with the value's type. The field may not exist before its item lands.
func setSprintSevenServerField(options *servertest.Options, value any, path ...string) bool {
	field := reflect.ValueOf(options).Elem()
	for _, name := range path {
		if field.Kind() != reflect.Struct {
			return false
		}
		field = field.FieldByName(name)
		if !field.IsValid() {
			return false
		}
	}
	given := reflect.ValueOf(value)
	if !field.CanSet() || !given.Type().AssignableTo(field.Type()) {
		return false
	}
	field.Set(given)
	return true
}

// sprintSevenToolProcess runs a tool server as the stand-in started it, and calls one tool.
// It returns the result or the error of tools/call, or an error when no answer came.
func sprintSevenToolProcess(t *testing.T, launch sprintSevenLaunch, tool string, arguments map[string]any) (json.RawMessage, json.RawMessage, error) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, launch.Command, launch.Args...)
	cmd.Env, cmd.Dir = append(os.Environ(), launch.Env...), launch.Dir
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	defer func() {
		_ = input.Close()
		_ = cmd.Wait()
	}()
	reader := bufio.NewReader(output)
	exchange := func(id int, method string, params any) (json.RawMessage, json.RawMessage, error) {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := input.Write(append(body, '\n')); err != nil {
			return nil, nil, err
		}
		for {
			line, err := reader.ReadBytes('\n')
			var reply struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if len(bytes.TrimSpace(line)) > 0 && json.Unmarshal(line, &reply) == nil && reply.Method == "" &&
				reply.ID != nil && *reply.ID == id {
				return reply.Result, reply.Error, nil
			}
			if err != nil {
				return nil, nil, errors.New("the tool process ended before it answered")
			}
		}
	}
	if _, failure, err := exchange(1, "initialize", map[string]any{"protocolVersion": "2025-06-18",
		"capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "check", "version": "1"}}); err != nil || failure != nil {
		return nil, failure, err
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if _, err := input.Write(append(body, '\n')); err != nil {
		return nil, nil, err
	}
	return exchange(2, "tools/call", map[string]any{"name": tool, "arguments": arguments})
}

// The control of the stand-in's additions of sprint 7 drives it directly, as the runner would.

// startSprintSevenDriver starts the stand-in with an environment, which the expansion of a tool
// server's environment reads.
func startSprintSevenDriver(t *testing.T, standIn string, config sprintSevenConfig, env []string) *sprintSixDriver {
	t.Helper()
	dir := t.TempDir()
	d := &sprintSixDriver{t: t, lines: make(chan []byte, 64), done: make(chan struct{}),
		marks: filepath.Join(dir, "mark-"), config: filepath.Join(dir, "config.json")}
	config.Marks, config.Journal = d.marks, filepath.Join(dir, "journal")
	body, err := json.Marshal(config)
	if err != nil || os.WriteFile(d.config, body, 0o600) != nil {
		t.Fatal("Could not write the configuration of the stand-in.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, standIn, d.config)
	if env == nil {
		env = []string{}
	}
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	d.stdin, err = cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the input of the stand-in.")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("Could not start the stand-in.")
	}
	go func() {
		defer close(d.done)
		reader := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case d.lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				_ = cmd.Wait()
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = d.stdin.Close()
		select {
		case <-d.done:
		case <-time.After(fixtureWait(t, 10*time.Second)):
			t.Error("The stand-in did not exit when its input closed.")
		}
		cancel()
		<-d.done
	})
	return d
}

// openWithServers opens the session with one tool server, the stand-in itself as echo server.
func (d *sprintSixDriver) openWithServers(t *testing.T, standIn, checkout string, allowed []string) {
	t.Helper()
	params := sprintFiveSessionNew(checkout)
	params["mcpServers"] = []any{map[string]any{"name": "lgtm", "command": standIn, "args": []string{"--mcp-echo"},
		"env": []map[string]string{{"name": "STAND_IN_SECRET", "value": "${STAND_IN_SOURCE}"}}}}
	if allowed != nil {
		meta := params["_meta"].(map[string]any)["claudeCode"].(map[string]any)
		meta["options"].(map[string]any)["allowedTools"] = allowed
	}
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	d.result(d.send("session/new", params), new(json.RawMessage))
}

// startReportServers reads the start report and returns its MCP servers.
func (d *sprintSixDriver) startReportServers(t *testing.T) []map[string]string {
	t.Helper()
	var report struct {
		Method string `json:"method"`
		Params struct {
			Message struct {
				Servers []map[string]string `json:"mcp_servers"`
			} `json:"message"`
		} `json:"params"`
	}
	if json.Unmarshal(d.read().raw, &report) != nil || report.Method != "_claude/sdkMessage" {
		t.Fatal("The stand-in did not send its start report after the prompt.")
	}
	return report.Params.Message.Servers
}

// toolUpdate reads the next frame and requires a tool call update with the status.
func (d *sprintSixDriver) toolUpdate(t *testing.T, kind, status string) sprintSixOutput {
	t.Helper()
	output := d.read()
	if output.Params.Update.Kind != kind || output.Params.Update.Status != status {
		t.Fatalf("The stand-in wrote %s, want a %s with the status %s.", output.raw, kind, status)
	}
	return output
}

func readSprintSevenFile[T any](t *testing.T, path string) T {
	t.Helper()
	var value T
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &value) != nil {
		t.Fatalf("Could not read %s of the stand-in.", filepath.Base(path))
	}
	return value
}

// checkSprintSevenStandIn proves the stand-in's additions of sprint 7, so that a paired check that
// fails names the product and not the stand-in. It needs no database.
func checkSprintSevenStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	t.Run("AllowedTool", parallel(func(t *testing.T) { testSprintSevenStandInAllowed(t, standIn) }))
	t.Run("AskedTool", parallel(func(t *testing.T) { testSprintSevenStandInAsked(t, standIn) }))
	t.Run("Worktree", parallel(func(t *testing.T) { testSprintSevenStandInWorktree(t, standIn) }))
	t.Run("Stall", parallel(func(t *testing.T) { testSprintSevenStandInStall(t, standIn) }))
}

func sprintSevenControlConfig(turns ...[]sprintSevenAction) sprintSevenConfig {
	return sprintSevenConfig{sprintSixConfig: sprintSixControlConfig(), Turns: turns}
}

func testSprintSevenStandInAllowed(t *testing.T, standIn string) {
	config := sprintSevenControlConfig([]sprintSevenAction{
		{Call: &sprintSevenCall{Tool: "echo", Arguments: map[string]any{"x": "one"}, Result: "first"}},
		{Call: &sprintSevenCall{Tool: "echo", ArgumentsFile: "second-arguments", Result: "second"}},
		{Call: &sprintSevenCall{ArgumentsFile: "next-call", Result: "third"}},
	})
	d := startSprintSevenDriver(t, standIn, config, []string{"STAND_IN_SOURCE=expanded-secret"})
	d.openWithServers(t, standIn, "/", []string{"mcp__lgtm"})
	id := d.prompt("goal")
	servers := d.startReportServers(t)
	if len(servers) != 1 || servers[0]["name"] != "lgtm" || servers[0]["status"] != "connected" {
		t.Fatalf("The start report listed %v, want the connected server lgtm.", servers)
	}
	started := d.toolUpdate(t, "tool_call", "pending")
	if !bytes.Contains(started.raw, []byte(`"title":"mcp__lgtm__echo"`)) ||
		!bytes.Contains(started.raw, []byte(`"_meta":{"claudeCode":{"toolName":"mcp__lgtm__echo"}}`)) {
		t.Fatal("The tool call did not name the tool of the server lgtm as the adapter does.")
	}
	ended := d.toolUpdate(t, "tool_call_update", "completed")
	if !bytes.Contains(ended.raw, []byte(`expanded-secret`)) || !bytes.Contains(ended.raw, []byte(`one`)) {
		t.Fatal("The tool server did not receive the arguments and the expanded environment.")
	}
	// A writer can create the marker before it finishes writing the arguments.
	if os.WriteFile(d.marks+"second-arguments", nil, 0o600) != nil {
		t.Fatal("Could not create the second arguments file.")
	}
	select {
	case <-d.lines:
		t.Fatal("The stand-in started the second call before its arguments were ready.")
	case <-time.After(100 * time.Millisecond):
	}
	if os.WriteFile(d.marks+"second-arguments", []byte(`{"x":"two","fail":true}`), 0o600) != nil {
		t.Fatal("Could not write the second arguments.")
	}
	d.toolUpdate(t, "tool_call", "pending")
	d.toolUpdate(t, "tool_call_update", "failed")
	if os.WriteFile(d.marks+"next-call", []byte(`{"tool":"echo","arguments":{"x":"three"}}`), 0o600) != nil {
		t.Fatal("Could not write the next tool and its arguments.")
	}
	d.toolUpdate(t, "tool_call", "pending")
	d.toolUpdate(t, "tool_call_update", "completed")
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the tool calls did not end.")
	}
	first := readSprintSevenFile[sprintSevenRecord](t, d.marks+"first")
	if !first.Given || first.Status != "connected" || first.Asked || !first.succeeded() ||
		!strings.Contains(first.text(), `"secret":"expanded-secret"`) {
		t.Fatal("The record of the allowed call is not a success without a permission request.")
	}
	second := readSprintSevenFile[sprintSevenRecord](t, d.marks+"second")
	if !second.refused() || second.Arguments["x"] != "two" {
		t.Fatal("The record of the failing call does not hold the error and its arguments.")
	}
	third := readSprintSevenFile[sprintSevenRecord](t, d.marks+"third")
	if !third.succeeded() || third.Arguments["x"] != "three" || !strings.Contains(third.text(), `"name":"echo"`) {
		t.Fatal("The stand-in did not read the next tool and its arguments together.")
	}
	launch := readSprintSevenFile[sprintSevenLaunch](t, d.marks+"mcp-lgtm.json")
	if launch.Command != standIn || !slices.Equal(launch.Env, []string{"STAND_IN_SECRET=expanded-secret"}) {
		t.Fatal("The stand-in did not record how it started the tool server.")
	}
	journal := readSprintSixJournal(t, filepath.Join(filepath.Dir(d.marks), "journal"))
	if bytes.Contains(sprintSevenOpening(t, journal).Params, []byte("expanded-secret")) {
		t.Fatal("The control placed the secret in the opening request.")
	}
}

func testSprintSevenStandInAsked(t *testing.T, standIn string) {
	config := sprintSevenControlConfig([]sprintSevenAction{
		{Call: &sprintSevenCall{Tool: "echo", Result: "refused"}},
		{Call: &sprintSevenCall{Tool: "echo", Result: "allowed"}},
		{Call: &sprintSevenCall{Server: "absent", Tool: "echo", Result: "absent"}},
	})
	config.AskTools = true
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.openWithServers(t, standIn, "/", []string{"mcp__lgtm"})
	id := d.prompt("goal")
	d.startReportServers(t)
	for _, answer := range []string{"reject", "allow"} {
		d.toolUpdate(t, "tool_call", "pending")
		// The request's identifier is a text, which the driver's frame reader does not take.
		request := receive(t, d.lines, "the permission request of the stand-in")
		var asked struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ToolCall struct {
					Meta struct {
						ClaudeCode struct {
							MCPServer struct {
								Name string `json:"name"`
							} `json:"mcpServer"`
						} `json:"claudeCode"`
					} `json:"_meta"`
				} `json:"toolCall"`
				Options []struct {
					Kind     string `json:"kind"`
					OptionID string `json:"optionId"`
				} `json:"options"`
			} `json:"params"`
		}
		if json.Unmarshal(request, &asked) != nil || asked.Method != "session/request_permission" ||
			asked.Params.ToolCall.Meta.ClaudeCode.MCPServer.Name != "lgtm" ||
			!slices.ContainsFunc(asked.Params.Options, func(option struct {
				Kind     string `json:"kind"`
				OptionID string `json:"optionId"`
			}) bool {
				return option.Kind == "allow_once" && option.OptionID == "allow"
			}) {
			t.Fatal("The stand-in did not ask permission for the tool of the server lgtm.")
		}
		d.notify(map[string]any{"jsonrpc": "2.0", "id": asked.ID,
			"result": map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": answer}}})
		if answer == "reject" {
			d.toolUpdate(t, "tool_call_update", "failed")
		} else {
			d.toolUpdate(t, "tool_call_update", "completed")
		}
	}
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the asked calls did not end.")
	}
	refused := readSprintSevenFile[sprintSevenRecord](t, d.marks+"refused")
	allowed := readSprintSevenFile[sprintSevenRecord](t, d.marks+"allowed")
	absent := readSprintSevenFile[sprintSevenRecord](t, d.marks+"absent")
	if !refused.Asked || refused.Permission != "reject" || refused.Result != nil {
		t.Fatal("A refused call was not recorded as refused before the tool ran.")
	}
	if !allowed.Asked || allowed.Permission != "allow" || !allowed.succeeded() {
		t.Fatal("An allowed call was not recorded as allowed and answered.")
	}
	if absent.Given || absent.Asked {
		t.Fatal("A call of a server that the session was not given was recorded as given.")
	}
}

func testSprintSevenStandInWorktree(t *testing.T, standIn string) {
	checkout, _, _ := gitCheckout(t)
	worktree := filepath.Join(filepath.Dir(checkout), "worktree")
	sprintSevenGit(t, checkout, "worktree", "add", "-b", sprintSevenBranch, worktree)
	head := sprintSevenGit(t, checkout, "rev-parse", "HEAD")
	config := sprintSevenControlConfig([]sprintSevenAction{{Where: "where.json"}, sevenText("seen")})
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	d.result(d.send("session/new", sprintFiveSessionNew(worktree)), new(json.RawMessage))
	id := d.prompt("goal")
	d.read()
	d.chunk("seen")
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the folder report did not end.")
	}
	seen := readSprintSevenFile[sprintSevenWhere](t, d.marks+"where.json")
	if seen.Error != "" || seen.Folder != worktree || seen.Branch != sprintSevenBranch || seen.Head != head ||
		sprintSevenRealPath(t, seen.CommonDir) != sprintSevenRealPath(t, filepath.Join(checkout, ".git")) ||
		seen.GitDir == seen.CommonDir {
		t.Fatalf("The stand-in reported %+v for the worktree.", seen)
	}
}

func testSprintSevenStandInStall(t *testing.T, standIn string) {
	config := sprintSevenControlConfig([]sprintSevenAction{sevenText("begun"), {Stall: true}, sevenText("never written")})
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.open(t)
	id := d.prompt("goal")
	d.startReport(t)
	d.chunk("begun")
	select {
	case line := <-d.lines:
		t.Fatalf("The stalled stand-in wrote %s.", line)
	case <-time.After(300 * time.Millisecond):
	}
	d.notify(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": sprintSixSession}})
	if d.stopReason(id) != "cancelled" {
		t.Fatal("The stalled turn did not end as cancelled.")
	}
}

// sprintSevenErr names a connect code for a message.
func sprintSevenErr(err error) string {
	if err == nil {
		return "no error"
	}
	return fmt.Sprint(connect.CodeOf(err))
}
