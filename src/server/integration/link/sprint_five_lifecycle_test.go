package linktest

// Item 3 of the plan go-s5-stack-checks proves real teardown, stop retries and
// runner death on the real server, the real runner and the scripted agent.
// The controls under "Control" run today. Each paired scenario stops at one
// marked skip until the parts it waits for land in the joint revision 3 candidate.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	// lifecycleProcessVariable names the private input file of the real-runner subprocess.
	lifecycleProcessVariable = "LGTM_S5_CLIENT_PROCESS"

	lifecycleAfterGuardSpawn  = "after-guard-spawn"
	lifecycleStopLatched      = "stop-latched"
	lifecyclePromptWrite      = "before-prompt-write"
	lifecycleBeforeStarted    = "before-agent-started-buffered"
	lifecycleAfterStarted     = "after-agent-started-buffered"
	lifecycleBeforeTeardown   = "before-startup-teardown"
	lifecycleBeforeRelease    = "before-release-buffered"
	lifecycleAfterRelease     = "after-release-buffered"
	lifecycleBeforeFirstDial  = "before-first-dial"
	lifecycleOutputAccepted   = "output-accepted"
	lifecycleOutputBackoff    = "output-backpressured"
	lifecycleGuardedPhase     = "guarded"
	lifecycleStartCommandKind = "start_agent"
	lifecycleStopCommandKind  = "stop_agent"

	// The design fixes ten seconds of wall-clock grace from delivery of the cancel frame.
	lifecycleCancelGrace = 10 * time.Second
	// The bounded scheduling margin. The marker of delivery is seen at most one poll late.
	lifecycleGraceEarly = 500 * time.Millisecond
	lifecycleGraceLate  = 3 * time.Second
	// The rule of eight minutes of the Agents part. Its sweep runs every thirty seconds in production.
	// The cases that wait for the sweep set a short interval through servertest.Options.Limits.
	lifecycleStartLimit = 8 * time.Minute
	lifecycleShortSweep = time.Second
	// lifecycleShortStart is the short lifetime of a lead's start (production five minutes) for the unsent start.
	lifecycleShortStart = 3 * time.Second
	// lifecycleShortStop is the short lifetime of a stop (production two minutes) for the expired stop.
	lifecycleShortStop = 4 * time.Second

	// The saturated prefix of 96 kibibytes exceeds the 48-kibibyte buffer and what
	// the runner accepts before it parks, about 70 kibibytes. The unread remainder
	// must fit the agent's output pipe, or the script never reaches its cancel step.
	// A Linux pipe has 16 page slots, and frames of about 4,260 bytes use three slots
	// for every two writes, so it holds about 45 kibibytes of them, not 64. The
	// remainder of about 27 kibibytes leaves the script free to reach its cancel step
	// while the reader is parked.
	lifecycleFullFrames     = 24
	lifecycleFullFrameBytes = 4 << 10

	// The answer ends in an emoji, which only a raw key can begin with, by a chance of 2^-32, so that
	// the output filter does not hold its end while the agent keeps working (issue 1836).
	lifecycleAnswer       = "working on the lifecycle goal\U0001F600"
	lifecycleSessionError = "Fixture session setup failed."
)

// lifecycleReleaseKinds are the two reports that end a reservation.
var lifecycleReleaseKinds = []string{"agent_ended", "agent_start_failed"}

func TestSprintFiveRunnerProcess(t *testing.T) {
	t.Parallel()
	if input := os.Getenv(lifecycleProcessVariable); input != "" {
		// The subprocess runs the real runner and leaves without the test framework's output.
		os.Exit(runLifecycleRunnerProcess(input))
	}
	t.Run("Control", func(t *testing.T) {
		t.Parallel()
		t.Run("FileGate", testLifecycleFileGateControl)
		t.Run("Launch", testLifecycleLaunchControl)
	})
}

// This group of 15 paired cases took 24 to 52 seconds alone with the race detector on 2026-11-29, four cases at a
// time (pairedParallel). Its longest case took 19 seconds. ExpiredStop uses short limits of the stop and the sweep.
func TestSprintFiveTermination(t *testing.T) {
	t.Parallel()
	t.Run("Control", func(t *testing.T) {
		t.Parallel()
		t.Run("Scripts", parallel(testLifecycleScriptControl))
		t.Run("Upstream", parallel(testLifecycleUpstreamControl))
		t.Run("ReportHold", parallel(testLifecycleReportHoldControl))
	})
	t.Run("CancelIgnored", parallel(testLifecycleCancelIgnored))
	t.Run("StopWithChild", parallel(testLifecycleStopWithChild))
	t.Run("CancelIgnoredWhileFull", parallel(testLifecycleCancelIgnoredWhileFull))
	t.Run("StopDuringStart", parallel(testLifecycleStopDuringStart))
	t.Run("StopOffline", parallel(testLifecycleStopOffline))
	t.Run("StartupFailureWithChild", parallel(testLifecycleStartupFailureWithChild))
	t.Run("ExpiredStop", parallel(testLifecycleExpiredStop))
	t.Run("RemoveWorkingMachine", parallel(testLifecycleRemoveWorkingMachine))
}

// This group took 25 seconds alone with the race detector on 2026-11-29, four cases at a time (pairedParallel). Its
// longest case, StartTimeoutUnsent, took 16 seconds with a start lifetime of three seconds and a sweep of one second.
func TestSprintFiveRunnerRestart(t *testing.T) {
	t.Parallel()
	t.Run("Running", func(t *testing.T) { t.Parallel(); testLifecycleRestart(t, "") })
	t.Run("BeforeStartedBuffer", func(t *testing.T) { t.Parallel(); testLifecycleRestart(t, lifecycleBeforeStarted) })
	t.Run("AfterStartedBuffer", func(t *testing.T) { t.Parallel(); testLifecycleRestart(t, lifecycleAfterStarted) })
	t.Run("StartNotSent", parallel(testLifecycleStartNotSent))
	t.Run("StartTimeoutUnsent", func(t *testing.T) { t.Parallel(); testLifecycleStartTimeout(t, false) })
	t.Run("StartTimeoutRetained", func(t *testing.T) { t.Parallel(); testLifecycleStartTimeout(t, true) })
}

// The scenarios of item 3, in the Runner's grammar.

type lifecycleKind int

const (
	// lifecycleRunning answers once and stays alive with its passive child.
	lifecycleRunning lifecycleKind = iota
	// lifecycleIgnoresCancel answers, records delivery of the cancel frame and never ends the turn.
	lifecycleIgnoresCancel
	// lifecycleFillsThenIgnoresCancel writes the saturated prefix after a release, then ignores the cancel.
	lifecycleFillsThenIgnoresCancel
	// lifecycleFailsSession creates its child, then fails session setup.
	lifecycleFailsSession
)

// sprintFiveSessionNew holds the parameters of session/new that the runner sends
// for a clean session in the checkout (decision 38). The drivers send the same.
//
// Since sprint 7, a start may carry the hash of its role instructions. The agent supervisor then adds the
// instructions to Claude Code's system prompt, so the parameters for such a start carry them too.
//
// Since stage 2, part 10, every start of Claude Code carries the hash of its agent files, because
// its settings.json is composed even when no level holds a document (rule 19). The session then
// reads the source user, the agent's own harness folder, and no other source (rule 26).
//
// Since 2026-12-25, a start at the level Read only takes the two plan mode tools from Claude Code.
func sprintFiveSessionNew(checkout string, starts ...*linkv1.StartAgent) map[string]any {
	meta := map[string]any{"claudeCode": map[string]any{
		"options": map[string]any{
			"settingSources": []any{}, "strictMcpConfig": true,
			"disallowedTools": []string{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage"},
			"settings": map[string]any{
				"disableRemoteControl": true, "remoteControlAtStartup": false,
				"disableClaudeAiConnectors": true, "autoMemoryEnabled": false,
				"syncClaudeAiSkills": false, "syncClaudeAiPlugins": false,
			},
		},
		"emitRawSDKMessages": []any{map[string]any{"type": "system", "subtype": "init"}, map[string]any{"type": "system", "subtype": "task_started"}},
	}}
	for _, start := range starts {
		if digest := start.GetInstructionsSha256(); len(digest) != 0 {
			meta["systemPrompt"] = map[string]any{"append": sprintFiveInstructions(digest) + "\n\n" + runnertest.ToolGuide(start)}
		}
		if len(start.GetFilesSha256()) != 0 {
			meta["claudeCode"].(map[string]any)["options"].(map[string]any)["settingSources"] = []any{"user"}
		}
		if start.GetHarness() == "claude" && start.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			meta["claudeCode"].(map[string]any)["options"].(map[string]any)["disallowedTools"] = []any{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage", "ExitPlanMode", "EnterPlanMode"}
		}
	}
	return map[string]any{"cwd": checkout, "mcpServers": []any{}, "_meta": meta}
}

// sprintFiveLeadName is the name that CreateProject gives the lead of a work project.
const sprintFiveLeadName = "Project lead"

// sprintFiveRepositoryAgentName is the name that CreateProject gives the lead of a repository project.
const sprintFiveRepositoryAgentName = "Repository agent"

// sprintFiveUnmatchedInstructions is the expected text when no shipped role file composes the
// start's hash. No runner sends it, so the scripted agent refuses the session.
const sprintFiveUnmatchedInstructions = "No shipped role file composes the instructions hash of this start."

// sprintFiveShippedRoles holds the server's shipped role files, read once.
var sprintFiveShippedRoles = sync.OnceValue(func() [][]byte {
	folder := filepath.Join("..", "..", "..", "server", "internal", "teams", "roles", "shipped")
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var bodies [][]byte
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if body, err := os.ReadFile(filepath.Join(folder, entry.Name())); err == nil {
			bodies = append(bodies, body)
		}
	}
	return bodies
})

// sprintFiveInstructions returns the role instructions whose SHA-256 is the start's. As
// sprintSevenInstructions does, it finds the text by its hash: the server composes one fixed line
// that names the agent, then the role's file, and the scripted agent must know the text before
// the session opens.
func sprintFiveInstructions(digest []byte) string {
	for _, body := range sprintFiveShippedRoles() {
		// Since stage 1, part 5, the lead of a repository project is called the repository agent.
		for _, name := range []string{sprintFiveLeadName, sprintFiveRepositoryAgentName} {
			text := "LGTM Studio calls you " + name + ".\n\n" + string(body)
			if sum := sha256.Sum256([]byte(text)); bytes.Equal(sum[:], digest) {
				return text
			}
		}
	}
	return sprintFiveUnmatchedInstructions
}

// sprintFiveStartScript returns a start's script whose session/new expectation is what the
// agent supervisor of the runner of opts sends for that start. The scenarios that are built from a
// checkout alone then expect what sprint 7 adds: the start's role instructions, and for a start
// that the server offers tools to, the tool server lgtm with the rule that allows its tools. The
// tool server is the runner's helper with the socket that the agent's keeper made, and the
// adapter receives the start's ticket through the environment. A start with a worktree branch
// opens its session in its worktree. Since stage 2, part 8, every session except one of Codex also names the agent's
// folder of attached files, attachments/<agent> in the runner's state folder, as its additional
// directory. A script without a session/new expectation is unchanged.
func sprintFiveStartScript(script []byte, start *linkv1.StartAgent, opts runnertest.Options) []byte {
	var scenario map[string]json.RawMessage
	var steps []map[string]json.RawMessage
	if json.Unmarshal(script, &scenario) != nil || json.Unmarshal(scenario["steps"], &steps) != nil {
		return script
	}
	for _, step := range steps {
		var method string
		var params struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal(step["expect_method"], &method) != nil || method != "session/new" ||
			json.Unmarshal(step["expect_params"], &params) != nil {
			continue
		}
		want := sprintFiveSessionNew(sprintFiveSessionFolder(params.CWD, start, opts), start)
		if start.GetHarness() != "codex" {
			want["additionalDirectories"] = []any{filepath.Join(opts.StateDir, "attachments", start.GetAgentId())}
		}
		if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED {
			var helper string
			if opts.Runner != nil {
				helper = opts.Runner.HelperExecutable
			}
			want["mcpServers"] = []any{map[string]any{
				"name": "lgtm", "command": helper,
				"args": []any{"tools", map[string]any{"$match": sprintFiveKeeperToolsSocket}},
				"env":  []any{map[string]any{"name": "LGTM_TOOLS_TICKET", "value": "${LGTM_TOOLS_TICKET}"}},
			}}
			options := want["_meta"].(map[string]any)["claudeCode"].(map[string]any)["options"].(map[string]any)
			options["allowedTools"] = []any{"mcp__lgtm"}
		}
		expected, err := json.Marshal(want)
		if err != nil {
			return script
		}
		step["expect_params"] = expected
	}
	encoded, err := json.Marshal(steps)
	if err != nil {
		return script
	}
	scenario["steps"] = encoded
	updated, err := json.Marshal(scenario)
	if err != nil {
		return script
	}
	return updated
}

// sprintFiveKeeperToolsSocket matches the tools socket of an agent's keeper. Since stage 1, part 1
// (s1-surv-C1), every agent runs in a keeper, and the keeper serves the tools on the socket t.sock
// in a private folder lgtm-k with a random suffix, outside the state folder, to keep the path short.
const sprintFiveKeeperToolsSocket = `/.+/lgtm-k[0-9]+/t\.sock`

