package linktest

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of item X4 of the interactive parity design of 2026-12-04: the run mode is the
// type of an agent. Each case starts a server, a client and the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_mode.go, and waits for no limit of the product.

const runModeChangeWait = 60 * time.Second

// TestInteractiveLeadStartsAnACPWorker checks rules 7 and 10. The owner saves Interactive for
// Claude Code, so a new project's lead starts in the interactive mode. The lead's program calls
// start_worker, and the worker starts in the ACP mode although the saved mode is interactive. The
// worker's question to its lead reaches the lead's program as a prompt, with no holder in the way.
func TestInteractiveLeadStartsAnACPWorker(t *testing.T) {
	t.Parallel()
	const task, posted = "x4 worker task", "x4 the worker reports to its lead"
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := runModeResumable(f.config(id), start)
		if start.GetGoal() == task {
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "read_posts", Result: "bindings", Arguments: map[string]any{}}),
				sevenCall(sprintSevenCall{Tool: "post", Result: "posted", ArgumentsFile: "bound-post"}),
				sevenText("the worker posted"),
			}}
		}
		return config
	}
	arguments, err := json.Marshal(modelPolicyWorkerArguments("builder", task))
	if err != nil {
		t.Fatal(err)
	}
	lead, _, _ := f.createLead(t, "call start_worker "+string(arguments))
	defer runModeExplain(t, f, lead)()
	if _, start := f.startAgentOf(t, lead); start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The lead started in %v, want the saved Interactive.", start.GetRunMode())
	}
	answer := runModeCall(t, f.scripts, "start_worker")
	if answer.IsError {
		t.Fatalf("The interactive lead's start_worker answered %q.", answer.Text)
	}
	var worker string
	waitFor(t, runModeChangeWait, "the lead's worker", func() bool {
		worker = scalar[string](t, f.db, "SELECT coalesce((SELECT id FROM agents WHERE started_by_agent_id = $1), '')", lead)
		return worker != ""
	})
	if _, start := f.startAgentOf(t, worker); start.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.TerminalId != nil {
		t.Fatalf("The worker of an interactive lead started in %v, want the ACP mode (rule 7).", start.GetRunMode())
	}
	if mode := f.log.wait(t, runModeChangeWait, "the worker on the watch", worker, func(*webv1.Agent) bool { return true }).GetRunMode(); mode == webv1.RunMode_RUN_MODE_INTERACTIVE {
		t.Fatal("The agents watch shows the worker as interactive.")
	}
	workerStart, _ := f.startAgentOf(t, worker)
	bindings := f.record(t, workerStart, "bindings")
	var result struct {
		Bindings []map[string]any `json:"model_bindings"`
	}
	if !bindings.succeeded() || json.Unmarshal([]byte(bindings.text()), &result) != nil {
		t.Fatalf("The worker could not read its continuation bindings: %s", bindings.Result)
	}
	var binding map[string]any
	for _, candidate := range result.Bindings {
		if candidate["recipient_agent_id"] == lead {
			binding = candidate
		}
	}
	if binding == nil {
		t.Fatal("The worker's tool result did not supply its lead's continuation binding.")
	}
	// The prompt assertion below observes an idle recipient. A post during the opening
	// turn is correctly delivered through a hook instead of the program's input box.
	f.log.wait(t, runModeChangeWait, "the lead to finish its opening turn before the question", lead, sprintFiveIdle)
	f.writeArguments(t, workerStart, "bound-post", map[string]any{"to_lead": true, "kind": "question", "text": posted,
		"needs_reply": true, "continuations": []any{binding}})
	post := f.record(t, workerStart, "posted")
	var postedResult struct {
		Woken []string `json:"woken_agent_ids"`
	}
	if !post.succeeded() || json.Unmarshal([]byte(post.text()), &postedResult) != nil || !slices.Contains(postedResult.Woken, lead) {
		t.Fatalf("The bound post did not wake its lead: %s", post.Result)
	}
	waitFor(t, runModeChangeWait, "the worker's post to reach the interactive lead's program", func() bool {
		return slices.ContainsFunc(runModePrompts(t, f.scripts), func(prompt string) bool { return strings.Contains(prompt, posted) })
	})

	f.stopAgent(t, lead)
	f.log.wait(t, runModeChangeWait, "the interactive lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
}

