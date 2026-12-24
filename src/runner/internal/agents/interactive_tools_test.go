package agents

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestClaudeNativeManagedSettingsAndServers(t *testing.T) {
	t.Parallel()
	files := []*linkv1.AgentFile{
		{Path: "mcp.json", Content: []byte(`{"mcpServers":{"docs":{"command":"docs","env":{"KEY":"${LGTM_SECRET_DOCS}"}}}}`)},
		{Path: "settings.json", Content: []byte(`{"language":"French"}`)},
	}
	for _, tools := range []*acpToolServer{nil, {Command: "/fixture/client", Ticket: "fixture-ticket"}} {
		r, _ := newSignInRunner(t, &signInFetcherDouble{})
		r.opts.StartFiles = &startFilesDouble{pages: onePage(files...), secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_DOCS", Value: "fixture-value"}}}
		req := filesStart(claudeHarness, files)
		l := &lead{agent: signInTestAgent, id: signInTestStart}
		if reason := r.prepareSignIn(t.Context(), l, req); reason != startPrepared {
			t.Fatal(reason)
		}
		launch, err := r.resolveLaunch(t.Context(), l, req)
		if err != nil {
			t.Fatal(err)
		}
		launch.ClaudeOverride, launch.Tools = "/fixture/claude", tools
		plan, err := planNative(launch, req, t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		plan.hook = testHookCommand
		if err := prepareClaudeNative(plan); err != nil {
			t.Fatal(err)
		}
		args := plan.launch.Args
		if i := slices.Index(args, "--setting-sources"); i < 0 || args[i+1] != "user" || !slices.Contains(args, "--strict-mcp-config") {
			t.Fatal("native launch should use only the managed user settings and explicit servers")
		}
		if i := slices.Index(args, "--mcp-config"); i < 0 || args[i+1] != filepath.Join(plan.home, "mcp.json") {
			t.Fatal("native launch must load the private tool configuration")
		}
		config, err := os.ReadFile(filepath.Join(plan.home, "mcp.json"))
		var doc struct{ MCPServers map[string]json.RawMessage }
		if err != nil || json.Unmarshal(config, &doc) != nil || doc.MCPServers["docs"] == nil ||
			(doc.MCPServers[toolsServerName] != nil) != (tools != nil) || slices.Contains(args, "--allowedTools") != (tools != nil) {
			t.Fatal("native launch lost the owner's server or changed the Studio grant")
		}
		for _, secret := range []string{"fixture-ticket", "fixture-value"} {
			if strings.Contains(string(config), secret) || strings.Contains(strings.Join(args, " "), secret) {
				t.Fatal("the launch exposed a secret in the settings or arguments")
			}
		}
	}
}

// TestClaudeNativeToolServer checks the launch of an interactive start with tools (issue 1905): the
// program loads only the server lgtm of --mcp-config, with the ticket named by reference, allows
// its tools with --allowedTools, and the guard gives the program the ticket in its environment. A
// start without tools names no server. The pinned resolver names no companion, so the launch finds
// it among the verified members.
func TestClaudeNativeToolServer(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	const ticket = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	base := adapterLaunch{
		Program: "/cache/claude-agent-acp",
		Members: map[string][32]byte{"/cache/claude-agent-acp": {1}, "/cache/claude": {2}},
		SignIn:  &harnessSignIn{Home: home, ClaudeToken: "sk-ant-oat-token"},
		Tools:   &acpToolServer{Command: "/opt/lgtm-runner", Args: []string{ToolsRole, "/state/runner/tools.sock"}, Ticket: ticket},
	}
	plan, err := planNative(base, interactiveRequest(), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	plan.hook = testHookCommand
	if err := prepareClaudeNative(plan); err != nil {
		t.Fatal(err)
	}
	launch := plan.launch
	if launch.Program != "/cache/claude" || launch.ClaudeOverride != "/cache/claude" || !validGuardLaunch(launch) {
		t.Fatalf("the launch runs %q with the companion %q", launch.Program, launch.ClaudeOverride)
	}
	args := launch.Args
	flag := func(name string) string {
		i := slices.Index(args, name)
		if i < 0 || i+1 >= len(args) || slices.Index(args[i+1:], name) >= 0 {
			return "<missing or repeated>"
		}
		return args[i+1]
	}
	if !slices.Contains(args, "--strict-mcp-config") || flag("--allowedTools") != "mcp__lgtm" {
		t.Fatalf("the arguments are %q", args)
	}
	var config struct {
		Servers map[string]struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(flag("--mcp-config")), &config); err != nil {
		t.Fatalf("--mcp-config is %q: %v", flag("--mcp-config"), err)
	}
	server, ok := config.Servers["lgtm"]
	if len(config.Servers) != 1 || !ok || server.Type != "stdio" || server.Command != "/opt/lgtm-runner" ||
		!slices.Equal(server.Args, []string{ToolsRole, "/state/runner/tools.sock"}) ||
		len(server.Env) != 1 || server.Env["LGTM_TOOLS_TICKET"] != "${LGTM_TOOLS_TICKET}" {
		t.Fatalf("the tool servers are %+v", config.Servers)
	}
	if strings.Contains(strings.Join(args, " "), ticket) {
		t.Fatal("the ticket is on the command line")
	}
	env, ok := guardEnvironment([]string{"PATH=/usr/bin:/bin"}, launch)
	if !ok || !slices.Contains(env, "LGTM_TOOLS_TICKET="+ticket) {
		t.Fatalf("the program's environment has no ticket: %q", env)
	}

	without := base
	without.Tools = nil
	plan, err = planNative(without, interactiveRequest(), t.TempDir(), "")
	if err == nil {
		plan.hook = testHookCommand
	}
	if err != nil || prepareClaudeNative(plan) != nil {
		t.Fatal(err)
	}
	if slices.Contains(plan.launch.Args, "--mcp-config") || slices.Contains(plan.launch.Args, "--allowedTools") ||
		!slices.Contains(plan.launch.Args, "--strict-mcp-config") {
		t.Fatalf("a start without tools runs with %q", plan.launch.Args)
	}
	if env, _ := guardEnvironment([]string{"PATH=/usr/bin:/bin", "LGTM_TOOLS_TICKET=" + ticket}, plan.launch); slices.ContainsFunc(env, func(e string) bool {
		return strings.HasPrefix(e, "LGTM_TOOLS_TICKET=")
	}) {
		t.Fatal("a start without tools received a ticket")
	}
}

// fakeNativeToolsPrelude runs before fakeNativeProgram. As Claude Code does at its start, it starts
// each server of --mcp-config with the server's environment, references expanded from its own. It
// lists the tools of each and calls claim_task when the server offers it, and it writes what it saw
// into fake-tools.json of its harness folder.
const fakeNativeToolsPrelude = `
import json, os, subprocess, sys
def _list_tools():
    a = sys.argv[1:]
    seen = {'servers': [], 'tools': [], 'allowed': None, 'claim': None, 'error': None}
    if '--allowedTools' in a:
        seen['allowed'] = a[a.index('--allowedTools') + 1]
    if '--mcp-config' in a:
        config = json.loads(a[a.index('--mcp-config') + 1])
        for name, server in sorted(config['mcpServers'].items()):
            seen['servers'].append(name)
            env = dict(os.environ)
            env.update({k: os.path.expandvars(v) for k, v in server.get('env', {}).items()})
            child = subprocess.Popen([server['command']] + server.get('args', []), env=env,
                                     stdin=subprocess.PIPE, stdout=subprocess.PIPE)
            def ask(number, method, params):
                child.stdin.write((json.dumps({'jsonrpc': '2.0', 'id': number, 'method': method, 'params': params}) + '\n').encode())
                child.stdin.flush()
                while True:
                    line = child.stdout.readline()
                    if not line:
                        raise RuntimeError('the tool server ended')
                    answer = json.loads(line)
                    if answer.get('id') == number:
                        return answer
            try:
                ask(1, 'initialize', {'protocolVersion': '2025-06-18', 'capabilities': {}, 'clientInfo': {'name': 'fake', 'version': '1'}})
                listed = ask(2, 'tools/list', {})
                seen['tools'] += [tool['name'] for tool in listed['result']['tools']]
                if 'claim_task' in seen['tools']:
                    seen['claim'] = ask(3, 'tools/call', {'name': 'claim_task', 'arguments': {'task_id': 'task-1'}}).get('result')
            except Exception as e:
                seen['error'] = str(e)
            child.stdin.close()
            child.wait(timeout=10)
    with open(os.path.join(os.environ['CLAUDE_CONFIG_DIR'], 'fake-tools.json'), 'w') as f:
        json.dump(seen, f)
_list_tools()
`

// TestInteractiveWorkerUsesItsTools checks an interactive worker with the real guard, the real tool
// server and a stand-in program (issue 1905): the program receives the server lgtm with a ticket
// that redeems, lists exactly the tools of a worker, and its claim of a task reaches the link as the
// start's call.
func TestInteractiveWorkerUsesItsTools(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 runs the stand-in native program")
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	source := "#!" + python + " -I\n" + fakeNativeToolsPrelude + fakeNativeProgram
	if err := os.WriteFile(program, []byte(source), 0o500); err != nil {
		t.Fatal(err)
	}
	// The adapter's own launch names no companion; the companion is the member called claude.
	adapter, adapterSource := filepath.Join(dir, "claude-agent-acp"), "#!/bin/sh\nexit 1\n"
	if err := os.WriteFile(adapter, []byte(adapterSource), 0o500); err != nil {
		t.Fatal(err)
	}
	native := adapterLaunch{
		Program: adapter, Version: "fixture",
		Members: map[string][32]byte{adapter: sha256.Sum256([]byte(adapterSource)), program: sha256.Sum256([]byte(source))},
	}
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_ClaimTask{ClaimTask: &linkv1.ClaimTaskResult{Task: &linkv1.ReadTaskResult{
			Task: &linkv1.TaskSummary{TaskId: "task-1", Label: "1.1", State: linkv1.TaskState_TASK_STATE_CLAIMED}}}}},
	}}
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 1, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Tools = caller
		o.toolsSocket = shortRunnerSocket(t)
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "worker"), "Claim task 1.1"
	request.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	withTools(request)
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	waitRow(t, f, "READY", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY))

	home, err := agentHarnessHome(f.root, runnerAgent)
	if err != nil {
		t.Fatal(err)
	}
	var seen struct {
		Servers []string
		Tools   []string
		Allowed *string
		Claim   *struct {
			IsError bool `json:"isError"`
			Content []struct{ Text string }
		}
		Error *string
	}
	data, err := os.ReadFile(filepath.Join(home, "fake-tools.json"))
	if err != nil || json.Unmarshal(data, &seen) != nil {
		t.Fatalf("the program's record of its tools is %s (%v)", data, err)
	}
	if seen.Error != nil || !slices.Equal(seen.Servers, []string{"lgtm"}) || !slices.Equal(seen.Tools, wantWorkerTools) ||
		seen.Allowed == nil || *seen.Allowed != "mcp__lgtm" {
		t.Fatalf("the interactive worker saw %s, want the server lgtm with the tools %q", data, wantWorkerTools)
	}
	if seen.Claim == nil || seen.Claim.IsError || len(seen.Claim.Content) == 0 || !strings.Contains(seen.Claim.Content[0].Text, `"state":"claimed"`) {
		t.Fatalf("claim_task answered %s", data)
	}
	calls := caller.recorded()
	if len(calls) != 1 || calls[0].GetClaimTask().GetTaskId() != "task-1" || calls[0].GetAgentId() != runnerAgent ||
		calls[0].GetStartId() != runnerStart {
		t.Fatalf("the link received %v, want the interactive worker's claim of task-1", calls)
	}

	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
}
