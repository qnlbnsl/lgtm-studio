package agents

import (
	"encoding/json"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// levelModeUpdate is Claude Code's report of a new mode.
func levelModeUpdate(mode string) acpFields {
	return acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": acpFields{
		"sessionUpdate": "current_mode_update", "currentModeId": mode,
	}}}
}

// levelConfigUpdate is a report of the configuration in Codex's shape: the kind comes first, and a
// long list of models comes before the mode, beyond the reader's buffer.
func levelConfigUpdate(t *testing.T, mode string) acpFields {
	t.Helper()
	var models []acpFields
	for i := range 64 {
		models = append(models, acpChoice("model-"+strings.Repeat("m", 8)+string(rune('a'+i%26)), strings.Repeat("A long description. ", 6)))
	}
	options, err := json.Marshal(append([]acpFields{acpSelect("model", "model", "local", models...)}, acpFixtureConfig(mode, "local", "medium")...))
	if err != nil {
		t.Fatal("could not encode the configuration")
	}
	// A map would sort the kind after the options, which no adapter does.
	update := json.RawMessage(`{"sessionUpdate":"config_option_update","configOptions":` + string(options) + `}`)
	return acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": update}}
}

// SetLevel changes the mode of a living session during a turn and between turns, and the runner
// sets back a mode above the agent's level with the note "mode set back" (s1-perm-C3).
func TestSetLevelOnLivingSession(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	config := func(mode string) acpFields { return acpConfigResult(acpFixtureConfig(mode, "local", "medium")) }
	script := acpAutoScript().turn(acpFixtureGoal).mark("turn").
		// A lowering during the turn. Claude Code reports the mode before it answers.
		expect(acpSetConfigMethod, acpSelection("mode", "default")).
		frame(levelModeUpdate("default")).reply(config("default")).mark("lowered").
		// The session reports a mode above the level, and the runner sets it back.
		frame(levelModeUpdate("bypassPermissions")).
		expect(acpSetConfigMethod, acpSelection("mode", "default")).reply(config("default")).mark("set-back").
		// A raising that the adapter refuses keeps the level.
		expect(acpSetConfigMethod, acpSelection("mode", "acceptEdits")).failure(-32603).mark("refused").
		// A raising whose own report arrives before the answer is not set back.
		expect(acpSetConfigMethod, acpSelection("mode", "bypassPermissions")).
		frame(levelConfigUpdate(t, "bypassPermissions")).reply(config("bypassPermissions")).mark("raised").
		promptReply(acpFields{"stopReason": "end_turn"}).
		// A lowering between turns. A setting back after the raising would arrive here instead.
		expect(acpSetConfigMethod, acpSelection("mode", "plan")).
		frame(levelConfigUpdate(t, "plan")).reply(config("plan")).mark("read-only")
	f := build.start(t, script)
	session := f.autoSession(t)
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))
	f.requireMarker(t, "turn")

	requireLevel := func(want linkv1.PermissionLevel) {
		t.Helper()
		session.requests.mu.Lock()
		got := session.requests.level
		session.requests.mu.Unlock()
		if got != want {
			t.Fatalf("a request to change the mode is bounded by %s, want %s", got, want)
		}
	}

	if !session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE) {
		t.Fatal("the lowering was not confirmed")
	}
	f.requireMarker(t, "lowered")
	requireLevel(linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)

	f.requireMarker(t, "set-back")
	if session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING) {
		t.Fatal("a raising that the adapter refused was confirmed")
	}
	f.requireMarker(t, "refused")
	requireLevel(linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)

	if !session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS) {
		t.Fatal("the raising was not confirmed")
	}
	f.requireMarker(t, "raised")
	requireLevel(linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS)
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	if !session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
		t.Fatal("the lowering between turns was not confirmed")
	}
	f.requireMarker(t, "read-only")
	requireLevel(linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)

	events := recorded.snapshot()
	if len(events) != 1 {
		t.Fatalf("the turn's output holds %d events, want one note of the mode set back", len(events))
	}
	row := events[0].GetThreadOutput()
	if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
		row.GetNote().GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK ||
		row.GetNote().GetSubject() != "bypassPermissions" || row.GetTurn() != 1 || row.GetItemId() == "" {
		t.Fatalf("the note of the mode set back was %v", row)
	}
}

