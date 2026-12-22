package runner

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// SetChoices sets the model, then the effort, of a living session between turns, and it is done
// only when the adapter confirmed both values. A model that the session does not offer is refused
// without a call, and a refused effort leaves the change unconfirmed and sets the model back, so
// that a change that the server records as failed changes nothing (s2-extras-C1).
func TestSetChoicesBetweenTurns(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	script := acpAutoScript().turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"}).
		expect(acpSetConfigMethod, acpSelection("model", "remote")).
		reply(acpConfigResult(acpFixtureConfig("auto", "remote", "medium"))).
		expect(acpSetConfigMethod, acpSelection("effort", "high")).
		reply(acpConfigResult(acpFixtureConfig("auto", "remote", "high"))).mark("changed").
		// A model without an effort: only the model is set.
		expect(acpSetConfigMethod, acpSelection("model", "local")).
		reply(acpConfigResult(acpFixtureConfig("auto", "local", "medium"))).mark("model-only").
		// The adapter refuses the effort, and the runner sets the model back.
		expect(acpSetConfigMethod, acpSelection("model", "remote")).
		reply(acpConfigResult(acpFixtureConfig("auto", "remote", "medium"))).
		expect(acpSetConfigMethod, acpSelection("effort", "high")).failure(-32603).
		expect(acpSetConfigMethod, acpSelection("model", "local")).
		reply(acpConfigResult(acpFixtureConfig("auto", "local", "medium"))).mark("refused").
		// The adapter answers with the old value instead of the one asked for.
		expect(acpSetConfigMethod, acpSelection("model", "remote")).
		reply(acpConfigResult(acpFixtureConfig("auto", "local", "medium"))).mark("other").
		turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"})
	f := build.start(t, script)
	session := f.autoSession(t)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(new(outputEventRecorder)))
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	if !session.setChoices(f.ctx, "remote", proto.String("high")) {
		t.Fatal("the change of the model and the effort was not confirmed")
	}
	f.requireMarker(t, "changed")
	if !session.setChoices(f.ctx, "local", nil) {
		t.Fatal("the change of the model alone was not confirmed")
	}
	f.requireMarker(t, "model-only")
	if session.setChoices(f.ctx, "absent-model", nil) {
		t.Fatal("a model that the session does not offer was confirmed")
	}
	if session.setChoices(f.ctx, "remote", proto.String("high")) {
		t.Fatal("an effort that the adapter refused was confirmed")
	}
	f.requireMarker(t, "refused")
	if session.setChoices(f.ctx, "remote", nil) {
		t.Fatal("a model that the adapter did not apply was confirmed")
	}
	f.requireMarker(t, "other")
	requireACPNoSelection(t, f.wire, "absent-model")

	// The session still takes the next prompt.
	output := acpPermissionOutput(new(outputEventRecorder))
	output.Turn = 2
	terminal = requireACPPrompt(t, f, session, acpFixtureGoal, output)
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
}

// The runner admits SetChoices and Compact with a target, a model and a turn, and hands both to a
// keeper with the agent they name (s2-extras-C1).
func TestExtrasAdmission(t *testing.T) {
	t.Parallel()
	choices := func(model string, effort *string) *linkv1.Command {
		return &linkv1.Command{Id: "set-choices", Action: &linkv1.Command_SetChoices{SetChoices: &linkv1.SetChoices{
			AgentId: runnerAgent, StartId: runnerStart, ModelId: model, EffortId: effort,
		}}}
	}
	compact := func(turn uint64) *linkv1.Command {
		return &linkv1.Command{Id: "compact", Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
			AgentId: runnerAgent, StartId: runnerStart, Turn: turn,
		}}}
	}
	for _, valid := range []*linkv1.Command{choices("remote", nil), choices("remote", proto.String("high")), compact(3)} {
		if !validKeptCommand(valid) || agentOf(valid) != runnerAgent || KeptCommandStart(valid) != runnerStart {
			t.Fatalf("%v is not a command that a keeper takes", valid.GetAction())
		}
	}
	for _, invalid := range []*linkv1.Command{choices("", nil), choices("remote", proto.String("")), compact(0)} {
		if validKeptCommand(invalid) {
			t.Fatalf("%v was admitted for a keeper", invalid.GetAction())
		}
		if _, err := (&Runner{}).Admit(invalid, nil); err == nil {
			t.Fatalf("the runner admitted %v", invalid.GetAction())
		}
	}
}