// TestRunModeChangeKeepsTheCheckoutAndWaitsForIdle checks rules 2 to 5. An ACP lead changes to the
// interactive mode and back on the same session. While its program works on a message, the change
// to the ACP mode waits: the agent stays interactive with the change running. Once the program is
// idle, the keeper closes it and the ACP start resumes the session. An ignored file of the lead's
// checkout stays through both changes.
func TestRunModeChangeKeepsTheCheckoutAndWaitsForIdle(t *testing.T) {
	t.Parallel()
	const goal, ignored = "x4 lead goal", "x4-cache"
	f := newAccountUsageFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		return runModeResumable(f.config(id), start)
	}
	lead, leadStart, _ := f.createLead(t, goal)
	defer runModeExplain(t, f, lead)()
	f.log.wait(t, runModeChangeWait, "the ACP lead to finish its goal", lead, sprintFiveIdle)
	folder := f.folder(leadStart)
	common := sprintSevenGit(t, folder, "rev-parse", "--path-format=absolute", "--git-common-dir")
	exclude := filepath.Join(common, "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil {
		t.Fatal("Could not make the folder of the exclude file.")
	}
	file, err := os.OpenFile(exclude, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal("Could not open the exclude file.")
	}
	_, _ = file.WriteString("\n" + ignored + "\n")
	_ = file.Close()
	cache := filepath.Join(folder, ignored)
	if os.WriteFile(cache, []byte("kept"), 0o600) != nil {
		t.Fatal("Could not write the ignored file.")
	}
	requireIgnored := func(when string) {
		t.Helper()
		if data, err := os.ReadFile(cache); err != nil || string(data) != "kept" {
			t.Fatalf("The ignored file of the lead's checkout is gone %s (rule 5).", when)
		}
	}

	runModeChange(t, f.agents, lead, webv1.RunMode_RUN_MODE_INTERACTIVE)
	f.log.wait(t, runModeChangeWait, "the lead in the interactive mode", lead, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	})
	_, native := f.startAgentOf(t, lead)
	if native.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || native.GetResumeSessionId() == "" || native.GetGoal() != "" {
		t.Fatalf("The change did not resume the lead's session in the program without a turn: %v.", native)
	}
	requireIgnored("after the change to the interactive mode")

	// A message that the program would run as its own command reaches it as a prompt: the keeper
	// types a backslash before its leading /, which the model then reads, and the program does not
	// end (issue 1913 and the decision of 2026-12-06).
	exit, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: lead, Text: "/exit"}))
	if err != nil {
		t.Fatalf("The message /exit to the interactive lead was refused: %v.", err)
	}
	waitFor(t, runModeChangeWait, "the program to take /exit as a prompt", func() bool {
		return slices.Contains(runModePrompts(t, f.scripts), `\/exit`)
	})
	if ended := runModeEnded(t, f.scripts); len(ended) != 0 {
		t.Fatalf("The message /exit ended the program: %q.", ended)
	}
	// The turn of /exit ends at the server, and the lead is idle, before the next message, so that
	// the next message is the Prompt of a turn of its own and not a message that the Stop of the
	// turn of /exit takes as steered (finding 4 of the review of x6).
	waitFor(t, runModeChangeWait, "the server to end the turn of /exit with its answer", func() bool {
		return turnAnswer(t, f, lead, int64(exit.Msg.GetTurn())) == `answer to \/exit` &&
			scalar[bool](t, f.db, "SELECT active_turn IS NULL OR active_turn > $2 FROM agents WHERE id = $1", lead, int64(exit.Msg.GetTurn()))
	})
	f.log.wait(t, runModeChangeWait, "the lead to be idle after the turn of /exit", lead, sprintFiveIdle)

	const release = "x4-release"
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: lead, Text: "hold " + release})); err != nil {
		t.Fatalf("The message to the interactive lead was refused: %v.", err)
	}
	waitFor(t, runModeChangeWait, "the program to take the message", func() bool {
		return slices.Contains(runModePrompts(t, f.scripts), "hold "+release)
	})
	runModeChange(t, f.agents, lead, webv1.RunMode_RUN_MODE_ACP)
	time.Sleep(3 * time.Second)
	if agent := f.log.latest(lead); agent.GetRunMode() != webv1.RunMode_RUN_MODE_INTERACTIVE ||
		agent.GetRunModeChange() != webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_CHANGING {
		t.Fatalf("While the program works, the lead is %v with the change %v, want interactive and changing (rule 4).",
			agent.GetRunMode(), agent.GetRunModeChange())
	}
	if _, start := f.startAgentOf(t, lead); start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatal("The ACP start came before the program was idle.")
	}
	if os.WriteFile(filepath.Join(f.scripts, release), nil, 0o600) != nil {
		t.Fatal("Could not release the program's turn.")
	}
	f.log.wait(t, runModeChangeWait, "the lead back in the ACP mode", lead, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_ACP && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	})
	if _, acp := f.startAgentOf(t, lead); acp.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE ||
		acp.GetResumeSessionId() != native.GetResumeSessionId() || acp.GetGoal() != "" || acp.GetWriterFence() <= native.GetWriterFence() {
		t.Fatalf("The ACP start did not resume the same session with a grown fence: %v.", acp)
	}
	requireIgnored("after the change back to the ACP mode")
	if ended := runModeEnded(t, f.scripts); !slices.Equal(ended, []string{"prompt_input_exit"}) {
		t.Fatalf("The change closed the program with the session ends %q, want its SessionEnd of /exit.", ended)
	}

	f.stopAgent(t, lead)
	f.log.wait(t, runModeChangeWait, "the lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
}

