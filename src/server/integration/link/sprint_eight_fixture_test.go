package linktest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of sprint 8 run a Codex lead on the fixture of sprint 7. The stand-in plays
// the pinned Codex adapter 2.12.1 for a start whose harness is codex: it starts the tool server as
// Codex 0.172.0 does, with an empty environment and each value taken as it is, and it reports and
// asks to approve a call of an MCP tool in the adapter's frames. The machine finds Codex through a
// small program codex on its search path, which answers the version that the scan reads.

const sprintEightCodexVersion = "codex-cli 0.172.0"

// sprintEightCodexModes are the four modes that the Codex adapter offers and the levels use.
var sprintEightCodexModes = []itemSevenOption{{"read-only", "Read-only"}, {"workspace-write", "Workspace access"},
	{"agent", "Auto review"}, {"agent-full-access", "Full access"}}

// sprintEightCodexOptions are the options of a Codex session, with the models and efforts of the
// fixture's description.
func sprintEightCodexOptions() []map[string]any {
	session := modelPolicySession()
	session.modes = sprintEightCodexModes
	return session.config("read-only", session.models[0].id, session.efforts[0].id, session.efforts)
}

type sprintEightFixture struct {
	*sprintSevenFixture
}

// newSprintEightFixture starts the fixture of sprint 7, lets the machine find Codex, and waits until
// the server holds a signed-in description of Codex.
func newSprintEightFixture(t *testing.T) *sprintEightFixture {
	t.Helper()
	return newSprintEightWithOptions(t, lifecycleOptions{})
}

func newSprintEightWithOptions(t *testing.T, opts lifecycleOptions) *sprintEightFixture {
	t.Helper()
	f := &sprintEightFixture{sprintSevenFixture: newSprintSevenFixture(t, opts)}
	life := f.sprintSixFixture.lifecycleFixture
	life.mu.Lock()
	life.scenario = f.scenario
	life.mu.Unlock()

	// The description probe offers the modes of both harnesses. Each description keeps its own.
	describe := f.standIn("describe")
	describe.SessionID, describe.Journal = sprintSixDescribe, ""
	session := modelPolicySession()
	session.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	describe.Options = session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)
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
	waitFor(t, sprintSixWait, "a signed-in description of Codex", func() bool {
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
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetRunnerId() == f.id && choice.GetHarness() == "codex" && choice.GetDescription().GetSignedIn()
		})
	})
	return f
}

// scenario writes the configuration of sprint 7, and makes the stand-in play Codex for a Codex start.
func (f *sprintEightFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	body := f.sprintSevenFixture.scenario(id, start)
	if start.GetHarness() != "codex" {
		return body
	}
	var config map[string]any
	if json.Unmarshal(body, &config) != nil {
		panic("the stand-in configuration cannot be decoded")
	}
	config["codex"], config["options"] = true, sprintEightCodexOptions()
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// createCodexLead creates a project whose lead runs on Codex, and returns the lead and its start.
func (f *sprintEightFixture) createCodexLead(t *testing.T, goal string) (agentID, startID string) {
	t.Helper()
	f.prepareProjectAccounts(t, false)
	model := "gpt-6.1-sol"
	waitFor(t, sprintSixWait, "the machine to accept the Codex project", func() bool {
		req := connect.NewRequest(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: f.repositoryID, Goal: goal, Harness: "codex", ModelId: &model})
		req.Header().Set("Lgtm-Request-Key", newPairedID())
		reply, err := f.projects.CreateProject(t.Context(), req)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a Codex lead that should start (%s).", connect.CodeOf(err))
		}
		agentID = reply.Msg.GetLeadAgentId()
		return true
	})
	waitFor(t, 10*time.Second, "the Codex lead's bound start", func() bool {
		startID = scalar[string](t, f.db, "SELECT coalesce((SELECT start_id FROM agents WHERE id=$1), '')", agentID)
		return startID != ""
	})
	return agentID, startID
}

