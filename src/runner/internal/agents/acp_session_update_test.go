package agents

import (
	"encoding/json"
	"log/slog"
	"strings"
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
		{name: "task_list_on_a_later_turn", later: true, proved: true,
			before: update("plan", `,"entries":[{"content":"Fixture task","priority":"medium","status":"pending"}]`)},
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

// TestPromptJoinsOwnWork covers issue 2954. Claude Code begins work on its own between two turns, for
// example when a background command ends, and it reports the start of that work. A prompt that arrives
// while the work runs joins it: updates of the work come first, and no other start report follows. The
// folder is the same, so the turn goes on. Work in another folder, and a turn that reports another
// folder later, still end with folder changed.
func TestPromptJoinsOwnWork(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	held := acpCleanReport(acpHeldPlaceholder)
	plugin := acpCleanReport(acpHeldPlaceholder)
	plugin.Plugins = acpPlugins("fixture-foreign-plugin")
	deny := []acpFields{acpPermissionOption("deny", "reject_once")}
	for _, tc := range []struct {
		name    string
		work    acpStartReport
		frames  func(acpScript) acpScript
		replace bool
		joins   bool
		passes  bool // The turn passes output on before its refusal.
		check   string
	}{
		{name: "text_of_the_work", work: held, joins: true,
			frames: func(s acpScript) acpScript { return s.text(acpCleanText) }},
		{name: "request_of_the_work", work: held, joins: true, frames: func(s acpScript) acpScript {
			return s.permission(73, "Read the held file", deny).permissionReply("deny").text(acpCleanText)
		}},
		{name: "a_report_of_the_turn_follows", work: held, joins: true, frames: func(s acpScript) acpScript {
			return s.text(acpCleanText).startReport(acpFixtureSession, held)
		}},
		{name: "the_turn_reports_another_folder", work: held, passes: true, check: "start_report_of_another_folder",
			frames: func(s acpScript) acpScript {
				return s.text(acpCleanText).startReport(acpFixtureSession, acpCleanReport(acpOtherPlaceholder))
			}},
		{name: "work_in_another_folder", work: acpCleanReport(acpOtherPlaceholder), check: "update_before_start_report",
			frames: func(s acpScript) acpScript { return s.text(acpCleanText) }},
		{name: "work_with_a_plugin", work: plugin, check: "update_before_start_report",
			frames: func(s acpScript) acpScript { return s.text(acpCleanText) }},
		{name: "checkout_replaced_during_the_work", work: held, replace: true, check: "update_before_start_report",
			frames: func(s acpScript) acpScript {
				return s.mark("../prompt-read").wait("../replace-release").text(acpCleanText)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// The answer to the request shows that the runner read the report before the prompt.
			script := tc.frames(acpFirstCleanTurn().startReport(acpFixtureSession, tc.work).
				permission(70, "Read the held file", deny).permissionReply("").turn(acpLaterPrompt))
			if tc.joins {
				script = script.reply(acpFields{"stopReason": "end_turn"})
			} else {
				script = script.wait("../end-release").reply(acpFields{"stopReason": "cancelled"})
			}
			f := build.startReported(t, script)
			session := f.cleanSession(t)
			log := new(lockedBuffer)
			session.logger = slog.New(slog.NewJSONHandler(log, nil))
			f.requireFirstCleanTurn(t, session)
			f.requirePermissionReply(t, "70", "")
			recorded := new(outputEventRecorder)
			terminal := requireACPPrompt(t, f, session, acpLaterPrompt, acpCleanOutput(recorded, 2))
			if tc.replace {
				f.requireRootMarker(t, "prompt-read")
				f.replaceCheckout(t)
				f.releaseRoot(t, "replace-release")
			}
			if tc.joins {
				requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				if text := acpJoinedText(recorded); text != acpCleanText {
					t.Fatalf("the turn passed on %q", text)
				}
				return
			}
			f.requireTurnCancel(t)
			f.releaseRoot(t, "end-release")
			if tc.passes {
				recorded = new(outputEventRecorder)
			}
			requireACPTurnRefused(t, f.ctx, session, terminal, recorded, changed)
			if line := log.String(); !strings.Contains(line, `"check":"`+tc.check+`"`) {
				t.Errorf("the log does not name the check %s: %s", tc.check, line)
			}
		})
	}
}