// The runner admits SetLevel with a level, and hands it to a keeper with the agent it names.
func TestSetLevelAdmission(t *testing.T) {
	t.Parallel()
	command := func(level linkv1.PermissionLevel) *linkv1.Command {
		return &linkv1.Command{Id: "set-level", Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
			AgentId: runnerAgent, StartId: runnerStart, Level: level,
		}}}
	}
	valid := command(linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING)
	if !validKeptCommand(valid) || agentOf(valid) != runnerAgent {
		t.Fatal("SetLevel is not a command that a keeper takes")
	}
	for _, level := range []linkv1.PermissionLevel{linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED, 99} {
		if validKeptCommand(command(level)) {
			t.Fatalf("SetLevel with the level %d was admitted", level)
		}
		if _, err := (&Runner{}).Admit(command(level), nil); err == nil {
			t.Fatalf("the runner admitted SetLevel with the level %d", level)
		}
	}
}

// SetLevel reaches a kept agent's session through its keeper, and the start's saved request takes
// the level, so that a keeper that resumes the session after a handover applies it (s1-perm-C3).
func TestKeeperSetsLevel(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("turn").
		expect(acpSetConfigMethod, acpSelection("mode", "default")).
		reply(acpConfigResult(acpFixtureConfig("default", "local", "medium"))).
		promptReply(acpFields{"stopReason": "end_turn"}).wait("stay")
	f := newKeeperFixture(t, script)
	r, cancel := f.open(t, "runner-run")
	defer cancel()
	if outcome := run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "turn")
	level := &linkv1.Command{Id: "set-level", Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
		AgentId: runnerAgent, StartId: runnerStart, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
	}}}
	if outcome := run(t, f.ctx, r, level); outcome != runnerDone {
		t.Fatalf("SetLevel through the keeper ended with %s", outcome)
	}
	saved, err := r.readStartRequest(runnerStart)
	if err != nil || saved.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE {
		t.Fatalf("the start's saved request holds the level %s", saved.GetPermissionLevel())
	}
	f.buffer.wait(t, f.ctx, "the end of the turn", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil })
}

// TestClaudeChatHasNoPlanMode checks that a global chat of Claude Code runs outside the plan mode,
// in which the model refuses the start's own tools, and that no wider mode is kept.
func TestClaudeChatHasNoPlanMode(t *testing.T) {
	t.Parallel()
	readOnly := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	config := func(mode string) acpFields { return acpConfigResult(acpFixtureConfig(mode, "local", "medium")) }
	script := acpScript{}.open(acpFixtureConfig("plan", "local", "medium")).
		config("mode", "default", acpFixtureConfig("default", "local", "medium")).
		turn(acpFixtureGoal).
		frame(levelModeUpdate("default")).
		frame(levelModeUpdate("acceptEdits")).
		expect(acpSetConfigMethod, acpSelection("mode", "default")).reply(config("default")).mark("set-back").
		promptReply(acpFields{"stopReason": "end_turn"})
	f := buildACPFixture(t).start(t, script)
	start := f.command(readOnly)
	session, err := openSession(f.ctx, f.guard, f.dir)
	requireACPSession(t, session, err)
	session.setup.globalChat = true
	choices, err := session.configure(f.ctx, start)
	requireACPChoices(t, choices, err, "default", "local", "medium")
	outcome := requireACPPrompt(t, f, session, start.Goal, acpPermissionOutput(new(outputEventRecorder)))
	f.requireMarker(t, "set-back")
	requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE) {
		t.Fatal("a global chat was raised above Read only")
	}

	for _, other := range []*acpSession{
		{harness: claudeHarness},
		{harness: codexHarness, setup: acpSessionSetup{globalChat: true}},
	} {
		if got, want := other.levelMode(readOnly), harnessPermissionMode(other.harness, readOnly); got != want || other.modeLevel("default") == readOnly {
			t.Fatalf("%s: the mode of Read only is %q, want %q", other.harness, got, want)
		}
	}
}
