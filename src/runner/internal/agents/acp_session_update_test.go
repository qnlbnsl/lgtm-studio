package agents

import (
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSessionStateUpdateBeforeStartReport covers issue 1853. A Claude Code lead's first start failed
// once with the reason folder changed on an unchanged checkout. The pinned adapter 0.113.0 asks
// for a session title when it queues the first prompt and sends the title as a session_info_update
// when the small model answers, apart from the turn's own stream. When that answer came before
// Claude Code's start report, the update counted as an update of the turn before its proof.
//
// An update of the session's own state is no output of the turn. Before the start report it is
// dropped, as it is outside a turn, and the report that follows proves the turn. An update of the
// turn's output before the report still ends the turn with folder changed (TestSprint5FolderProof).
func TestSessionStateUpdateBeforeStartReport(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	update := func(kind, fields string) func(acpScript) acpScript {
		return func(s acpScript) acpScript {
			return s.frame(acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` +
				acpFixtureSession + `","update":{"sessionUpdate":"` + kind + `"` + fields + `}}`)})
		}
	}
	cases := []struct {
		name   string
		later  bool
		before func(acpScript) acpScript
		proved bool
	}{
		{name: "title_of_the_first_prompt", proved: true,
			before: update("session_info_update", `,"title":"Fixture title","updatedAt":"2026-12-01T19:36:00.000Z"`)},
		{name: "list_of_commands", proved: true, before: update("available_commands_update", `,"availableCommands":[]`)},
		{name: "list_of_commands_on_a_later_turn", later: true, proved: true,
			before: update("available_commands_update", `,"availableCommands":[]`)},
		{name: "unknown_kind_still_refused", before: update("fixture_unknown_update", "")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prompt, turn, script := acpFixtureGoal, uint64(1), acpAutoScript()
			if tc.later {
				prompt, turn, script = acpLaterPrompt, 2, acpFirstCleanTurn()
			}
			script = tc.before(script.turn(prompt)).
				startReport(acpFixtureSession, acpCleanReport(acpHeldPlaceholder)).text(acpCleanText)
			if tc.proved {
				script = script.reply(acpFields{"stopReason": "end_turn"})
			} else {
				script = script.wait("../end-release").reply(acpFields{"stopReason": "cancelled"})
			}
			f := build.startReported(t, script)
			session := f.cleanSession(t)
			if tc.later {
				f.requireFirstCleanTurn(t, session)
			}
			recorded := new(outputEventRecorder)
			terminal := requireACPPrompt(t, f, session, prompt, acpCleanOutput(recorded, turn))
			if tc.proved {
				requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				requireACPCleanText(t, recorded)
				return
			}
			f.requireTurnCancel(t)
			f.releaseRoot(t, "end-release")
			requireACPTurnRefused(t, f.ctx, session, terminal, recorded, changed)
		})
	}
}