// sprintFiveSessionFolder returns the folder in which the agent supervisor opens the session of start. A
// start with a worktree branch works in the folder named after its agent in the folder worktrees
// of the runner's repositories folder, the design of stage 1, part 5 (s1-repo-S1 and s1-repo-S2:
// a work project's lead works in a new worktree on the project's branch). Any other start works
// in checkout. The repositories folder is the one of the runner's settings, and otherwise the
// runner's default: the folder studio-test in the runner's home, or lgtm/repositories when that
// folder of an earlier install exists.
func sprintFiveSessionFolder(checkout string, start *linkv1.StartAgent, opts runnertest.Options) string {
	if start.WorktreeBranch == nil {
		return checkout
	}
	var root string
	if opts.Getenv != nil && filepath.IsAbs(opts.Getenv("HOME")) {
		root = filepath.Join(opts.Getenv("HOME"), "studio-test")
		if legacy := filepath.Join(opts.Getenv("HOME"), "lgtm", "repositories"); isFolder(legacy) {
			root = legacy
		}
	}
	body, err := os.ReadFile(filepath.Join(opts.StateDir, "settings.json"))
	var settings struct {
		Root string `json:"repositories_folder"`
	}
	if err == nil && json.Unmarshal(body, &settings) == nil && settings.Root != "" {
		root = settings.Root
	}
	if root == "" {
		return checkout
	}
	// The runner resolves the folder. A folder that does not exist yet keeps its name.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	return filepath.Join(root, "worktrees", start.GetAgentId())
}

// requireSprintFiveStartReport checks the start report that the scripted agent
// sends after each prompt of a session that asked for it (decision 41).
func requireSprintFiveStartReport(t *testing.T, method, session string, message json.RawMessage, wantSession, checkout string) {
	t.Helper()
	var report struct {
		Type       string            `json:"type"`
		Subtype    string            `json:"subtype"`
		CWD        string            `json:"cwd"`
		MCPServers []json.RawMessage `json:"mcp_servers"`
		Plugins    []json.RawMessage `json:"plugins"`
		Skills     []string          `json:"skills"`
	}
	if method != "_claude/sdkMessage" || session != wantSession || json.Unmarshal(message, &report) != nil ||
		report.Type != "system" || report.Subtype != "init" || report.CWD != checkout ||
		report.MCPServers == nil || len(report.MCPServers) != 0 || report.Plugins == nil || len(report.Plugins) != 0 ||
		report.Skills == nil || len(report.Skills) != 0 {
		t.Fatal("The scripted agent did not send a clean start report for the checkout after the prompt.")
	}
}

// requireSprintFiveRawStartReport checks a start report whose parameters are still raw.
func requireSprintFiveRawStartReport(t *testing.T, method string, params json.RawMessage, wantSession, checkout string) {
	t.Helper()
	var report struct {
		SessionID string          `json:"sessionId"`
		Message   json.RawMessage `json:"message"`
	}
	if json.Unmarshal(params, &report) != nil {
		t.Fatal("The scripted agent sent a start report without parameters.")
	}
	requireSprintFiveStartReport(t, method, report.SessionID, report.Message, wantSession, checkout)
}

// The scripted probe reports efforts only for its default model.
func lifecycleSession() itemSevenSession {
	session := modelPolicySession()
	session.models = session.models[:1]
	return session
}

// lifecycleScript opens the session in the exact checkout with the requested
// choices, as the scenario of item 7 does, and spawns the passive child first.
func lifecycleScript(start *linkv1.StartAgent, marker func(string) string, failSession bool) *itemSevenScript {
	session := lifecycleSession()
	mode := itemSevenPermissionMode(start.GetPermissionLevel())
	model, effort := session.models[0].id, session.efforts[0].id
	script := new(itemSevenScript)
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.expect("session/new", sprintFiveSessionNew(start.GetResolvedPath(), start))
	script.step("spawn_child", marker("child.json"))
	script.step("mark_file", marker("session-open"))
	if failSession {
		script.steps = append(script.steps, map[string]any{
			"write_frame":           map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": -32603, "message": lifecycleSessionError}},
			"reply_to_last_request": true,
		})
		return script
	}
	script.reply(map[string]any{"sessionId": itemSevenSessionID, "configOptions": session.config(session.modes[0].id, model, effort, session.efforts)})
	set := func(configID, value string) {
		script.expect("session/set_config_option", map[string]string{"sessionId": itemSevenSessionID, "configId": configID, "value": value})
	}
	set("mode", mode)
	script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	if start.ModelId != nil {
		model = start.GetModelId()
		set("model", model)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	if start.EffortId != nil {
		effort = start.GetEffortId()
		set("effort", effort)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	script.expect("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": start.GetGoal()}}})
	script.step("mark_file", marker("goal-read"))
	return script
}

