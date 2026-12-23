package agents

import (
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// olderShapeAnswer is an answer of session/new in the older shape of the protocol: modes and
// models, and no configOptions.
func olderShapeAnswer(mode, model string) acpFields {
	return acpFields{
		"sessionId": acpFixtureSession,
		"modes": acpFields{"currentModeId": mode, "availableModes": []acpFields{
			{"id": "default", "name": "Ask"}, {"id": "acceptEdits", "name": "Edit"}, {"id": "plan", "name": "Plan"},
			{"id": "auto", "name": "Auto"}, {"id": "bypassPermissions", "name": "Full access"},
		}},
		"models": acpFields{"currentModelId": model, "availableModels": []acpFields{
			{"modelId": "local", "name": "Local"}, {"modelId": "remote", "name": "Remote"},
		}},
	}
}

// Rule 4 of stage 2, part 7: the runner reads configOptions when an answer holds them, and
// otherwise reads modes as the choice mode and models as the choice model. A harness that reports
// no efforts has none.
func TestChoicesOfBothShapes(t *testing.T) {
	t.Parallel()
	read := func(answer acpFields) ([]acpConfig, bool) {
		t.Helper()
		data, err := json.Marshal(answer)
		if err != nil {
			t.Fatal("could not encode the answer")
		}
		var opened acpOpenedChoices
		if err := json.Unmarshal(data, &opened); err != nil {
			t.Fatal("could not decode the answer")
		}
		return opened.choices()
	}
	config, older := read(olderShapeAnswer("default", "local"))
	session := &acpSession{config: config}
	mode, model := session.selectConfig("mode"), session.selectConfig("model")
	if !older || mode.Current != "default" || !mode.offers("bypassPermissions") || mode.offers("local") ||
		model.Current != "local" || !model.offers("remote") || session.selectConfig("thought_level").ID != "" {
		t.Fatal("the older shape was not read as the choices mode and model without efforts")
	}
	labels := map[string]string{}
	model.choices(func(choice acpConfigChoice) bool {
		labels[choice.ID] = choice.Label
		return false
	})
	if labels["remote"] != "Remote" || labels["local"] != "Local" {
		t.Fatal("the models of the older shape lost their names")
	}

	both := olderShapeAnswer("default", "local")
	both["configOptions"] = acpFixtureConfig("auto", "remote", "medium")
	config, older = read(both)
	session = &acpSession{config: config}
	if older || session.selectConfig("mode").Current != "auto" || session.selectConfig("thought_level").Current != "medium" {
		t.Fatal("an answer with configOptions was not read from them")
	}

	// An answer with neither shape has no choices.
	if config, older := read(acpFields{"sessionId": acpFixtureSession}); len(config) != 0 || older {
		t.Fatal("an answer without choices produced choices")
	}
}

// Rule 4: a session of the older shape changes its mode with session/set_mode and its model with the
// method of a change of model, at the start, for a new level and for a new model.
func TestOlderShapeChangesChoices(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	setMode := func(mode string) acpFields { return acpFields{"sessionId": acpFixtureSession, "modeId": mode} }
	setModel := func(model string) acpFields { return acpFields{"sessionId": acpFixtureSession, "modelId": model} }
	script := acpScript{}.initialize().expect("session/new", nil).reply(olderShapeAnswer("default", "local")).
		expect(acpSetModeMethod, setMode("auto")).reply(acpFields{}).
		expect(acpSetModelMethod, setModel("remote")).reply(acpFields{}).
		turn(acpFixtureGoal).mark("turn").
		// A lowering during the turn.
		expect(acpSetModeMethod, setMode("default")).reply(acpFields{}).mark("lowered").
		// A raising that the harness refuses keeps the level.
		expect(acpSetModeMethod, setMode("bypassPermissions")).failure(-32603).mark("refused").
		// initialize, session/new, the mode and the model come before the prompt.
		frame(acpFields{"id": steerPromptID + 1, "result": acpFields{"stopReason": "end_turn"}}).
		// A new model between turns.
		expect(acpSetModelMethod, setModel("local")).reply(acpFields{}).mark("model")
	f := build.start(t, script)
	session, err := openSession(f.ctx, f.guard, f.dir)
	requireACPSession(t, session, err)
	start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
	start.ModelId = proto.String("remote")
	choices, err := session.configure(f.ctx, start)
	requireACPChoices(t, choices, err, "auto", "remote", "")

	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(new(outputEventRecorder)))
	f.requireMarker(t, "turn")
	if !session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE) {
		t.Fatal("the lowering through session/set_mode was not confirmed")
	}
	f.requireMarker(t, "lowered")
	if session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS) {
		t.Fatal("a mode that the harness refused was confirmed")
	}
	f.requireMarker(t, "refused")
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	if session.setChoices(f.ctx, "local", proto.String("high")) {
		t.Fatal("an effort was confirmed on a harness that reports none")
	}
	if !session.setChoices(f.ctx, "local", nil) {
		t.Fatal("the change of model through the older shape was not confirmed")
	}
	f.requireMarker(t, "model")
	for _, frame := range f.wire.frames(t) {
		if frame.Method == acpSetConfigMethod {
			t.Fatal("a session of the older shape was sent session/set_config_option")
		}
	}
}