// sprintEightCodexOpening checks the request that opened a Codex lead's session: no option of
// Claude Code and no MCP server. Since issue 1861, the adapter's CODEX_CONFIG holds the server lgtm
// with the ticket's value, and the stand-in starts it from there, as the pinned adapter passes
// that configuration on.
func sprintEightCodexOpening(t *testing.T, journal []sprintSixFrame, launch sprintSevenLaunch) {
	t.Helper()
	opening := sprintSevenOpening(t, journal)
	var params struct {
		Meta       json.RawMessage `json:"_meta"`
		MCPServers []struct {
			Name    string   `json:"name"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Env     []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"env"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(opening.Params, &params) != nil {
		t.Fatal("The Codex lead's opening request is not an object.")
	}
	if params.Meta != nil {
		t.Fatal("The Codex lead's opening request carried options of Claude Code.")
	}
	if len(params.MCPServers) != 0 {
		t.Fatal("The Codex lead's session named an MCP server, whose time limit the pinned adapter cannot pass on.")
	}
	if len(launch.Args) != 2 || launch.Args[0] != "tools" || len(launch.Env) != 1 ||
		!strings.HasPrefix(launch.Env[0], "LGTM_TOOLS_TICKET=") {
		t.Fatal("The Codex lead's configuration did not give the one server lgtm with the variable of its secret.")
	}
	ticket := strings.TrimPrefix(launch.Env[0], "LGTM_TOOLS_TICKET=")
	if len(ticket) != 64 || strings.Trim(ticket, "0123456789abcdef") != "" {
		t.Fatal("The Codex lead's server lgtm did not carry the ticket's value, which Codex needs because it expands no reference.")
	}
}

// startSprintEightDriver starts the stand-in as Codex with the configuration of sprint 7 and the
// environment env. It follows startSprintSevenDriver, which writes no Codex switch.
func startSprintEightDriver(t *testing.T, standIn string, config sprintSevenConfig, env []string) *sprintSixDriver {
	t.Helper()
	dir := t.TempDir()
	d := &sprintSixDriver{t: t, lines: make(chan []byte, 64), done: make(chan struct{}),
		marks: filepath.Join(dir, "mark-"), config: filepath.Join(dir, "config.json")}
	config.Marks, config.Journal = d.marks, filepath.Join(dir, "journal")
	var fields map[string]any
	body, err := json.Marshal(config)
	if err == nil {
		err = json.Unmarshal(body, &fields)
	}
	if err == nil {
		fields["codex"] = true
		body, err = json.Marshal(fields)
	}
	if err != nil || os.WriteFile(d.config, body, 0o600) != nil {
		t.Fatal("Could not write the configuration of the stand-in.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, standIn, d.config)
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

// checkSprintEightStandIn proves the stand-in's Codex frames, so that a paired check that fails names
// the product and not the stand-in. It needs no database.
func checkSprintEightStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	config := sprintSevenControlConfig([]sprintSevenAction{
		{Call: &sprintSevenCall{Tool: "echo", Arguments: map[string]any{"x": "one"}, Result: "refused"}},
		{Call: &sprintSevenCall{Tool: "echo", Arguments: map[string]any{"x": "two"}, Result: "allowed"}},
	})
	config.AskTools = true
	d := startSprintEightDriver(t, standIn, config, []string{"STAND_IN_SOURCE=expanded-secret", "HOME=/nonexistent"})
	params := map[string]any{"cwd": "/", "mcpServers": []any{map[string]any{"name": "lgtm", "command": standIn, "args": []string{"--mcp-echo"},
		"env": []map[string]string{{"name": "STAND_IN_SECRET", "value": "${STAND_IN_SOURCE}"}}}}}
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	d.result(d.send("session/new", params), new(json.RawMessage))
	id := d.prompt("goal")
	for _, answer := range []string{"cancel", "allow_once"} {
		started := d.toolUpdate(t, "tool_call", "in_progress")
		if !bytes.Contains(started.raw, []byte(`"kind":"execute","title":"mcp.lgtm.echo","status":"in_progress","rawInput":{"server":"lgtm","tool":"echo","arguments":`)) ||
			!bytes.HasSuffix(bytes.TrimSpace(started.raw), []byte(`"_meta":{"is_mcp_tool_call":true}}}}`)) {
			t.Fatalf("The tool call %s is not in the shape of the Codex adapter.", started.raw)
		}
		request := receive(t, d.lines, "the permission request of the stand-in")
		var asked struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ToolCall json.RawMessage `json:"toolCall"`
				Meta     struct {
					Approval bool `json:"is_mcp_tool_approval"`
				} `json:"_meta"`
				Options []struct {
					OptionID string `json:"optionId"`
					Kind     string `json:"kind"`
				} `json:"options"`
			} `json:"params"`
		}
		if json.Unmarshal(request, &asked) != nil || asked.Method != "session/request_permission" || !asked.Params.Meta.Approval ||
			!bytes.HasPrefix(asked.Params.ToolCall, []byte(`{"toolCallId":`)) || !bytes.HasSuffix(asked.Params.ToolCall, []byte(`,"kind":"execute","status":"pending"}`)) ||
			len(asked.Params.Options) != 2 || asked.Params.Options[0].OptionID != "allow_once" || asked.Params.Options[1].Kind != "reject_once" {
			t.Fatalf("The stand-in did not ask as the Codex adapter does: %s", request)
		}
		d.notify(map[string]any{"jsonrpc": "2.0", "id": asked.ID,
			"result": map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": answer}}})
		if answer == "cancel" {
			d.toolUpdate(t, "tool_call_update", "failed")
			continue
		}
		d.toolUpdate(t, "tool_call_update", "in_progress")
		ended := d.toolUpdate(t, "tool_call_update", "completed")
		if !bytes.Contains(ended.raw, []byte(`"rawOutput":{"result":`)) || !bytes.Contains(ended.raw, []byte(`\"secret\":\"${STAND_IN_SOURCE}\"`)) {
			t.Fatalf("The tool server did not receive the value as it is, or the end is not in the adapter's shape: %s", ended.raw)
		}
	}
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the asked calls did not end.")
	}
	refused := readSprintSevenFile[sprintSevenRecord](t, d.marks+"refused")
	allowed := readSprintSevenFile[sprintSevenRecord](t, d.marks+"allowed")
	if !refused.Asked || refused.Permission != "cancel" || refused.Result != nil || !allowed.Asked || allowed.Permission != "allow_once" || !allowed.succeeded() {
		t.Fatal("The records of the Codex calls do not hold their answers.")
	}
	launch := readSprintSevenFile[sprintSevenLaunch](t, d.marks+"mcp-lgtm.json")
	if !slices.Equal(launch.Env, []string{"STAND_IN_SECRET=${STAND_IN_SOURCE}"}) {
		t.Fatal("The stand-in expanded a reference, which Codex does not.")
	}
}
