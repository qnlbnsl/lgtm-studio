package linktest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks E1 to E5 of the extras of a conversation, part 8 of stage 2
// (docs/specs/2026-12-02-conversation-extras-design.md, "Paired checks"), run the real server and
// the real runner against a real PostgreSQL, with the stand-in as the adapter of every agent. The
// stand-in changes its options between turns and can refuse a value, reports the context in
// usage_update, reports a compaction in compaction_update, and runs /compact as a turn
// (testdata/stand-in/extras.go). The browser halves of E1, E3 and E4 belong to the website's item.
//
// The fixture is the one of sprint 7, so a lead can start a worker. The harness offers the models
// standard and fixture-model, each with the efforts low and high (itemSevenSmallSession).

const (
	// stageTwoExtrasServer is the server name with which a call action of the stand-in becomes a
	// step of these checks.
	stageTwoExtrasServer = "stand-in-extras"
	// stageTwoRefuseOptions is the stand-in's marker file that lists the values it refuses.
	stageTwoRefuseOptions = "refuse-options"
	// stageTwoCompactSummary is the summary that the stand-in's completed compaction carries.
	stageTwoCompactSummary = "stand-in compaction summary"
	// stageTwoAnswering is the refusal of a compaction of a working agent.
	stageTwoAnswering = "The agent is already answering."
)

// stageTwoUsage reports the context of the conversation.
func stageTwoUsage(used, size uint64) sprintSevenAction {
	return sevenCall(sprintSevenCall{Server: stageTwoExtrasServer, Tool: "usage", Arguments: map[string]any{"used": used, "size": size}})
}

// stageTwoCompaction reports a compaction's status.
func stageTwoCompaction(id, status string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Server: stageTwoExtrasServer, Tool: "compaction", Arguments: map[string]any{"id": id, "status": status}})
}

type stageTwoExtrasFixture struct {
	*sprintSevenFixture
}

// newStageTwoExtrasFixture follows newSprintSevenFixture, and waits until the machine's harness
// offers the stand-in's models.
func newStageTwoExtrasFixture(t *testing.T) *stageTwoExtrasFixture {
	t.Helper()
	f := &stageTwoExtrasFixture{sprintSevenFixture: newSprintSevenFixture(t, lifecycleOptions{})}
	f.waitChoice(t)
	return f
}

// newStageTwoChoicesFixture adds a Codex account to the fixture. The owner starts a lead on it with
// a choice of their own, because a Models assignment takes no direct change of its model
// (docs/specs/2026-12-08-models-step-design.md). It returns the account.
func newStageTwoChoicesFixture(t *testing.T) (*stageTwoExtrasFixture, string) {
	t.Helper()
	f := newStageTwoExtrasFixture(t)
	session := itemSevenSmallSession()
	session.models = append(session.models, modelPolicySession().models...)
	session.efforts = modelPolicySession().efforts
	life := f.sprintSixFixture.lifecycleFixture
	life.mu.Lock()
	life.scenario = func(id string, start *linkv1.StartAgent) []byte {
		body := f.scenario(id, start)
		var config map[string]any
		if json.Unmarshal(body, &config) != nil {
			panic("the stand-in configuration cannot be decoded")
		}
		launch, model, effort := session, start.GetModelId(), start.GetEffortId()
		if start.GetHarness() == "codex" {
			config["codex"], launch.modes = true, sprintEightCodexModes
		}
		if model == "" {
			model, effort = launch.models[0].id, launch.efforts[0].id
		}
		config["options"] = launch.config(launch.modes[0].id, model, effort, launch.efforts)
		body, err := json.Marshal(config)
		if err != nil {
			panic("the stand-in configuration cannot be encoded")
		}
		return body
	}
	life.mu.Unlock()

	describe := f.standIn("describe")
	describe.SessionID, describe.Journal = sprintSixDescribe, ""
	offered := session
	offered.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	describe.Options = offered.config(offered.modes[0].id, offered.models[0].id, offered.efforts[0].id, offered.efforts)
	body, err := json.Marshal(describe)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
	program := "#!/bin/sh\nprintf '%s\\n' '" + sprintEightCodexVersion + "'\n"
	if os.WriteFile(filepath.Join(f.opts.Getenv("HOME"), "bin", "codex"), []byte(program), 0o700) != nil {
		t.Fatal("Could not install the Codex version probe.")
	}
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: f.id})); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}

	approval := filepath.Join(t.TempDir(), "approve")
	body, err = json.Marshal(codexDeviceFile{VerificationURL: codexDeviceURL, UserCode: "CODE-0001", Approve: approval,
		Session: codexTokensFor("choices").document()})
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "device-codex.json"), body) != nil || writeLifecycleFile(approval, nil) != nil {
		t.Fatal("Could not write the device sign-in of the stand-in.")
	}
	body, err = json.Marshal(accountUsageCodex{Type: "chatgpt",
		Limits: codexLimits(accountUsageCodexA, codexBucket("codex", 20, accountUsageHours(4), 40, accountUsageHours(120)))})
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "usage-codex.json"), body) != nil {
		t.Fatal("Could not write the account of Codex.")
	}
	// The copy named codex plays the program that runs the device sign-in.
	standIn, err := os.ReadFile(f.opts.Runner.AdapterPath)
	if err != nil || os.WriteFile(filepath.Join(f.scripts, "codex"), standIn, 0o700) != nil {
		t.Fatal("Could not install the stand-in of the Codex program.")
	}
	signIns := &signInFixture{signIns: lgtmv1connect.NewSignInServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}
	added, err := signIns.signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{Harness: "codex", Name: "Owner's choice", SyncSession: true}))
	if err != nil {
		t.Fatalf("AddSignIn of Codex failed (%v).", err)
	}
	account := added.Msg.GetSignIn().GetId()
	signIns.waitAttempt(t, account, signIns.deviceSignIn(t, account, &codexMachine{id: f.id}), attemptSignedIn)
	seedOwnerProfile(t, f.db, account, f.id)
	return f, account
}