// lifecycleText writes one text update as ordered raw JSON. The runner's preflight reads the
// method, the session, the update kind and the content type before the text, so the frame
// cannot go through a Go map, whose keys json.Marshal sorts.
func lifecycleText(script *itemSevenScript, text string) {
	encoded, err := json.Marshal(text)
	session, sessionErr := json.Marshal(itemSevenSessionID)
	if err != nil || sessionErr != nil {
		panic("the fixture text cannot be encoded")
	}
	script.step("write_frame", json.RawMessage(fmt.Sprintf(
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%s,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%s}}}}`,
		session, encoded)))
}

func lifecycleFullPrefix() []string {
	frames := make([]string, lifecycleFullFrames)
	for i := range frames {
		label := fmt.Sprintf("[%02d]", i)
		frames[i] = label + strings.Repeat(string(rune('f'+i%18)), lifecycleFullFrameBytes-len(label))
	}
	return frames
}

func lifecycleScenario(kind lifecycleKind, start *linkv1.StartAgent, marker func(string) string) []byte {
	script := lifecycleScript(start, marker, kind == lifecycleFailsSession)
	switch kind {
	case lifecycleRunning:
		lifecycleText(script, lifecycleAnswer)
		script.step("mark_file", marker("answered"))
	case lifecycleIgnoresCancel:
		lifecycleText(script, lifecycleAnswer)
		script.step("mark_file", marker("answered"))
		script.expect("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
		script.step("mark_file", marker("cancel-received"))
	case lifecycleFillsThenIgnoresCancel:
		script.step("wait_file", marker("release-output"))
		for _, frame := range lifecycleFullPrefix() {
			lifecycleText(script, frame)
		}
		script.step("mark_file", marker("prefix-written"))
		script.expect("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
		script.step("mark_file", marker("cancel-received"))
	case lifecycleFailsSession:
	}
	// No step writes this marker, so the agent stays until its group ends.
	script.step("wait_file", marker("never"))
	return script.encode()
}

// lifecycleDriver plays the runner's side of a scenario for the script control.
// The agent leads its own process group, and only that verified group is signalled.
type lifecycleDriver struct {
	t      *testing.T
	stdin  io.WriteCloser
	frames chan json.RawMessage
	done   chan struct{}
	pid    int
	next   int
}

func startLifecycleDriver(t *testing.T, agent, scenario, dir string) *lifecycleDriver {
	t.Helper()
	cmd := exec.Command(agent, scenario)
	cmd.Dir = dir
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent input.")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent output.")
	}
	if cmd.Start() != nil {
		t.Fatal("Could not start the scripted agent.")
	}
	d := &lifecycleDriver{t: t, stdin: stdin, frames: make(chan json.RawMessage, 512), done: make(chan struct{}), pid: cmd.Process.Pid}
	go func() {
		defer close(d.done)
		decoder := json.NewDecoder(stdout)
		for {
			var raw json.RawMessage
			if decoder.Decode(&raw) != nil {
				break
			}
			d.frames <- raw
		}
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		// The group was created for this agent by this driver.
		if d.pid > 1 && d.pid != unix.Getpgrp() {
			_ = unix.Kill(-d.pid, unix.SIGKILL)
		}
		receive(t, d.done, "the scripted agent to exit")
	})
	return d
}

func (d *lifecycleDriver) frame() itemSevenFrame {
	d.t.Helper()
	var frame itemSevenFrame
	if raw := receive(d.t, d.frames, "the next scripted frame"); json.Unmarshal(raw, &frame) != nil {
		d.t.Fatal("The scripted agent did not emit a valid frame.")
	}
	return frame
}

func (d *lifecycleDriver) write(method string, params any) string {
	d.t.Helper()
	d.next++
	id := fmt.Sprintf("driver-%d", d.next)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		d.t.Fatal("Could not encode the driver request.")
	}
	if _, err := d.stdin.Write(append(body, '\n')); err != nil {
		d.t.Fatal("Could not write the driver request.")
	}
	return id
}

func (d *lifecycleDriver) call(method string, params any) itemSevenFrame {
	d.t.Helper()
	id := d.write(method, params)
	reply := d.frame()
	var got string
	if json.Unmarshal(reply.ID, &got) != nil || got != id || reply.Method != "" {
		d.t.Fatalf("The scripted agent did not answer %s with its identifier.", method)
	}
	return reply
}

// handshake opens the session and writes the goal without waiting for the end of the turn.
func (d *lifecycleDriver) handshake(start *linkv1.StartAgent) {
	d.t.Helper()
	d.call("initialize", map[string]int{"protocolVersion": 1})
	d.call("session/new", sprintFiveSessionNew(start.GetResolvedPath(), start))
	d.call("session/set_config_option", map[string]string{
		"sessionId": itemSevenSessionID, "configId": "mode", "value": itemSevenPermissionMode(start.GetPermissionLevel())})
	d.write("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": start.GetGoal()}}})
	d.startReport(start.GetResolvedPath())
}

// startReport reads the start report that follows each prompt (decision 41).
func (d *lifecycleDriver) startReport(checkout string) {
	d.t.Helper()
	frame := d.frame()
	requireSprintFiveRawStartReport(d.t, frame.Method, frame.Params, itemSevenSessionID, checkout)
}

func (d *lifecycleDriver) chunk() string {
	d.t.Helper()
	frame := d.frame()
	var params struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if frame.Method != "session/update" || frame.ID != nil || json.Unmarshal(frame.Params, &params) != nil ||
		params.SessionID != itemSevenSessionID || params.Update.Kind != "agent_message_chunk" {
		d.t.Fatal("The agent did not emit an answer chunk.")
	}
	return params.Update.Content.Text
}

// silent requires that the agent writes nothing and stays alive for a short window.
func (d *lifecycleDriver) silent(what string) {
	d.t.Helper()
	select {
	case <-d.frames:
		d.t.Fatalf("The scripted agent wrote a frame %s.", what)
	case <-d.done:
		d.t.Fatalf("The scripted agent exited %s.", what)
	case <-time.After(300 * time.Millisecond):
	}
}

// killGroup ends the agent's group after verifying that the passive child shares it.
func (d *lifecycleDriver) killGroup(group sprintFiveGroup) {
	d.t.Helper()
	if group.PGID != d.pid || d.pid == unix.Getpgrp() {
		d.t.Fatal("The passive child did not record the group that the driver created.")
	}
	if unix.Kill(-d.pid, unix.SIGKILL) != nil {
		d.t.Fatal("Could not signal the scripted agent's group.")
	}
	receive(d.t, d.done, "the scripted agent to exit with its group")
	waitFor(d.t, 10*time.Second, "the passive child to end with its group", func() bool {
		return !sprintFiveGroupAlive(group.PGID)
	})
}

func lifecycleMarkerPath(markers string) func(string) string {
	return func(name string) string { return filepath.Join(markers, name) }
}

func waitLifecycleFile(t *testing.T, path, what string) {
	t.Helper()
	waitFor(t, 10*time.Second, what, func() bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

func lifecycleFileAbsent(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

func testLifecycleScriptControl(t *testing.T) {
	agent := buildItemSevenAgent(t, t.TempDir())
	for _, tc := range []struct {
		name string
		kind lifecycleKind
	}{
		{"Running", lifecycleRunning},
		{"IgnoresCancel", lifecycleIgnoresCancel},
		{"FillsThenIgnoresCancel", lifecycleFillsThenIgnoresCancel},
		{"FailsSession", lifecycleFailsSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (agent).
			checkout, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			markers := t.TempDir()
			marker := lifecycleMarkerPath(markers)
			start := &linkv1.StartAgent{AgentId: newPairedID(), Harness: "claude", ResolvedPath: checkout,
				PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, Goal: "paired lifecycle goal"}
			path := filepath.Join(t.TempDir(), "start.json")
			if os.WriteFile(path, lifecycleScenario(tc.kind, start, marker), 0o600) != nil {
				t.Fatal("Could not write the lifecycle scenario.")
			}
			d := startLifecycleDriver(t, agent, path, checkout)

			if tc.kind == lifecycleFailsSession {
				d.call("initialize", map[string]int{"protocolVersion": 1})
				id := d.write("session/new", sprintFiveSessionNew(checkout))
				reply := d.frame()
				var failure struct {
					Message string `json:"message"`
				}
				var got string
				if json.Unmarshal(reply.ID, &got) != nil || got != id || reply.Result != nil ||
					json.Unmarshal(reply.Error, &failure) != nil || failure.Message != lifecycleSessionError {
					t.Fatal("The failing scenario did not answer session setup with its error.")
				}
				waitLifecycleFile(t, marker("session-open"), "the session marker of the failing scenario")
				group := readSprintFiveGroup(t, marker("child.json"))
				if !sprintFiveGroupAlive(group.PGID) {
					t.Fatal("The failing scenario's child was not alive after the session error.")
				}
				d.silent("after its session error")
				d.killGroup(group)
				return
			}

			d.handshake(start)
			waitLifecycleFile(t, marker("goal-read"), "the scripted goal marker")
			group := readSprintFiveGroup(t, marker("child.json"))
			if !sprintFiveGroupAlive(group.PGID) || group.PID == d.pid {
				t.Fatal("The scenario did not record a passive child in a live group.")
			}
			switch tc.kind {
			case lifecycleRunning:
				if d.chunk() != lifecycleAnswer {
					t.Fatal("The running scenario did not write its answer.")
				}
				waitLifecycleFile(t, marker("answered"), "the answered marker")
				d.silent("while it should keep running")
			case lifecycleIgnoresCancel:
				if d.chunk() != lifecycleAnswer {
					t.Fatal("The cancel scenario did not write its answer.")
				}
				waitLifecycleFile(t, marker("answered"), "the answered marker")
				d.write("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
				waitLifecycleFile(t, marker("cancel-received"), "the scripted record of the cancel frame")
				d.silent("after the cancel frame, which it must ignore")
			case lifecycleFillsThenIgnoresCancel:
				d.silent("before its output was released")
				if !lifecycleFileAbsent(marker("prefix-written")) {
					t.Fatal("The saturated prefix was written before its release.")
				}
				if os.WriteFile(marker("release-output"), nil, 0o600) != nil {
					t.Fatal("Could not release the saturated prefix.")
				}
				for i, want := range lifecycleFullPrefix() {
					if d.chunk() != want {
						t.Fatalf("The saturated prefix differed at frame %d.", i+1)
					}
				}
				waitLifecycleFile(t, marker("prefix-written"), "the prefix marker")
				d.write("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
				waitLifecycleFile(t, marker("cancel-received"), "the scripted record of the cancel frame")
				d.silent("after the cancel frame, which it must ignore")
			}
			d.killGroup(group)
		})
	}
}

// The upstream observer sits between the relay and the server. It records each
// command and can delay one selected command while every other reply passes.

type lifecycleDelay struct {
	match   func(*linkv1.Command) bool
	arrived chan *linkv1.Command
	release chan struct{}
	once    sync.Once
}

func (d *lifecycleDelay) wait(t *testing.T) *linkv1.Command {
	t.Helper()
	return receive(t, d.arrived, "the selected command to reach its delay")
}

func (d *lifecycleDelay) open() { d.once.Do(func() { close(d.release) }) }

type lifecycleUpstream struct {
	mu       sync.Mutex
	commands map[string]*linkv1.Command
	delays   []*lifecycleDelay
}

func (u *lifecycleUpstream) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }

func (u *lifecycleUpstream) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func (u *lifecycleUpstream) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return &lifecycleConn{StreamingClientConn: next(ctx, spec), upstream: u, ctx: ctx,
			frames: make(chan lifecyclePumped, 64), due: make(chan *linkv1.OpenResponse, 4)}
	}
}

func (u *lifecycleUpstream) client(t *testing.T, url string) linkv1connect.LinkServiceClient {
	t.Helper()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	return linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, url, connect.WithInterceptors(u))
}

func (u *lifecycleUpstream) delay(t *testing.T, match func(*linkv1.Command) bool) *lifecycleDelay {
	t.Helper()
	d := &lifecycleDelay{match: match, arrived: make(chan *linkv1.Command, 1), release: make(chan struct{})}
	u.mu.Lock()
	u.delays = append(u.delays, d)
	u.mu.Unlock()
	t.Cleanup(d.open)
	return d
}

// take records the command and returns the first unused delay that selects it.
func (u *lifecycleUpstream) take(command *linkv1.Command) *lifecycleDelay {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.commands == nil {
		u.commands = make(map[string]*linkv1.Command)
	}
	u.commands[command.GetId()] = proto.Clone(command).(*linkv1.Command)
	for i, d := range u.delays {
		if d.match(command) {
			u.delays = slices.Delete(u.delays, i, i+1)
			return d
		}
	}
	return nil
}

func (u *lifecycleUpstream) command(id string) *linkv1.Command {
	u.mu.Lock()
	defer u.mu.Unlock()
	if command, ok := u.commands[id]; ok {
		return proto.Clone(command).(*linkv1.Command)
	}
	return nil
}

type lifecyclePumped struct {
	frame *linkv1.OpenResponse
	err   error
}

type lifecycleConn struct {
	connect.StreamingClientConn
	upstream *lifecycleUpstream
	ctx      context.Context
	start    sync.Once
	frames   chan lifecyclePumped
	due      chan *linkv1.OpenResponse
	err      error
}

func (c *lifecycleConn) pump() {
	for {
		frame := new(linkv1.OpenResponse)
		err := c.StreamingClientConn.Receive(frame)
		select {
		case c.frames <- lifecyclePumped{frame, err}:
		case <-c.ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

func (c *lifecycleConn) Receive(msg any) error {
	out, ok := msg.(*linkv1.OpenResponse)
	if !ok {
		return c.StreamingClientConn.Receive(msg)
	}
	c.start.Do(func() { go c.pump() })
	if c.err != nil {
		return c.err
	}
	for {
		select {
		case frame := <-c.due:
			proto.Reset(out)
			proto.Merge(out, frame)
			return nil
		case got := <-c.frames:
			if got.err != nil {
				c.err = got.err
				return got.err
			}
			if command := got.frame.GetCommand(); command != nil {
				if d := c.upstream.take(command); d != nil {
					d.arrived <- proto.Clone(command).(*linkv1.Command)
					go func(frame *linkv1.OpenResponse) {
						select {
						case <-d.release:
							select {
							case c.due <- frame:
							case <-c.ctx.Done():
							}
						case <-c.ctx.Done():
						}
					}(got.frame)
					continue
				}
			}
			proto.Reset(out)
			proto.Merge(out, got.frame)
			return nil
		case <-c.ctx.Done():
			return c.ctx.Err()
		}
	}
}

func lifecycleStopFor(agentID string) func(*linkv1.Command) bool {
	return func(command *linkv1.Command) bool { return command.GetStopAgent().GetAgentId() == agentID }
}

func testLifecycleUpstreamControl(t *testing.T) {
	const (
		agentID = "10000000-0000-4000-8000-000000000041"
		startID = "10000000-0000-4000-8000-000000000042"
		stopID  = "10000000-0000-4000-8000-000000000043"
		otherID = "10000000-0000-4000-8000-000000000044"
		stateID = "10000000-0000-4000-8000-000000000045"
	)
	expiry := timestamppb.New(time.Unix(1_800_000_000, 0))
	stop := &linkv1.Command{Id: stopID, Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: agentID, StartId: startID}}}
	state := &linkv1.Command{Id: stateID, Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_SetState{
		SetState: &linkv1.SetState{State: &linkv1.MachineState{Revision: 3}}}}
	other := &linkv1.Command{Id: otherID, Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: newPairedID(), StartId: newPairedID()}}}
	peer := &itemSevenWirePeer{commands: []*linkv1.Command{stop, state, other}, arrived: make(chan *linkv1.OpenRequest, 16)}
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	t.Cleanup(server.Close)

	upstream := new(lifecycleUpstream)
	held := upstream.delay(t, lifecycleStopFor(agentID))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := upstream.client(t, server.URL).Open(ctx)
	defer stream.CloseResponse()
	if stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Hello{Hello: &linkv1.Hello{LinkRevision: 3}}}) != nil {
		t.Fatal("Could not send the control Hello.")
	}
	// The relay reads its upstream stream without pause, so the control does too.
	replies := make(chan *linkv1.OpenResponse, 8)
	go func() {
		for {
			reply, err := stream.Receive()
			if err != nil {
				close(replies)
				return
			}
			replies <- reply
		}
	}()
	next := func(what string) *linkv1.OpenResponse {
		t.Helper()
		var reply *linkv1.OpenResponse
		var ok bool
		select {
		case reply, ok = <-replies:
		case <-time.After(fixtureWait(t, 15*time.Second)):
			t.Fatalf("Timed out waiting for %s.", what)
		}
		if !ok {
			t.Fatalf("The control stream ended before %s.", what)
		}
		return reply
	}
	if !proto.Equal(held.wait(t), stop) {
		t.Fatal("The delay did not report the exact selected command.")
	}
	for _, want := range []*linkv1.Command{state, other} {
		if !proto.Equal(next("a command the delay did not select").GetCommand(), want) {
			t.Fatal("A command that the delay did not select was held or changed.")
		}
	}
	event := &linkv1.Event{Number: 9, Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{}}}
	if stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}) != nil {
		t.Fatal("Could not send the control report.")
	}
	receive(t, peer.arrived, "the upstream control report")
	if next("the acknowledgement").GetEventAck().GetThrough() != 9 {
		t.Fatal("The acknowledgement did not pass while the selected command was delayed.")
	}
	held.open()
	if !proto.Equal(next("the released command").GetCommand(), stop) {
		t.Fatal("The delayed command did not arrive unchanged after its release.")
	}
	if !proto.Equal(upstream.command(stopID), stop) || !proto.Equal(upstream.command(otherID), other) {
		t.Fatal("The observer did not record each command.")
	}
	if upstream.take(stop) != nil {
		t.Fatal("A used delay selected a second command.")
	}
}

// The report hold selects one numbered report by kind and agent at the relay.
// The relay's own trace records each report at receipt before it asks for a hold.

type lifecycleReportHold struct {
	kinds   []string
	agentID string
	arrived chan uint64
	release chan struct{}
	once    sync.Once
}

func (h *lifecycleReportHold) wait(t *testing.T) uint64 {
	t.Helper()
	return receive(t, h.arrived, "the relay to hold the selected report")
}

func (h *lifecycleReportHold) engaged() bool { return len(h.arrived) > 0 }

func (h *lifecycleReportHold) open() { h.once.Do(func() { close(h.release) }) }

type lifecycleHolds struct {
	mu      sync.Mutex
	legs    func() []*relayLeg
	pending []*lifecycleReportHold
}

// hold selects the next report of one of the kinds. An empty agent selects any agent.
func (h *lifecycleHolds) hold(t *testing.T, agentID string, kinds ...string) *lifecycleReportHold {
	t.Helper()
	hold := &lifecycleReportHold{kinds: kinds, agentID: agentID, arrived: make(chan uint64, 1), release: make(chan struct{})}
	h.mu.Lock()
	h.pending = append(h.pending, hold)
	h.mu.Unlock()
	t.Cleanup(hold.open)
	return hold
}

func (h *lifecycleHolds) holdEvent(number uint64) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pending) == 0 {
		return nil
	}
	report, ok := lifecycleReceived(h.legs(), number)
	if !ok {
		return nil
	}
	for i, hold := range h.pending {
		if slices.Contains(hold.kinds, report.kind) && (hold.agentID == "" || hold.agentID == report.agentID) {
			h.pending = slices.Delete(h.pending, i, i+1)
			hold.arrived <- number
			return hold.release
		}
	}
	return nil
}

// lifecycleReceived finds the newest received report with the number.
func lifecycleReceived(legs []*relayLeg, number uint64) (sprintFiveRelayReport, bool) {
	for _, leg := range slices.Backward(legs) {
		for _, report := range slices.Backward(leg.observeSprintFive().reports) {
			if report.stage == "received" && report.number == number {
				return report, true
			}
		}
	}
	return sprintFiveRelayReport{}, false
}

func testLifecycleReportHoldControl(t *testing.T) {
	const (
		machineID = "10000000-0000-4000-8000-000000000051"
		runID     = "10000000-0000-4000-8000-000000000052"
		startID   = "10000000-0000-4000-8000-000000000053"
		agentID   = "10000000-0000-4000-8000-000000000054"
		otherID   = "10000000-0000-4000-8000-000000000055"
	)
	fixtureTime := timestamppb.New(time.Unix(1_800_000_000, 0))
	events := []*linkv1.Event{
		{Number: 8, HappenedAt: fixtureTime, Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: agentID, StartId: startID, RunId: runID, SessionId: "fixture-session"}}},
		{Number: 9, HappenedAt: fixtureTime, Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: otherID, StartId: newPairedID(), RunId: runID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED}}},
		{Number: 10, HappenedAt: fixtureTime, Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: agentID, StartId: startID, RunId: runID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED}}},
		{Number: 11, HappenedAt: fixtureTime, Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{}}},
	}
	var current atomic.Pointer[relayLeg]
	holds := &lifecycleHolds{legs: func() []*relayLeg {
		if leg := current.Load(); leg != nil {
			return []*relayLeg{leg}
		}
		return nil
	}}
	release := holds.hold(t, agentID, lifecycleReleaseKinds...)
	welcome := &linkv1.Welcome{LinkRevision: 3, LastEventNumber: 7, State: &linkv1.MachineState{Revision: 4}, ServerTime: fixtureTime}
	r, peer, client := startSprintFiveFixtureRelay(t, relayControls{holdEvent: holds.holdEvent}, welcome)
	hello := &linkv1.Hello{MachineId: machineID, RunId: runID, LinkRevision: 3, FirstEventNumber: 8, AcknowledgedEventNumber: 7, LastEventNumber: 11}
	stream, leg := openSprintFiveFixtureRelay(t, r, peer, client, hello)
	current.Store(leg)

	for _, event := range events[:2] {
		sendPairedFrame(t, stream, pairedEvent(event))
	}
	requireSprintFiveRelayEvents(t, peer, stream, events[:2])
	if release.engaged() {
		t.Fatal("The hold selected the start or another agent's release.")
	}
	sendPairedFrame(t, stream, pairedEvent(events[2]))
	if release.wait(t) != 10 {
		t.Fatal("The hold did not select the exact release report.")
	}
	sendPairedFrame(t, stream, pairedEvent(events[3]))
	result := pairedResult(startID, 1, 10)
	sendPairedFrame(t, stream, result)
	if !proto.Equal(receive(t, peer.arrived, "the result while the release is held"), result) {
		t.Fatal("The held release or its suffix crossed ahead of the result.")
	}
	sprintFiveRelayHeartbeat(t, peer, stream)
	release.open()
	requireSprintFiveRelayEvents(t, peer, stream, events[2:])
	forwarded := sprintFiveReportsAtStage(leg, "forwarded")
	if len(forwarded) != 4 || forwarded[2].kind != "agent_ended" || forwarded[2].agentID != agentID || forwarded[2].number != 10 {
		t.Fatal("The relay did not forward the held release in its place.")
	}
}

// The checkpoint gate of the real-runner subprocess. Each call is appended to a
// private file. A held call writes its record and waits for its release file or
// for the end of its context.

type lifecycleFileCall struct {
	Seq        int    `json:"seq"`
	Checkpoint string `json:"checkpoint"`
	Agent      string `json:"agent"`
	ID         string `json:"id"`
	Number     uint64 `json:"number"`
}

type lifecycleFileGate struct {
	dir   string
	holds []string
	mu    sync.Mutex
	seq   map[string]int
}

func writeLifecycleFile(path string, body []byte) error {
	if err := os.WriteFile(path+".next", body, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".next", path)
}

func (g *lifecycleFileGate) callback(ctx context.Context, checkpoint, agent, id string, number uint64) error {
	g.mu.Lock()
	if g.seq == nil {
		g.seq = make(map[string]int)
	}
	g.seq[checkpoint]++
	call := lifecycleFileCall{g.seq[checkpoint], checkpoint, agent, id, number}
	line, err := json.Marshal(call)
	if err == nil {
		var file *os.File
		if file, err = os.OpenFile(filepath.Join(g.dir, "checkpoints.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, err = file.Write(append(line, '\n'))
			err = errors.Join(err, file.Close())
		}
	}
	g.mu.Unlock()
	if err != nil {
		return errors.New("The fixture could not record a checkpoint.")
	}
	if !slices.Contains(g.holds, checkpoint) {
		return nil
	}
	name := fmt.Sprintf("%s-%d", checkpoint, call.Seq)
	if writeLifecycleFile(filepath.Join(g.dir, "held-"+name+".json"), line) != nil {
		return errors.New("The fixture could not record a held checkpoint.")
	}
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	for {
		if _, err := os.Stat(filepath.Join(g.dir, "release-"+name)); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticks.C:
		}
	}
}

type lifecycleProcessInput struct {
	StateDir      string   `json:"state_dir"`
	Home          string   `json:"home"`
	Path          string   `json:"path"`
	Version       string   `json:"version"`
	Helper        string   `json:"helper"`
	Adapter       string   `json:"adapter"`
	AdapterSHA256 string   `json:"adapter_sha256"`
	Scripts       string   `json:"scripts"`
	SignIn        string   `json:"sign_in"`
	BufferBytes   int      `json:"buffer_bytes"`
	Control       string   `json:"control"`
	Holds         []string `json:"holds"`
}

// runLifecycleRunnerProcess is the body of the subprocess. It reads private
// inputs, records its own identity and calls the real runner's run entry.
func runLifecycleRunnerProcess(path string) int {
	data, err := os.ReadFile(path)
	var input lifecycleProcessInput
	if err != nil || json.Unmarshal(data, &input) != nil || !filepath.IsAbs(input.StateDir) || !filepath.IsAbs(input.Control) {
		return 2
	}
	group, err := unix.Getpgid(0)
	if err != nil || writeLifecycleFile(filepath.Join(input.Control, "process.json"),
		fmt.Appendf(nil, "{\"pid\":%d,\"pgid\":%d}\n", os.Getpid(), group)) != nil {
		return 2
	}
	log, err := os.OpenFile(filepath.Join(input.Control, "runner.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 2
	}
	defer log.Close()
	var digest [32]byte
	if decoded, err := hex.DecodeString(input.AdapterSHA256); err != nil || len(decoded) != len(digest) {
		return 2
	} else {
		copy(digest[:], decoded)
	}
	gate := &lifecycleFileGate{dir: input.Control, holds: input.Holds}
	opts := runnertest.Options{StateDir: input.StateDir, Version: input.Version, Stderr: log,
		ReconnectDelays: pairedReconnectDelays,
		Getenv: func(name string) string {
			switch name {
			case "HOME":
				return input.Home
			case "PATH":
				return input.Path
			}
			return ""
		}}
	attachSprintFiveRunner(&opts, itemSevenRunner{
		HelperExecutable: input.Helper, AdapterPath: input.Adapter, AdapterSHA256: digest,
		ScriptDirectory: input.Scripts, SignInPath: input.SignIn, BufferBytes: input.BufferBytes,
		Checkpoint: gate.callback,
	})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	code := runnertest.Run(ctx, opts)
	_ = writeLifecycleFile(filepath.Join(input.Control, "exit.json"), fmt.Appendf(nil, "{\"code\":%d}\n", code))
	return code
}

// lifecycleProcess is one real-runner subprocess. It leads its own process group.
type lifecycleProcess struct {
	cmd      *exec.Cmd
	control  string
	stateDir string
	pid      int
	verified bool
	done     chan struct{}
}

func startLifecycleProcess(t *testing.T, input lifecycleProcessInput) *lifecycleProcess {
	t.Helper()
	input.Control = t.TempDir()
	body, err := json.Marshal(input)
	path := filepath.Join(input.Control, "input.json")
	if err != nil || os.WriteFile(path, body, 0o600) != nil {
		t.Fatal("Could not write the private input of the runner subprocess.")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal("Could not locate the test executable.")
	}
	output, err := os.OpenFile(filepath.Join(input.Control, "process.out"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal("Could not open the private output of the runner subprocess.")
	}
	defer output.Close()
	cmd := exec.Command(executable, "-test.run=^TestSprintFiveRunnerProcess$", "-test.count=1", "-test.timeout=0")
	cmd.Env = []string{lifecycleProcessVariable + "=" + path, "HOME=" + input.Home, "PATH=" + os.Getenv("PATH")}
	cmd.Stdout, cmd.Stderr = output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cmd.Start() != nil {
		t.Fatal("Could not start the runner subprocess.")
	}
	p := &lifecycleProcess{cmd: cmd, control: input.Control, stateDir: input.StateDir, pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() { p.finish(t) })
	var identity sprintFiveGroup
	waitFor(t, 60*time.Second, "the runner subprocess to record its identity", func() bool {
		data, err := os.ReadFile(filepath.Join(p.control, "process.json"))
		return err == nil && json.Unmarshal(data, &identity) == nil
	})
	if identity.PID != p.pid || identity.PGID != p.pid || p.pid <= 1 || p.pid == unix.Getpgrp() {
		t.Fatal("The runner subprocess does not lead its own process group.")
	}
	p.verified = true
	return p
}

func (p *lifecycleProcess) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// kill ends the verified runner process without warning, as a crash does. Only the
// runner's own process is signalled. The guard's supervisor runs outside the agent's
// group but inside the runner's, and the design has it survive the runner's death so
// that it ends the agent's group when its pipe closes. A signal to the whole runner
// group would kill that supervisor too, which the design does not cover.
func (p *lifecycleProcess) kill(t *testing.T) {
	t.Helper()
	if !p.verified || p.exited() {
		t.Fatal("The runner subprocess was not running when the test killed it.")
	}
	if unix.Kill(p.pid, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the runner subprocess.")
	}
	receive(t, p.done, "the killed runner subprocess to exit")
	status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("The runner subprocess did not end by the kill.")
	}
}

// terminate asks the runner to stop and returns its exit status.
func (p *lifecycleProcess) terminate(t *testing.T) int {
	t.Helper()
	if p.exited() {
		t.Fatal("The runner subprocess had already exited.")
	}
	if unix.Kill(p.pid, unix.SIGTERM) != nil {
		t.Fatal("Could not ask the runner subprocess to stop.")
	}
	select {
	case <-p.done:
	case <-time.After(fixtureWait(t, 45*time.Second)):
		t.Fatal("The runner subprocess did not stop when asked.")
	}
	return p.cmd.ProcessState.ExitCode()
}

// finish stops the runner subprocess and then ends the agents that it left in keepers.
func (p *lifecycleProcess) finish(t *testing.T) {
	defer endKeepers(t, p.stateDir)
	if p.exited() {
		return
	}
	_ = unix.Kill(p.pid, unix.SIGTERM)
	select {
	case <-p.done:
		return
	case <-time.After(fixtureWait(t, 30*time.Second)):
	}
	if p.verified {
		_ = unix.Kill(-p.pid, unix.SIGKILL)
	}
	<-p.done
	t.Error("The runner subprocess did not stop when asked during cleanup.")
}

func (p *lifecycleProcess) waitHeld(t *testing.T, checkpoint string, seq int) lifecycleFileCall {
	t.Helper()
	path := filepath.Join(p.control, fmt.Sprintf("held-%s-%d.json", checkpoint, seq))
	var call lifecycleFileCall
	waitFor(t, 60*time.Second, "the runner subprocess to reach checkpoint "+checkpoint, func() bool {
		data, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(data, &call) == nil
	})
	return call
}

func (p *lifecycleProcess) release(t *testing.T, checkpoint string, seq int) {
	t.Helper()
	if writeLifecycleFile(filepath.Join(p.control, fmt.Sprintf("release-%s-%d", checkpoint, seq)), nil) != nil {
		t.Fatal("Could not release the held checkpoint.")
	}
}

// calls returns the recorded calls of one checkpoint. A trailing partial line is ignored.
func (p *lifecycleProcess) calls(t *testing.T, checkpoint string) []lifecycleFileCall {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.control, "checkpoints.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal("Could not read the checkpoint record of the runner subprocess.")
	}
	var calls []lifecycleFileCall
	for line := range strings.Lines(string(data)) {
		var call lifecycleFileCall
		if strings.HasSuffix(line, "\n") && json.Unmarshal([]byte(line), &call) == nil && call.Checkpoint == checkpoint {
			calls = append(calls, call)
		}
	}
	return calls
}

func testLifecycleFileGateControl(t *testing.T) {
	t.Parallel()
	gate := &lifecycleFileGate{dir: t.TempDir(), holds: []string{lifecycleBeforeFirstDial}}
	p := &lifecycleProcess{control: gate.dir}
	const startID = "10000000-0000-4000-8000-000000000061"
	if gate.callback(t.Context(), lifecycleAfterGuardSpawn, "agent", startID, 0) != nil {
		t.Fatal("A checkpoint without a hold did not return at once.")
	}
	returned := make(chan error, 1)
	go func() { returned <- gate.callback(t.Context(), lifecycleBeforeFirstDial, "", "", 0) }()
	if call := p.waitHeld(t, lifecycleBeforeFirstDial, 1); call.Agent != "" || call.ID != "" || call.Number != 0 || call.Seq != 1 {
		t.Fatal("The held record did not carry the exact call.")
	}
	select {
	case <-returned:
		t.Fatal("The held checkpoint returned before its release.")
	case <-time.After(100 * time.Millisecond):
	}
	p.release(t, lifecycleBeforeFirstDial, 1)
	if receive(t, returned, "the released checkpoint") != nil {
		t.Fatal("The released checkpoint returned an error.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { returned <- gate.callback(ctx, lifecycleBeforeFirstDial, "", "", 0) }()
	p.waitHeld(t, lifecycleBeforeFirstDial, 2)
	cancel()
	if !errors.Is(receive(t, returned, "the cancelled checkpoint"), context.Canceled) {
		t.Fatal("A held checkpoint did not end with its cancelled context.")
	}
	if calls := p.calls(t, lifecycleBeforeFirstDial); len(calls) != 2 || calls[0].Seq != 1 || calls[1].Seq != 2 {
		t.Fatal("The gate did not record each call of the held checkpoint in order.")
	}
	if calls := p.calls(t, lifecycleAfterGuardSpawn); len(calls) != 1 || calls[0].ID != startID || calls[0].Agent != "agent" {
		t.Fatal("The gate did not record the call without a hold.")
	}
}

// The send gate holds the first claimed start before its send begins.

type lifecycleSendGate struct {
	mu       sync.Mutex
	db       *pgx.Conn
	armed    bool
	release  chan struct{}
	entered  chan string
	returned chan error
}

func (g *lifecycleSendGate) arm(t *testing.T) {
	t.Helper()
	release := make(chan struct{})
	g.mu.Lock()
	g.armed, g.release = true, release
	g.mu.Unlock()
	t.Cleanup(sync.OnceFunc(func() { close(release) }))
}

func (g *lifecycleSendGate) hook(ctx context.Context, _, id string) error {
	g.mu.Lock()
	if !g.armed || g.db == nil {
		g.mu.Unlock()
		return nil
	}
	var action string
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := g.db.QueryRow(query, "SELECT action FROM link_commands WHERE id=$1", id).Scan(&action)
	cancel()
	if err != nil || action != lifecycleStartCommandKind {
		g.mu.Unlock()
		return nil
	}
	g.armed = false
	release := g.release
	g.mu.Unlock()
	g.entered <- id
	select {
	case <-release:
		g.returned <- nil
		return nil
	case <-ctx.Done():
		g.returned <- ctx.Err()
		return ctx.Err()
	}
}

// The agent log keeps every record of every agent that the protected watch sent, in order.

type lifecycleAgentLog struct {
	mu      sync.Mutex
	records []*webv1.Agent
}

func startLifecycleAgentLog(t *testing.T, agents lgtmv1connect.AgentServiceClient) *lifecycleAgentLog {
	t.Helper()
	l := new(lifecycleAgentLog)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if stream, err := agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{})); err == nil {
				for stream.Receive() {
					l.mu.Lock()
					if all := stream.Msg().GetAll(); all != nil {
						l.records = append(l.records, all.GetAgents()...)
					} else if saved := stream.Msg().GetSaved(); saved != nil {
						l.records = append(l.records, saved)
					}
					l.mu.Unlock()
				}
				_ = stream.Close()
			}
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return l
}

func (l *lifecycleAgentLog) of(agentID string) []*webv1.Agent {
	l.mu.Lock()
	defer l.mu.Unlock()
	var records []*webv1.Agent
	for _, record := range l.records {
		if record.GetId() == agentID {
			records = append(records, record)
		}
	}
	return records
}

func (l *lifecycleAgentLog) latest(agentID string) *webv1.Agent {
	records := l.of(agentID)
	if len(records) == 0 {
		return nil
	}
	return records[len(records)-1]
}

func (l *lifecycleAgentLog) wait(t *testing.T, within time.Duration, what, agentID string, ready func(*webv1.Agent) bool) *webv1.Agent {
	t.Helper()
	var found *webv1.Agent
	waitFor(t, within, what, func() bool {
		found = l.latest(agentID)
		return found != nil && ready(found)
	})
	return found
}

func lifecycleWorking(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING && agent.ActiveTurn != nil && agent.GetHoldsFolder()
}

func lifecycleFailed(reason webv1.AgentFailureReason, beforeStart, holds bool) func(*webv1.Agent) bool {
	return func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED && agent.GetFailure().GetReason() == reason &&
			agent.GetFailure().GetBeforeStart() == beforeStart && agent.GetHoldsFolder() == holds
	}
}

func lifecycleStopped(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && !agent.GetHoldsFolder() && !agent.GetStopping()
}

// The guard record that the runner keeps for a start. The record format is the
// runner's. The test reads it only to compare it with the independently observed group.
type lifecycleGuardRecord struct {
	AgentID  string `json:"agent_id"`
	StartID  string `json:"start_id"`
	Phase    string `json:"phase"`
	GuardPID int    `json:"guard_pid"`
	GroupID  int    `json:"group_id"`
	// KeeperDir names the folder of the start's keeper, which holds the guard's own record.
	KeeperDir string `json:"keeper_dir"`
}

// readLifecycleGuardRecord reads the guard record of a start. Since stage 1, part 1, the runner's
// record names the start's keeper with the phase "kept", and the record of the guard lies in the
// keeper's folder ("A keeper per agent holds the harness session, and it outlives the runner" in
// docs/specs/2026-12-01-full-survival-design.md). The check then reads the guard's record there.
func readLifecycleGuardRecord(stateDir, startID string) (lifecycleGuardRecord, bool) {
	sum := sha256.Sum256([]byte(startID))
	name := hex.EncodeToString(sum[:]) + ".json"
	record, ok := readLifecycleGuardFile(filepath.Join(stateDir, "runner", name))
	if !ok || record.KeeperDir == "" {
		return record, ok
	}
	if filepath.Dir(record.KeeperDir) != filepath.Join(stateDir, "runner") {
		return lifecycleGuardRecord{}, false
	}
	return readLifecycleGuardFile(filepath.Join(record.KeeperDir, "runner", name))
}

func readLifecycleGuardFile(path string) (lifecycleGuardRecord, bool) {
	data, err := os.ReadFile(path)
	var record lifecycleGuardRecord
	return record, err == nil && json.Unmarshal(data, &record) == nil
}

// lifecycleProcessAlive probes one process with signal zero, which delivers nothing.
func lifecycleProcessAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

// The paired fixture of item 3: the real server, the relay with the upstream
// observer, the real runner in process or as a subprocess, and the scripted agent.

type lifecycleOptions struct {
	agentLimit  uint32
	process     bool
	firstHolds  []string
	bufferBytes int
	sendGate    bool
	// server changes the options of the server before it starts, for example to shorten its limits.
	server func(*servertest.Options)
}

type lifecycleFixture struct {
	server       *servertest.Server
	page         lgtmv1connect.RunnerServiceClient
	projects     lgtmv1connect.ProjectServiceClient
	agents       lgtmv1connect.AgentServiceClient
	relay        *relay
	upstream     *lifecycleUpstream
	holds        *lifecycleHolds
	send         *lifecycleSendGate
	opts         runnertest.Options
	tools        itemSevenRunner
	gate         *itemSevenCheckpoints
	db           *pgx.Conn
	id           string
	root         string
	scripts      string
	markers      string
	agentHomes   string // The folder of the agents' private homes, when a sandbox confines them.
	checkout     string
	repositoryID string
	run          *runningRunner
	proc         *lifecycleProcess
	leg          *relayLeg
	log          *lifecycleAgentLog
	projectsSeen *itemSevenWatch[*webv1.Project]

	modelsOnce    sync.Once
	claudeAccount string

	mu           sync.Mutex
	legs         []*relayLeg
	arrivals     chan *relayLeg
	scenario     func(string, *linkv1.StartAgent) []byte
	written      map[string]bool
	scriptFailed bool

	// loseStop cuts the link when the next StopAgent is on its way, and blocks the runner's return.
	loseStop atomic.Bool
}

func newLifecycleFixture(t *testing.T, options lifecycleOptions) *lifecycleFixture {
	t.Helper()
	requirePostgres(t)
	f := &lifecycleFixture{upstream: new(lifecycleUpstream), gate: new(itemSevenCheckpoints),
		arrivals: make(chan *relayLeg, 256), written: make(map[string]bool)}
	f.holds = &lifecycleHolds{legs: f.allLegs}
	seams := servertest.LinkSeams{}
	if options.sendGate {
		f.send = &lifecycleSendGate{entered: make(chan string, 1), returned: make(chan error, 1)}
		seams.BeforeCommandSend = f.send.hook
	}
	serverOptions := servertest.Options{Password: fixturePassword, LinkSeams: seams}
	if options.server != nil {
		options.server(&serverOptions)
	}
	f.server = startPairedServer(t, serverOptions)
	if f.send != nil {
		db := openObserver(t, f.server)
		f.send.mu.Lock()
		f.send.db = db
		f.send.mu.Unlock()
	}
	f.page = f.server.Clients(t)
	f.projects = projectService(f.server)
	f.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.relay = startRelayWithControls(t, f.upstream.client(t, f.server.URL), relayControls{
		beforeReply: f.beforeReply,
		holdEvent:   f.holds.holdEvent,
	})
	f.collectLegs(t)

	f.opts = newClient(t, new(diagnostics))
	installVersionProbe(t, &f.opts)
	home := f.opts.Getenv("HOME")
	f.root = filepath.Join(home, "repositories")
	f.scripts = filepath.Join(home, "scripts")
	f.markers = filepath.Join(home, "markers")
	for _, dir := range []string{f.root, f.scripts, f.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a private fixture folder.")
		}
	}
	f.id = join(t, f.page, f.opts, f.relay.address)
	f.db = openObserver(t, f.server)
	writeItemSevenSettings(t, f.opts.StateDir, f.root, 4)
	describe := itemSevenDescribeScenario(lifecycleSession(), filepath.Join(f.markers, "describe-never"))
	if writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), describe) != nil {
		t.Fatal("Could not write the description scenario.")
	}
	f.tools = itemSevenTools(t, f.scripts, f.gate.callback)
	if options.bufferBytes > 0 {
		f.tools.BufferBytes = options.bufferBytes
	}
	attachSprintFiveRunner(&f.opts, f.tools)
	f.log = startLifecycleAgentLog(t, f.agents)
	f.projectsSeen = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
			return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
		},
		func(r *webv1.WatchProjectsResponse) ([]*webv1.Project, *webv1.Project, string, bool) {
			return r.GetAll().GetProjects(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Project).GetId)

	// Registered before the runner, so it runs after the runner has stopped.
	t.Cleanup(func() { f.cleanupGroups(t) })
	approve(t, f.page, f.id, "Lifecycle fixture")
	if options.process {
		f.proc = f.startProcess(t, options.firstHolds)
	} else {
		f.run = startRunner(t, f.opts)
	}
	f.leg = f.nextWelcomed(t, "the approved lifecycle stream")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	f.checkout, _, _ = gitCheckout(t)
	reply := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), f.checkout), f.id, f.checkout)
	f.repositoryID = reply.GetRepository().GetId()
	return f
}

// collectLegs keeps every relay leg so that the report hold can read each trace.
func (f *lifecycleFixture) collectLegs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case leg := <-f.relay.legs:
				f.mu.Lock()
				f.legs = append(f.legs, leg)
				f.mu.Unlock()
				select {
				case f.arrivals <- leg:
				default:
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func (f *lifecycleFixture) allLegs() []*relayLeg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.legs)
}

func (f *lifecycleFixture) startProcess(t *testing.T, holds []string) *lifecycleProcess {
	t.Helper()
	return startLifecycleProcess(t, lifecycleProcessInput{
		StateDir: f.opts.StateDir, Home: f.opts.Getenv("HOME"), Path: f.opts.Getenv("PATH"), Version: f.opts.Version,
		Helper: f.tools.HelperExecutable, Adapter: f.tools.AdapterPath, AdapterSHA256: hex.EncodeToString(f.tools.AdapterSHA256[:]),
		Scripts: f.tools.ScriptDirectory, SignIn: f.tools.SignInPath, BufferBytes: f.tools.BufferBytes, Holds: holds,
	})
}

// nextWelcomed waits for the next leg that the server welcomes. A leg that the
// runner opened while the server refused it ends without a Welcome.
func (f *lifecycleFixture) nextWelcomed(t *testing.T, what string) *relayLeg {
	t.Helper()
	deadline := time.Now().Add(fixtureWait(t, 60*time.Second))
	for time.Now().Before(deadline) {
		var leg *relayLeg
		select {
		case leg = <-f.arrivals:
		case <-time.After(time.Until(deadline)):
			t.Fatalf("Timed out waiting for %s.", what)
		}
		var ended bool
		waitFor(t, 30*time.Second, "the next leg's Welcome or end", func() bool {
			select {
			case <-leg.done:
				ended = true
			default:
			}
			return ended || leg.observe().welcomed
		})
		if leg.observe().welcomed {
			return leg
		}
	}
	t.Fatalf("Timed out waiting for %s.", what)
	return nil
}

func (f *lifecycleFixture) cut(t *testing.T) {
	t.Helper()
	f.relay.blockNew.Store(true)
	f.leg.cut()
	receive(t, f.leg.done, "the cut leg to close")
}

func (f *lifecycleFixture) reopen(t *testing.T) {
	t.Helper()
	f.relay.blockNew.Store(false)
	f.leg = f.nextWelcomed(t, "the stream after the cut")
}

func (f *lifecycleFixture) beforeReply(_ context.Context, frame *linkv1.OpenResponse) bool {
	command := frame.GetCommand()
	if start := command.GetStartAgent(); start != nil {
		f.writeScript(command.GetId(), start)
	}
	if command.GetStopAgent() != nil && f.loseStop.Load() {
		f.relay.blockNew.Store(true)
		return false
	}
	return true
}

// writeScript runs on the relay's reader. The start script exists before the runner receives its start.
func (f *lifecycleFixture) writeScript(id string, start *linkv1.StartAgent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scenario == nil || f.written[id] {
		return
	}
	f.written[id] = true
	if writeLifecycleFile(filepath.Join(f.scripts, id+".json"), sprintFiveStartScript(f.scenario(id, start), start, f.opts)) != nil {
		f.scriptFailed = true
	}
}

func (f *lifecycleFixture) useScenario(kind lifecycleKind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scenario = func(id string, start *linkv1.StartAgent) []byte {
		return lifecycleScenario(kind, start, func(name string) string { return f.marker(id, name) })
	}
}

func (f *lifecycleFixture) marker(startID, name string) string {
	if f.agentHomes != "" {
		// A confined agent writes its markers in its own home.
		if start := f.upstream.command(startID).GetStartAgent(); start != nil {
			return filepath.Join(f.agentHomes, isolationHomeName(start.GetAgentId()), startID+"-"+name)
		}
	}
	return filepath.Join(f.markers, startID+"-"+name)
}

func (f *lifecycleFixture) waitMarker(t *testing.T, startID, name string) {
	t.Helper()
	waitFor(t, 45*time.Second, "the scripted agent to reach "+name, func() bool {
		f.mu.Lock()
		failed := f.scriptFailed
		f.mu.Unlock()
		if failed {
			t.Fatal("The fixture could not write a start script.")
		}
		_, err := os.Stat(f.marker(startID, name))
		return err == nil
	})
}

func (f *lifecycleFixture) childGroup(t *testing.T, startID string) sprintFiveGroup {
	t.Helper()
	f.waitMarker(t, startID, "child.json")
	return readSprintFiveGroup(t, f.marker(startID, "child.json"))
}

// requireGuarded matches the runner's guard record with the passive child and its live group.
func (f *lifecycleFixture) requireGuarded(t *testing.T, agentID, startID string) (sprintFiveGroup, lifecycleGuardRecord) {
	t.Helper()
	group := f.childGroup(t, startID)
	var record lifecycleGuardRecord
	waitFor(t, 20*time.Second, "the guarded record of the start", func() bool {
		var ok bool
		record, ok = readLifecycleGuardRecord(f.opts.StateDir, startID)
		return ok && record.Phase == lifecycleGuardedPhase
	})
	if record.AgentID != agentID || record.StartID != startID || record.GroupID != group.PGID ||
		record.GuardPID != record.GroupID || !sprintFiveGroupAlive(group.PGID) || !lifecycleProcessAlive(group.PID) {
		t.Fatal("The guard record, the passive child and the live group do not match.")
	}
	return group, record
}

func (f *lifecycleFixture) cleanupGroups(t *testing.T) {
	entries, err := os.ReadDir(f.markers)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), "-child.json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(f.markers, entry.Name()))
		var group sprintFiveGroup
		if err != nil || json.Unmarshal(data, &group) != nil || group.PGID <= 1 || group.PGID == unix.Getpgrp() {
			continue
		}
		deadline := time.Now().Add(fixtureWait(t, 15*time.Second))
		for sprintFiveGroupAlive(group.PGID) && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
		}
		if sprintFiveGroupAlive(group.PGID) {
			// The group was recorded by the fixture's own passive child.
			_ = unix.Kill(-group.PGID, unix.SIGKILL)
			t.Error("An agent group of the fixture was still alive after the runner stopped.")
		}
	}
}

func (f *lifecycleFixture) waitChoice(t *testing.T) {
	t.Helper()
	f.prepareProjectAccounts(t, false)
	waitFor(t, 45*time.Second, "a usable description of the scripted harness", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetRunnerId() == f.id && choice.GetHarness() == "claude" && choice.GetDescription().GetSignedIn()
		})
	})
}

func (f *lifecycleFixture) createProject(ctx context.Context, key, goal string) (*webv1.CreateProjectResponse, error) {
	req := connect.NewRequest(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: f.repositoryID, Goal: goal, Harness: "claude", SignInId: &f.claudeAccount})
	req.Header().Set("Lgtm-Request-Key", key)
	res, err := f.projects.CreateProject(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// createLead creates the project with the installed scenario and returns the lead, its start and the project.
func (f *lifecycleFixture) createLead(t *testing.T, goal string) (agentID, startID, projectID string) {
	t.Helper()
	f.waitChoice(t)
	var reply *webv1.CreateProjectResponse
	waitFor(t, 45*time.Second, "the machine to accept the new project", func() bool {
		var err error
		reply, err = f.createProject(t.Context(), newPairedID(), goal)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a lead that should start (%s).", connect.CodeOf(err))
		}
		return true
	})
	agentID, projectID = reply.GetLeadAgentId(), reply.GetProjectId()
	waitFor(t, 10*time.Second, "the lead's bound start", func() bool {
		startID = scalar[string](t, f.db, "SELECT coalesce((SELECT start_id FROM agents WHERE id=$1), '')", agentID)
		return startID != ""
	})
	return agentID, startID, projectID
}

func (f *lifecycleFixture) stopAgent(t *testing.T, agentID string) {
	t.Helper()
	req := connect.NewRequest(&webv1.StopAgentRequest{AgentId: agentID})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.StopAgent(t.Context(), req); err != nil {
		t.Fatalf("The protected stop call failed (%s).", connect.CodeOf(err))
	}
}

func (f *lifecycleFixture) cancelReply(t *testing.T, agentID string, turn uint64) {
	t.Helper()
	req := connect.NewRequest(&webv1.CancelReplyRequest{AgentId: agentID, Turn: turn})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.CancelReply(t.Context(), req); err != nil {
		t.Fatalf("The protected cancellation failed (%s).", connect.CodeOf(err))
	}
}

func (f *lifecycleFixture) thread(t *testing.T, agentID string) []*webv1.ThreadItem {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := f.agents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	return watch.Msg().GetAll().GetItems()
}

func (f *lifecycleFixture) waitThread(t *testing.T, agentID, what string, ready func([]*webv1.ThreadItem) bool) []*webv1.ThreadItem {
	t.Helper()
	var items []*webv1.ThreadItem
	waitFor(t, 45*time.Second, what, func() bool {
		items = f.thread(t, agentID)
		return items != nil && ready(items)
	})
	return items
}

// stopIntents counts the attributed owner stops that the server keeps for the lead.
func (f *lifecycleFixture) stopIntents(t *testing.T, agentID string) int {
	t.Helper()
	return itemSevenCount(t, f.db, "SELECT count(*) FROM agent_stop_intents WHERE agent_id=$1 AND owner_requested_by IS NOT NULL", agentID)
}

// ageLead sets the exact fixture lead's creation time in the disposable database.
func (f *lifecycleFixture) ageLead(t *testing.T, agentID string, age time.Duration) {
	t.Helper()
	execute(t, f.db, "UPDATE agents SET created_at = now() - make_interval(secs => $2) WHERE id=$1", agentID, age.Seconds())
}

// forwarded lists the reports of an agent that the relay forwarded on any leg, in leg order.
func (f *lifecycleFixture) forwarded(agentID string, kinds ...string) []sprintFiveRelayReport {
	var reports []sprintFiveRelayReport
	for _, leg := range f.allLegs() {
		for _, report := range sprintFiveReportsAtStage(leg, "forwarded") {
			if report.agentID == agentID && (len(kinds) == 0 || slices.Contains(kinds, report.kind)) {
				reports = append(reports, report)
			}
		}
	}
	return reports
}

// delivered lists the commands of one kind for an agent that the relay passed to the runner on any leg.
func (f *lifecycleFixture) delivered(kind, agentID string) []sprintFiveRelayCommand {
	var commands []sprintFiveRelayCommand
	for _, leg := range f.allLegs() {
		for _, command := range leg.observeSprintFive().commands {
			if command.kind == kind && command.agentID == agentID {
				commands = append(commands, command)
			}
		}
	}
	return commands
}

func (f *lifecycleFixture) resultOf(leg *relayLeg, id string, attempt uint32) (noticeResult, bool) {
	for _, result := range leg.observe().results {
		if result.id == id && (attempt == 0 || result.attempt == attempt) {
			return result, true
		}
	}
	return noticeResult{}, false
}

func (f *lifecycleFixture) checkpointCalls(checkpoint, startID string) []itemSevenCall {
	return slices.DeleteFunc(f.gate.observed(checkpoint), func(call itemSevenCall) bool { return call.id != startID })
}

func (f *lifecycleFixture) accepted(agentID string) uint64 {
	var most uint64
	for _, call := range f.gate.observed(lifecycleOutputAccepted) {
		if call.agent == agentID {
			most = max(most, call.number)
		}
	}
	return most
}

// replayStart sends the runner the same start again with a later attempt. The relay
// keeps the injected attempt and its result off the server.
func (f *lifecycleFixture) replayStart(t *testing.T, startID string) noticeResult {
	t.Helper()
	original := f.upstream.command(startID)
	if original.GetStartAgent() == nil {
		t.Fatal("The upstream observer did not record the original start.")
	}
	replay := proto.Clone(original).(*linkv1.Command)
	replay.Attempt = original.GetAttempt() + 1
	replay.ExpiresAt = timestamppb.New(time.Now().Add(5 * time.Minute))
	injectCommand(t, f.leg, replay)
	var result noticeResult
	waitFor(t, 30*time.Second, "the runner to answer the replayed start", func() bool {
		var ok bool
		result, ok = f.resultOf(f.leg, startID, replay.GetAttempt())
		return ok
	})
	return result
}

func requireLifecycleGrace(t *testing.T, elapsed time.Duration) {
	t.Helper()
	if elapsed < lifecycleCancelGrace-lifecycleGraceEarly || elapsed > lifecycleCancelGrace+lifecycleGraceLate {
		t.Fatalf("The group ended %s after the delivered cancel, want ten seconds within the scheduling margin.",
			elapsed.Round(time.Millisecond))
	}
}

func requireLifecycleHeldThroughout(t *testing.T, records []*webv1.Agent, what string) {
	t.Helper()
	if len(records) == 0 || slices.ContainsFunc(records, func(agent *webv1.Agent) bool { return !agent.GetHoldsFolder() }) {
		t.Fatalf("The lead did not hold its folder throughout %s.", what)
	}
}

func testLifecycleLaunchControl(t *testing.T) {
	t.Parallel()
	f := newLifecycleFixture(t, lifecycleOptions{process: true})
	first := f.leg.observe().hello
	if first.machineID != f.id || first.runID == "" {
		t.Fatal("The relay did not observe the subprocess's Hello for the enrolled machine.")
	}
	if !lifecycleProcessAlive(f.proc.pid) {
		t.Fatal("The runner subprocess was not alive while its stream was welcomed.")
	}
	killed := f.proc
	killed.kill(t)
	receive(t, f.leg.done, "the killed runner's stream to close")
	waitFor(t, 10*time.Second, "the killed runner's group to end", func() bool { return !sprintFiveGroupAlive(killed.pid) })
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the replacement subprocess's stream")
	if next := f.leg.observe().hello; next.machineID != f.id || next.runID == "" || next.runID == first.runID {
		t.Fatal("The replacement subprocess did not open the link with a new run.")
	}
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	if code := f.proc.terminate(t); code != 0 {
		t.Fatalf("The runner subprocess exited with status %d after the stop request, want 0.", code)
	}
}

// Termination.

func testLifecycleCancelIgnored(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleIgnoresCancel)
	lead, start, _ := f.createLead(t, "paired cancel goal")
	f.waitMarker(t, start, "answered")
	group, record := f.requireGuarded(t, lead, start)
	working := f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	release := f.holds.hold(t, lead, lifecycleReleaseKinds...)

	f.cancelReply(t, lead, working.GetActiveTurn())
	f.waitMarker(t, start, "cancel-received")
	delivered := time.Now()
	waitFor(t, lifecycleCancelGrace+lifecycleGraceLate+5*time.Second, "the ignored cancellation to end the group", func() bool {
		return !sprintFiveGroupAlive(group.PGID)
	})
	requireLifecycleGrace(t, time.Since(delivered))
	if lifecycleProcessAlive(record.GuardPID) || lifecycleProcessAlive(group.PID) {
		t.Fatal("The guard or the passive child outlived the group.")
	}
	// Exit is observed apart from the report that ends the reservation.
	number := release.wait(t)
	if agent := f.log.latest(lead); agent == nil || !agent.GetHoldsFolder() {
		t.Fatal("The lead released its folder before its release report applied.")
	}
	release.open()
	f.log.wait(t, 45*time.Second, "the lead to fail with cancel ignored and release its folder", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_CANCEL_IGNORED, false, false))
	if !slices.ContainsFunc(f.forwarded(lead, "agent_ended"), func(report sprintFiveRelayReport) bool { return report.number == number }) {
		t.Fatal("The released reservation did not follow the held AgentEnded report.")
	}
}

func testLifecycleStopWithChild(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleRunning)
	lead, start, _ := f.createLead(t, "paired stop goal")
	f.waitMarker(t, start, "answered")
	group, record := f.requireGuarded(t, lead, start)
	f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	delay := f.upstream.delay(t, lifecycleStopFor(lead))
	release := f.holds.hold(t, lead, lifecycleReleaseKinds...)

	f.stopAgent(t, lead)
	if stop := delay.wait(t); stop.GetStopAgent().GetStartId() != start {
		t.Fatal("The stop did not name the exact start.")
	}
	f.log.wait(t, 15*time.Second, "the recorded stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetStopping() && agent.GetHoldsFolder()
	})
	if f.stopIntents(t, lead) != 1 {
		t.Fatal("The server did not keep one attributed stop intent.")
	}
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The group ended before its stop reached the runner.")
	}
	delay.open()
	waitFor(t, 20*time.Second, "the stop to end the group", func() bool { return !sprintFiveGroupAlive(group.PGID) })
	if lifecycleProcessAlive(record.GuardPID) || lifecycleProcessAlive(group.PID) {
		t.Fatal("The guard or the passive child outlived the group.")
	}
	number := release.wait(t)
	if agent := f.log.latest(lead); agent == nil || agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED ||
		!agent.GetHoldsFolder() || !agent.GetStopping() {
		t.Fatal("The lead stopped or released its folder before its release report applied.")
	}
	release.open()
	f.log.wait(t, 45*time.Second, "the lead to stop after confirmed exit", lead, lifecycleStopped)
	if !slices.ContainsFunc(f.forwarded(lead, "agent_ended"), func(report sprintFiveRelayReport) bool { return report.number == number }) {
		t.Fatal("The stopped state did not follow the held AgentEnded report.")
	}
}

func testLifecycleCancelIgnoredWhileFull(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{bufferBytes: sprintFiveOutputSmallBuffer})
	f.useScenario(lifecycleFillsThenIgnoresCancel)
	lead, start, _ := f.createLead(t, "paired saturated cancel goal")
	f.waitMarker(t, start, "goal-read")
	group, record := f.requireGuarded(t, lead, start)
	working := f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)

	// Holding the first output keeps it and every later report unacknowledged. Commands and results still pass.
	credit := f.holds.hold(t, lead, "thread_output")
	if os.WriteFile(f.marker(start, "release-output"), nil, 0o600) != nil {
		t.Fatal("Could not release the saturated prefix.")
	}
	credit.wait(t)
	waitFor(t, 30*time.Second, "the runner's parked reader", func() bool {
		return slices.ContainsFunc(f.gate.observed(lifecycleOutputBackoff), func(call itemSevenCall) bool { return call.agent == lead })
	})
	if slices.ContainsFunc(f.gate.observed(lifecycleOutputBackoff), func(call itemSevenCall) bool { return call.number != 0 }) {
		t.Fatal("The parked-reader signal carried a number.")
	}
	// The first park comes from the runner's credit in memory, before its first flush. The durable
	// buffer is a separate witness, so wait until it reaches its bound.
	occupancy := waitSprintFiveBufferBound(t, f.opts.StateDir)
	if occupancy > sprintFiveOutputSmallBuffer {
		t.Fatalf("The durable buffer held %d bytes, want the configured bound of %d.", occupancy, sprintFiveOutputSmallBuffer)
	}
	whole := strings.Join(lifecycleFullPrefix(), "")
	if read := f.accepted(lead); read == 0 || read >= uint64(len(whole)) {
		t.Fatal("The runner did not pause its read with part of the prefix unread.")
	}
	// The remainder fits the pipe, so the script reaches its cancel step with the reader parked.
	f.waitMarker(t, start, "prefix-written")

	f.cancelReply(t, lead, working.GetActiveTurn())
	f.waitMarker(t, start, "cancel-received")
	delivered := time.Now()
	waitFor(t, lifecycleCancelGrace+lifecycleGraceLate+5*time.Second, "the ignored cancellation to end the group while credit is held", func() bool {
		return !sprintFiveGroupAlive(group.PGID)
	})
	requireLifecycleGrace(t, time.Since(delivered))
	if lifecycleProcessAlive(record.GuardPID) || lifecycleProcessAlive(group.PID) {
		t.Fatal("The guard or the passive child outlived the group.")
	}
	if agent := f.log.latest(lead); agent == nil || !agent.GetHoldsFolder() || agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("The lead failed or released its folder while its reports were still held.")
	}
	final := f.accepted(lead)
	if final == 0 || final >= uint64(len(whole)) {
		t.Fatalf("The runner accepted %d bytes, want a prefix of the %d written.", final, len(whole))
	}

	credit.open()
	f.log.wait(t, 45*time.Second, "the lead to fail with cancel ignored and release its folder", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_CANCEL_IGNORED, false, false))
	// Since stage 1, part 1, the agent's keeper reads the agent's output and keeps what the runner
	// has not taken, up to 16 mebibytes ("A keeper per agent holds the harness session, and it
	// outlives the runner" in docs/specs/2026-12-01-full-survival-design.md). The runner's full
	// buffer pauses only the runner's own take, which the accepted count above shows. The keeper
	// then hands over the rest before the group's end, so the thread holds the whole written
	// output exactly once.
	items := f.waitThread(t, lead, "the written output in the thread", func(items []*webv1.ThreadItem) bool {
		return len(sprintFiveJoinedText(sprintFiveAgentItems(items, 0))) >= len(whole)
	})
	if sprintFiveJoinedText(sprintFiveAgentItems(items, 0)) != whole {
		t.Fatal("The thread did not hold the written output exactly once.")
	}
	reports := f.forwarded(lead, "thread_output", "agent_ended")
	ended := slices.IndexFunc(reports, func(report sprintFiveRelayReport) bool { return report.kind == "agent_ended" })
	lastOutput := -1
	for i, report := range reports {
		if report.kind == "thread_output" {
			lastOutput = i
		}
	}
	if ended < 0 || ended < lastOutput {
		t.Fatal("AgentEnded did not follow the drained output.")
	}
}

func testLifecycleStopDuringStart(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleRunning)
	spawn := f.gate.hold(t, itemSevenGuardSpawn, nil)
	lead, start, _ := f.createLead(t, "paired held start goal")
	if call := spawn.wait(t); call.agent != lead || call.id != start || call.number != 0 {
		t.Fatal("The start did not park at its attempt boundary with its identities and number zero.")
	}
	if !lifecycleFileAbsent(f.marker(start, "child.json")) {
		t.Fatal("A process of the parked start existed before its spawn.")
	}
	f.stopAgent(t, lead)
	waitFor(t, 30*time.Second, "the stop latch of the parked start", func() bool {
		return slices.ContainsFunc(f.checkpointCalls(lifecycleStopLatched, start), func(call itemSevenCall) bool {
			return call.agent == lead && call.number == 0
		})
	})
	spawn.open()
	f.log.wait(t, 45*time.Second, "the held start to stop and release its folder", lead, lifecycleStopped)
	if len(f.checkpointCalls(itemSevenGuardSpawn, start)) != 1 || len(f.checkpointCalls(lifecycleAfterGuardSpawn, start)) != 0 {
		t.Fatal("The latched start made another spawn attempt or gained a spawn acknowledgement.")
	}
	if !lifecycleFileAbsent(f.marker(start, "child.json")) {
		t.Fatal("The latched start left an actual child.")
	}
	f.replayStart(t, start)
	if len(f.checkpointCalls(itemSevenGuardSpawn, start)) != 1 || !lifecycleFileAbsent(f.marker(start, "child.json")) {
		t.Fatal("The replayed start was not durably refused.")
	}
}

func testLifecycleStopOffline(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleRunning)
	lead, start, _ := f.createLead(t, "paired offline stop goal")
	f.waitMarker(t, start, "answered")
	group, _ := f.requireGuarded(t, lead, start)
	f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)

	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	f.stopAgent(t, lead)
	// An already pending owner stop keeps the same intent.
	f.stopAgent(t, lead)
	f.log.wait(t, 15*time.Second, "the offline stop to be recorded", lead, func(agent *webv1.Agent) bool {
		return agent.GetStopping() && agent.GetHoldsFolder() && agent.GetState() != webv1.AgentState_AGENT_STATE_STOPPED
	})
	if f.stopIntents(t, lead) != 1 {
		t.Fatal("The offline stop did not keep one durable attributed intent.")
	}
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The group ended while the machine was away.")
	}
	f.reopen(t)
	waitFor(t, 30*time.Second, "the returned runner to end the group", func() bool { return !sprintFiveGroupAlive(group.PGID) })
	f.log.wait(t, 45*time.Second, "the final stopped lead", lead, lifecycleStopped)
}

func testLifecycleStartupFailureWithChild(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleFailsSession)
	teardown := f.gate.hold(t, lifecycleBeforeTeardown, nil)
	beforeRelease := f.gate.hold(t, lifecycleBeforeRelease, nil)
	afterRelease := f.gate.hold(t, lifecycleAfterRelease, nil)
	release := f.holds.hold(t, "", lifecycleReleaseKinds...)
	lead, start, _ := f.createLead(t, "paired failing session goal")

	if call := teardown.wait(t); call.agent != lead || call.id != start || call.number != 0 {
		t.Fatal("The startup teardown did not pause for the exact start with number zero.")
	}
	group, record := f.requireGuarded(t, lead, start)
	if agent := f.log.latest(lead); agent == nil || !agent.GetHoldsFolder() {
		t.Fatal("The lead did not hold its folder while its child lived.")
	}
	teardown.open()
	if call := beforeRelease.wait(t); call.id != start || call.number != 0 {
		t.Fatal("The release did not pause before its append with number zero.")
	}
	if sprintFiveGroupAlive(group.PGID) || lifecycleProcessAlive(group.PID) || lifecycleProcessAlive(record.GuardPID) {
		t.Fatal("The guard or the child was alive before the release report was buffered.")
	}
	beforeRelease.open()
	appended := afterRelease.wait(t)
	if appended.id != start || appended.number == 0 {
		t.Fatal("The release did not supply its positive durable event number.")
	}
	afterRelease.open()
	if number := release.wait(t); number != appended.number {
		t.Fatalf("The relay held report %d, want the buffered release %d.", number, appended.number)
	}
	if report, ok := lifecycleReceived(f.allLegs(), appended.number); !ok || report.kind != "agent_start_failed" || report.agentID != lead {
		t.Fatal("The buffered release was not the lead's AgentStartFailed report.")
	}
	if agent := f.log.latest(lead); agent == nil || !agent.GetHoldsFolder() {
		t.Fatal("The lead released its folder before its AgentStartFailed applied.")
	}
	release.open()
	f.log.wait(t, 45*time.Second, "the failed start to release its folder", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED && agent.GetFailure().GetBeforeStart() && !agent.GetHoldsFolder()
	})
	f.replayStart(t, start)
	if len(f.checkpointCalls(itemSevenGuardSpawn, start)) != 1 {
		t.Fatal("The replayed start made a new spawn attempt.")
	}
	if again := readSprintFiveGroup(t, f.marker(start, "child.json")); again != group || lifecycleProcessAlive(again.PID) {
		t.Fatal("The replayed start produced a new child.")
	}
}

func testLifecycleExpiredStop(t *testing.T) {
	requirePostgres(t)
	// A short stop lifetime and a short sweep stand in for the two minutes and the thirty seconds of production.
	f := newLifecycleFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		o.Limits.AgentStop, o.Limits.AgentSweep = lifecycleShortStop, lifecycleShortSweep
	}})
	f.useScenario(lifecycleRunning)
	lead, start, _ := f.createLead(t, "paired expired stop goal")
	f.waitMarker(t, start, "answered")
	group, _ := f.requireGuarded(t, lead, start)
	f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	delay := f.upstream.delay(t, lifecycleStopFor(lead))

	f.stopAgent(t, lead)
	stop := delay.wait(t)
	if stop.GetStopAgent().GetStartId() != start || stop.GetExpiresAt() == nil {
		t.Fatal("The held stop did not name the exact start and its expiry.")
	}
	if until := time.Until(stop.GetExpiresAt().AsTime()); until > lifecycleShortStop {
		t.Fatalf("The held stop expires in %v. The fixture set a stop lifetime of %v.", until.Round(time.Millisecond), lifecycleShortStop)
	}
	// Only this stop waits. Heartbeats, acknowledgements and other commands pass.
	select {
	case <-time.After(time.Until(stop.GetExpiresAt().AsTime().Add(time.Second))):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	select {
	case <-f.leg.done:
		t.Fatal("The stream did not stay connected while the stop waited.")
	default:
	}
	delay.open()
	var declined noticeResult
	waitFor(t, 20*time.Second, "the runner to decline the expired stop", func() bool {
		var ok bool
		declined, ok = f.resultOf(f.leg, stop.GetId(), stop.GetAttempt())
		return ok
	})
	// The sweep may have sent the fresh stop while the first one still waited, so the group may have ended.
	if declined.outcome != commandExpired {
		t.Fatalf("The runner answered the expired stop with outcome %v.", declined.outcome)
	}
	// The sweep settles it as timed out when it comes before the runner's answer.
	waitFor(t, 20*time.Second, "the ledger to settle the expired stop", func() bool {
		return slices.Contains([]string{"expired", "timed_out"}, itemSevenCommandOutcome(t, f.db, stop.GetId()))
	})
	waitFor(t, 60*time.Second, "a fresh stop for the same start", func() bool {
		return slices.ContainsFunc(f.delivered(lifecycleStopCommandKind, lead), func(command sprintFiveRelayCommand) bool {
			return command.commandID != stop.GetId() && command.startID == start
		})
	})
	waitFor(t, 30*time.Second, "the fresh stop to end the group", func() bool { return !sprintFiveGroupAlive(group.PGID) })
	f.log.wait(t, 45*time.Second, "the lead to stop after the fresh stop", lead, lifecycleStopped)
}

func testLifecycleRemoveWorkingMachine(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleRunning)
	lead, start, projectID := f.createLead(t, "paired removal goal")
	f.waitMarker(t, start, "answered")
	group, _ := f.requireGuarded(t, lead, start)
	f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	// The agent supervisor batches text for 300 milliseconds after the agent writes it, so the
	// answer is witnessed on the server before the cut. Otherwise it can still be in
	// the runner's buffer when the machine is removed, and no thread could hold it.
	f.waitThread(t, lead, "the answer before the cut", func(items []*webv1.ThreadItem) bool {
		return strings.Contains(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), lifecycleAnswer)
	})

	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	remove(t, f.page, f.id)
	failed := f.log.wait(t, 45*time.Second, "the removed machine's lead to fail and release its folder", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_REMOVED, false, false))
	if failed.GetProjectId() != projectID || failed.GetRunnerId() != f.id {
		t.Fatal("The failed lead lost its original project or machine reference.")
	}
	project := f.projectsSeen.waitItem(t, "the retained project", func(project *webv1.Project) bool { return project.GetId() == projectID })
	if project.GetLeadAgentId() != lead || project.GetRunnerId() != f.id || project.GetRepositoryId() != f.repositoryID {
		t.Fatal("The retained project lost an original reference.")
	}
	items := f.waitThread(t, lead, "the retained thread", func(items []*webv1.ThreadItem) bool {
		return strings.Contains(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), lifecycleAnswer)
	})
	if !slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && goalPart(item.GetText()) == "paired removal goal"
	}) {
		t.Fatal("The retained thread lost the goal.")
	}
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The group ended before the runner learned of the removal.")
	}

	f.relay.blockNew.Store(false)
	f.run.expectCleanExit(t)
	waitFor(t, 20*time.Second, "the returning runner to end the group", func() bool { return !sprintFiveGroupAlive(group.PGID) })
	if slices.ContainsFunc(f.allLegs(), func(leg *relayLeg) bool { return leg.observe().welcomed && leg != f.leg && !legEnded(leg) }) {
		t.Fatal("The removed runner kept a welcomed stream.")
	}
}

func legEnded(leg *relayLeg) bool {
	select {
	case <-leg.done:
		return true
	default:
		return false
	}
}

// Runner restart.

// testLifecycleRestart kills the runner while the lead runs or at one of the two
// AgentStarted checkpoints, then proves cleanup before the replacement dials.
//
// Since stage 1, part 1, the agent lives in a keeper that outlives the runner ("A keeper per agent
// holds the harness session, and it outlives the runner" in
// docs/specs/2026-12-01-full-survival-design.md). The check therefore kills the start's keeper with
// the runner, as a crash of both does. The survival of an agent whose keeper lives is check V1, in
// survival_restart_test.go.
func testLifecycleRestart(t *testing.T, position string) {
	requirePostgres(t)
	var holds []string
	if position != "" {
		holds = []string{position}
	}
	f := newLifecycleFixture(t, lifecycleOptions{process: true, firstHolds: holds})
	f.useScenario(lifecycleRunning)
	lead, start, _ := f.createLead(t, "paired restart goal")
	old := f.proc
	switch position {
	case "":
		f.waitMarker(t, start, "answered")
		f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	case lifecycleBeforeStarted:
		if call := old.waitHeld(t, position, 1); call.Agent != lead || call.ID != start || call.Number != 0 {
			t.Fatal("The start did not pause before AgentStarted was buffered.")
		}
	case lifecycleAfterStarted:
		if call := old.waitHeld(t, position, 1); call.Agent != lead || call.ID != start || call.Number == 0 {
			t.Fatal("The start did not pause after AgentStarted was buffered with its positive number.")
		}
	}
	if !slices.ContainsFunc(old.calls(t, lifecycleAfterGuardSpawn), func(call lifecycleFileCall) bool { return call.ID == start }) {
		t.Fatal("The spawn acknowledgement of the start was not witnessed before the kill.")
	}
	group, record := f.requireGuarded(t, lead, start)
	oldRun := f.leg.observe().hello.runID
	legsBefore := len(f.allLegs())
	release := f.holds.hold(t, lead, lifecycleReleaseKinds...)

	old.kill(t)
	killSurvivalKeeper(t, f.opts.StateDir, start)
	receive(t, f.leg.done, "the killed runner's stream to close")
	next := f.startProcess(t, []string{lifecycleBeforeFirstDial})
	if call := next.waitHeld(t, lifecycleBeforeFirstDial, 1); call.Agent != "" || call.ID != "" || call.Number != 0 {
		t.Fatal("The first-dial checkpoint carried an identity or a number.")
	}
	if sprintFiveGroupAlive(group.PGID) || lifecycleProcessAlive(group.PID) || lifecycleProcessAlive(record.GuardPID) {
		t.Fatal("An old process of the agent was alive at the replacement's first dial.")
	}
	if len(f.allLegs()) != legsBefore {
		t.Fatal("The replacement opened the link before its first-dial checkpoint.")
	}
	next.release(t, lifecycleBeforeFirstDial, 1)
	f.proc = next
	f.leg = f.nextWelcomed(t, "the replacement runner's stream")
	if hello := f.leg.observe().hello; hello.runID == "" || hello.runID == oldRun {
		t.Fatal("The replacement did not open the link with a new run.")
	}

	release.wait(t)
	requireLifecycleHeldThroughout(t, f.log.of(lead), "the restart until its release applied")
	release.open()
	// The replacement seals AgentEnded with the restarted reason before it dials, and the
	// server sends the start's next attempt only after the fresh inventory that follows it.
	// So the release always applies first, and a kill before AgentStarted fails the lead as
	// restarted before its start. The interrupted start result then finds a final lead.
	reason, beforeStart := webv1.AgentFailureReason_AGENT_FAILURE_REASON_RUNNER_RESTARTED, position == lifecycleBeforeStarted
	f.log.wait(t, 45*time.Second, "the lead to fail and release its folder after cleanup", lead, lifecycleFailed(reason, beforeStart, false))
	if position != lifecycleBeforeStarted {
		if run := scalar[string](t, f.db, "SELECT coalesce((SELECT run_id FROM agents WHERE id=$1), '')", lead); run != oldRun {
			t.Fatal("The applied start lost its original producer run.")
		}
	}
	if slices.ContainsFunc(next.calls(t, itemSevenGuardSpawn), func(call lifecycleFileCall) bool { return call.ID == start }) {
		t.Fatal("The replacement started the failed lead again.")
	}
}

func testLifecycleStartNotSent(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{process: true, sendGate: true})
	f.useScenario(lifecycleRunning)
	f.send.arm(t)
	lead, start, _ := f.createLead(t, "paired unsent start goal")
	if id := receive(t, f.send.entered, "the claimed start to reach its send hook"); id != start {
		t.Fatal("The send hook held a different command than the lead's start.")
	}
	var handoff, dispatched bool
	if f.db.QueryRow(t.Context(), "SELECT handoff_started, dispatched FROM link_commands WHERE id=$1", start).Scan(&handoff, &dispatched) != nil {
		t.Fatal("Could not read the claimed start.")
	}
	if handoff || dispatched || len(f.delivered(lifecycleStartCommandKind, lead)) != 0 {
		t.Fatal("The start was handed off or crossed the relay before its send.")
	}
	f.log.wait(t, 15*time.Second, "the starting lead with its reservation", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STARTING && agent.GetHoldsFolder()
	})

	f.proc.kill(t)
	receive(t, f.leg.done, "the killed runner's stream to close")
	if receive(t, f.send.returned, "the old writer to end with its stream") == nil {
		t.Fatal("The old writer's hook returned without its stream ending.")
	}
	next := f.startProcess(t, nil)
	f.proc = next
	f.leg = f.nextWelcomed(t, "the replacement runner's stream")
	f.waitMarker(t, start, "goal-read")
	f.log.wait(t, 45*time.Second, "the lead to work on its goal", lead, lifecycleWorking)
	deliveries := f.delivered(lifecycleStartCommandKind, lead)
	if len(deliveries) != 1 || deliveries[0].commandID != start {
		t.Fatal("The replacement did not receive the same start exactly once.")
	}
	prompts := slices.DeleteFunc(next.calls(t, lifecyclePromptWrite), func(call lifecycleFileCall) bool { return call.ID != start })
	if len(prompts) != 1 || prompts[0].Number != 1 {
		t.Fatal("The script did not observe the goal exactly once.")
	}
	requireLifecycleHeldThroughout(t, f.log.of(lead), "the unsent start and the restart")
	f.requireGuarded(t, lead, start)
}

// testLifecycleStartTimeout disconnects after creation and ages the exact lead past the rule of eight minutes.
// A short sweep stands in for the thirty seconds of production. The unsent start also has a short lifetime,
// which stands in for the five minutes of production. The retained start keeps the production lifetime,
// because the runner takes it before the cut.
func testLifecycleStartTimeout(t *testing.T, retained bool) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{sendGate: !retained, server: func(o *servertest.Options) {
		o.Limits.AgentSweep = lifecycleShortSweep
		if !retained {
			o.Limits.ProjectStart = lifecycleShortStart
		}
	}})
	f.useScenario(lifecycleRunning)
	var started *lifecycleReportHold
	if retained {
		started = f.holds.hold(t, "", "agent_started")
	} else {
		f.send.arm(t)
	}
	lead, start, _ := f.createLead(t, "paired start timeout goal")
	var group sprintFiveGroup
	if retained {
		number := started.wait(t)
		waitFor(t, 20*time.Second, "the durable AgentStarted of the start", func() bool {
			return slices.ContainsFunc(f.checkpointCalls(lifecycleAfterStarted, start), func(call itemSevenCall) bool { return call.number == number })
		})
		f.waitMarker(t, start, "answered")
		group, _ = f.requireGuarded(t, lead, start)
	} else if receive(t, f.send.entered, "the claimed start to reach its send hook") != start {
		t.Fatal("The send hook held a different command than the lead's start.")
	}
	f.cut(t)
	if !retained {
		if receive(t, f.send.returned, "the pre-handoff writer to end with its stream") == nil {
			t.Fatal("The pre-handoff writer's hook returned without its stream ending.")
		}
	}
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	f.log.wait(t, 15*time.Second, "the starting lead while the machine is away", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STARTING && agent.GetHoldsFolder()
	})
	if !retained {
		waitFor(t, lifecycleShortStart+20*time.Second, "the unsent start's expiry", func() bool {
			return scalar[bool](t, f.db, "SELECT expires_at < now() FROM link_commands WHERE id=$1", start)
		})
	}

	f.ageLead(t, lead, lifecycleStartLimit-40*time.Second)
	// Five sweeps run in this time.
	select {
	case <-time.After(5*lifecycleShortSweep + 500*time.Millisecond):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	if agent := f.log.latest(lead); agent.GetState() != webv1.AgentState_AGENT_STATE_STARTING {
		t.Fatal("The sweep failed the lead before eight minutes had passed.")
	}
	f.ageLead(t, lead, lifecycleStartLimit+time.Second)
	f.log.wait(t, 45*time.Second, "the sweep to fail the lead with start timed out", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true, true))
	if rows, ok := snapshot(t, f.page); !ok || !slices.ContainsFunc(rows, func(row *webv1.Runner) bool {
		return row.GetId() == f.id && row.GetState() == webv1.RunnerState_RUNNER_STATE_OFFLINE
	}) {
		t.Fatal("The machine was not offline when its lead timed out.")
	}
	// The plan asks for the refusal of a new creation on reconnect, below. While the
	// machine is away, a creation is refused as not connected before the folder is read.

	release := f.holds.hold(t, lead, lifecycleReleaseKinds...)
	f.reopen(t)
	waitFor(t, 30*time.Second, "the fresh held-start report of the returned machine", func() bool {
		return slices.ContainsFunc(sprintFiveReportsAtStage(f.leg, "forwarded"), func(report sprintFiveRelayReport) bool {
			return report.kind == "agent_starts"
		})
	})
	if retained {
		waitFor(t, 30*time.Second, "the late AgentStarted to cross", func() bool {
			return slices.ContainsFunc(sprintFiveReportsAtStage(f.leg, "forwarded"), func(report sprintFiveRelayReport) bool {
				return report.kind == "agent_started" && report.agentID == lead
			})
		})
		f.waitThread(t, lead, "the late text of the timed-out lead", func(items []*webv1.ThreadItem) bool {
			return strings.Contains(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), lifecycleAnswer)
		})
		waitFor(t, 30*time.Second, "the stop to end the late process", func() bool { return !sprintFiveGroupAlive(group.PGID) })
	}
	release.wait(t)
	if agent := f.log.latest(lead); agent == nil || !agent.GetHoldsFolder() {
		t.Fatal("The timed-out lead released its folder before its release report applied.")
	}
	// Since stage 1, part 5, a held lead of a work project no longer refuses a second project on the
	// same repository, because each work project starts in a worktree of its own ("Several projects
	// on one repository at once" in docs/specs/2026-12-01-repositories-in-full-design.md). The lead's
	// own hold until its release applies is the check above.
	if !retained {
		for _, command := range f.delivered(lifecycleStartCommandKind, lead) {
			if result, ok := f.resultOf(f.leg, command.commandID, command.attempt); !ok || result.outcome != commandExpired {
				t.Fatal("The returned runner did not decline the expired start.")
			}
		}
		if !lifecycleFileAbsent(f.marker(start, "child.json")) || len(f.checkpointCalls(itemSevenGuardSpawn, start)) != 0 {
			t.Fatal("The expired start ran a process.")
		}
	}
	release.open()
	f.log.wait(t, 45*time.Second, "the timed-out lead to release its folder", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true, false))
	records := f.log.of(lead)
	firstFailed := slices.IndexFunc(records, func(agent *webv1.Agent) bool { return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED })
	if firstFailed < 0 || slices.ContainsFunc(records[firstFailed:], func(agent *webv1.Agent) bool {
		return agent.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
			agent.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT
	}) {
		t.Fatal("A late report revived the timed-out lead or changed its failure.")
	}
}

// isFolder reports whether path names a folder.
func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