// runModeExplain logs the agent's row and the machine's commands when a case fails. A case defers
// it, because the test's context ends before its cleanups run.
func runModeExplain(t *testing.T, f *accountUsageFixture, agentID string) func() {
	return func() {
		if !t.Failed() {
			return
		}
		t.Log(scalar[string](t, f.db, `
SELECT concat_ws(' ', 'state', state, 'run_mode', run_mode, 'start_mode', start_mode, 'change', run_mode_change,
    coalesce(run_mode_change_cause, '-'), 'handoff', coalesce(handoff_mode::text, '-'), 'closed', writer_closed::text, 'fence', writer_fence)
    FROM agents WHERE id = $1`, agentID))
		t.Log(scalar[string](t, f.db, `
SELECT coalesce(string_agg(action || '=' || coalesce(outcome::text, '-'), ' ' ORDER BY seq), '') FROM link_commands`))
		t.Log(runModePrompts(t, f.scripts))
	}
}

// runModeSaveInteractive saves Interactive as Claude Code's run mode.
func runModeSaveInteractive(t *testing.T, f *accountUsageFixture) {
	t.Helper()
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: &webv1.HarnessSettings{
		Harnesses: []*webv1.HarnessDefault{{Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE}},
	}})); err != nil {
		t.Fatalf("Saving Interactive for Claude Code failed: %v.", err)
	}
}

// runModeResumable lets the ACP stand-in resume the session that a start names. A new session is a
// lowercase UUID, as Claude Code's are, because the interactive program resumes only such a session.
func runModeResumable(config sprintSevenConfig, start *linkv1.StartAgent) sprintSevenConfig {
	session := start.GetResumeSessionId()
	if session == "" {
		session = newPairedID()
	}
	config.SessionID, config.Sessions = session, append(config.Sessions, session)
	return config
}

// runModeChange asks the server to change an agent's run mode.
func runModeChange(t *testing.T, agents lgtmv1connect.AgentServiceClient, agentID string, mode webv1.RunMode) {
	t.Helper()
	if _, err := agents.ChangeAgentRunMode(t.Context(), keyed(&webv1.ChangeAgentRunModeRequest{AgentId: agentID, RunMode: mode})); err != nil {
		t.Fatalf("ChangeAgentRunMode to %v failed: %v.", mode, err)
	}
}

// runModePrompts returns the prompts that the stand-in's interactive programs read.
func runModePrompts(t *testing.T, scripts string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(scripts, "native-*.json"))
	var prompts []string
	for _, path := range found {
		var record interactiveToolsRecord
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &record) == nil {
			prompts = append(prompts, record.Prompts...)
		}
	}
	return prompts
}

// runModeEnded returns the reasons of the SessionEnd hooks of the stand-in's interactive programs.
func runModeEnded(t *testing.T, scripts string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(scripts, "native-*.json"))
	var ended []string
	for _, path := range found {
		var record interactiveToolsRecord
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &record) == nil && record.Ended != "" {
			ended = append(ended, record.Ended)
		}
	}
	return ended
}

// runModeCall waits for the answer to the stand-in program's call of a tool.
func runModeCall(t *testing.T, scripts, tool string) (answer struct {
	Tool    string `json:"tool"`
	IsError bool   `json:"is_error"`
	Text    string `json:"text"`
}) {
	t.Helper()
	waitFor(t, runModeChangeWait, "the interactive program's call of "+tool, func() bool {
		found, _ := filepath.Glob(filepath.Join(scripts, "native-calls-*.jsonl"))
		for _, path := range found {
			file, err := os.Open(path)
			if err != nil {
				continue
			}
			lines := bufio.NewScanner(file)
			for lines.Scan() {
				if json.Unmarshal(lines.Bytes(), &answer) == nil && answer.Tool == tool {
					_ = file.Close()
					return true
				}
			}
			_ = file.Close()
		}
		return false
	})
	return answer
}