// createChosenLead creates a project whose lead runs on the owner's choice of an account, with the
// harness's default model, and returns the lead and its start.
func (f *stageTwoExtrasFixture) createChosenLead(t *testing.T, account, goal string) (string, string) {
	t.Helper()
	f.lifecycleFixture.prepareProjectAccounts(t, false)
	mode := webv1.RunMode_RUN_MODE_ACP
	var lead string
	waitFor(t, sprintSixWait, "the machine to accept the project", func() bool {
		reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: f.repositoryID,
			Goal: goal, Harness: "codex", SignInId: &account, OwnerHarnessDefault: true, RunMode: &mode}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil {
			t.Fatalf("CreateProject refused the owner's own choice (%v).", err)
		}
		lead = reply.Msg.GetLeadAgentId()
		return true
	})
	start, _ := f.startAgentOf(t, lead)
	return lead, start
}

// config is the default configuration of a start. Every start of one agent opens or finds the same
// session, so that a resume finds the session of the agent's earlier start.
func (f *stageTwoExtrasFixture) config(id string, start *linkv1.StartAgent) sprintSevenConfig {
	config := f.sprintSevenFixture.config(id)
	config.SessionID = "stage-two-extras-" + start.GetAgentId()
	config.Sessions = []string{config.SessionID}
	return config
}

// setChoices changes an agent's model and effort through the public interface.
func (f *stageTwoExtrasFixture) setChoices(t *testing.T, agentID, model string, effort *string) error {
	t.Helper()
	req := connect.NewRequest(&webv1.SetAgentChoicesRequest{AgentId: agentID, ModelId: model, EffortId: effort})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	_, err := f.sprintSixFixture.agents.SetAgentChoices(t.Context(), req)
	return err
}

// mustSetChoices changes an agent's model and effort, and fails the check on a refusal.
func (f *stageTwoExtrasFixture) mustSetChoices(t *testing.T, agentID, model, effort string) {
	t.Helper()
	if err := f.setChoices(t, agentID, model, &effort); err != nil {
		t.Fatalf("The server refused the model %q and the effort %q (%s: %v).", model, effort, connect.CodeOf(err), err)
	}
}

// compact asks the server to compact an agent's conversation.
func (f *stageTwoExtrasFixture) compact(t *testing.T, agentID string) (uint64, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.CompactAgentRequest{AgentId: agentID})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := f.sprintSixFixture.agents.CompactAgent(t.Context(), req)
	if err != nil {
		return 0, err
	}
	return reply.Msg.GetTurn(), nil
}

// refuse makes the stand-in of a start refuse a change to any of the values.
func (f *stageTwoExtrasFixture) refuse(t *testing.T, startID string, values ...string) {
	t.Helper()
	body, err := json.Marshal(values)
	if err != nil || writeLifecycleFile(f.marker(startID, stageTwoRefuseOptions), body) != nil {
		t.Fatal("Could not write the values that the stand-in refuses.")
	}
}

// commands counts the commands of one action that the server stored for the machine.
func (f *stageTwoExtrasFixture) commands(t *testing.T, action string) int {
	t.Helper()
	return itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action=$2", f.id, action)
}

// stageTwoChoice is one session/set_config_option that the stand-in received, with its place in
// the journal.
type stageTwoChoice struct {
	at       int
	configID string
	value    string
}

// stageTwoChoices lists the changes of the options that the stand-in received after the place from.
func stageTwoChoices(t *testing.T, journal []sprintSixFrame, from int) []stageTwoChoice {
	t.Helper()
	var choices []stageTwoChoice
	for at := from + 1; at < len(journal); at++ {
		if journal[at].Method != "session/set_config_option" {
			continue
		}
		var params struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		if json.Unmarshal(journal[at].Params, &params) != nil {
			t.Fatal("A change of the session's options is not an object.")
		}
		choices = append(choices, stageTwoChoice{at: at, configID: params.ConfigID, value: params.Value})
	}
	return choices
}

// stageTwoPair reports whether the changes are exactly the model, then the effort.
func stageTwoPair(choices []stageTwoChoice, model, effort string) bool {
	return len(choices) == 2 && choices[0].configID == "model" && choices[0].value == model &&
		choices[1].configID == "effort" && choices[1].value == effort
}

// stageTwoPrompt returns the place of the first prompt with the text, or -1.
func stageTwoPrompt(t *testing.T, journal []sprintSixFrame, text string) int {
	t.Helper()
	return slices.IndexFunc(journal, func(frame sprintSixFrame) bool {
		return frame.Method == "session/prompt" && frame.text(t) == text
	})
}

// stageTwoSent returns the place of the stand-in's record that it answered the request at the
// place prompt, or -1.
func stageTwoSent(journal []sprintSixFrame, prompt int) int {
	if prompt < 0 {
		return -1
	}
	return slices.IndexFunc(journal, func(frame sprintSixFrame) bool {
		return frame.Sent && bytes.Equal(frame.ID, journal[prompt].ID)
	})
}

// stageTwoNotes counts the notes of a kind in the items.
func stageTwoNotes(items []*webv1.ThreadItem, kind webv1.ThreadNoteKind) []*webv1.ThreadItem {
	return slices.DeleteFunc(slices.Clone(items), func(item *webv1.ThreadItem) bool { return item.GetNote().GetKind() != kind })
}

// stageTwoReading matches an agent whose stored context is the reading.
func stageTwoReading(used, window uint64) func(*webv1.Agent) bool {
	return func(agent *webv1.Agent) bool {
		return agent.GetContext().GetUsedTokens() == used && agent.GetContext().GetWindowTokens() == window
	}
}

// stageTwoIdle matches an idle agent without an active turn.
func stageTwoIdle(agent *webv1.Agent) bool {
	return sprintFiveIdle(agent) && agent.ActiveTurn == nil
}

// checkStageTwoExtrasStandIn proves the stand-in's steps of these checks, so that a paired check
// that fails names the product and not the stand-in. It needs no database.
func checkStageTwoExtrasStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	config := sprintSevenControlConfig([]sprintSevenAction{
		stageTwoUsage(50000, 200000),
		stageTwoCompaction("c-1", "in_progress"),
		stageTwoCompaction("c-1", "completed"),
		sevenText("done"),
	})
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.open(t)

	// A refused value is answered with an error, and another value is applied.
	if os.WriteFile(d.marks+stageTwoRefuseOptions, []byte(`["fixture-model"]`), 0o600) != nil {
		t.Fatal("Could not write the values that the stand-in refuses.")
	}
	if code := d.failure(d.send("session/set_config_option", map[string]any{"sessionId": sprintSixSession, "configId": "model", "value": "fixture-model"})); code != -32602 {
		t.Fatalf("The stand-in answered a refused value with the code %d, want -32602.", code)
	}
	type option struct {
		ID           string `json:"id"`
		CurrentValue string `json:"currentValue"`
	}
	var applied struct {
		ConfigOptions []option `json:"configOptions"`
	}
	d.result(d.send("session/set_config_option", map[string]any{"sessionId": sprintSixSession, "configId": "effort", "value": "high"}), &applied)
	if !slices.Contains(applied.ConfigOptions, option{ID: "effort", CurrentValue: "high"}) {
		t.Fatal("The stand-in did not apply a value that it does not refuse.")
	}

	// A scripted turn reports the context and a compaction.
	id := d.prompt("goal")
	d.startReport(t)
	expect := func(what string, parts ...string) {
		t.Helper()
		output := d.read()
		for _, part := range parts {
			if !bytes.Contains(output.raw, []byte(part)) {
				t.Fatalf("The stand-in's %s lacks %s: %s", what, part, output.raw)
			}
		}
	}
	expect("reading", `"sessionUpdate":"usage_update","used":50000,"size":200000`)
	expect("compaction", `"sessionUpdate":"compaction_update","compactionId":"c-1","status":"in_progress"`)
	expect("completed compaction", `"compactionId":"c-1","status":"completed","summary":"`+stageTwoCompactSummary+`"`)
	d.chunk("done")
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The scripted turn did not end.")
	}

	// /compact runs a compaction whose completion repeats, and halves the context.
	id = d.prompt("/compact")
	d.startReport(t)
	expect("compaction", `"compactionId":"stand-in-compaction-1","status":"in_progress"`)
	expect("completed compaction", `"compactionId":"stand-in-compaction-1","status":"completed"`)
	expect("repeated completion", `"compactionId":"stand-in-compaction-1","status":"completed"`)
	expect("reading after the compaction", `"sessionUpdate":"usage_update","used":25000,"size":200000`)
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of /compact did not end.")
	}
}
