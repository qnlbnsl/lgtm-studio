package runner

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNativeLateHooksLeaveTheNextInboxAlone(t *testing.T) {
	t.Parallel()
	for _, event := range []string{"PostToolUse", "PostToolUseFailure", "Stop", "StopFailure"} {
		t.Run(event, func(t *testing.T) {
			t.Parallel()
			f := newTranscriptReviewFixture(t)
			h := reviewHookState(f)
			reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":"Old","prompt_id":"old"`)
			reviewApply(t, h, `"hook_event_name":"Stop","prompt_id":"old"`)
			reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":"New","prompt_id":"new"`)
			active := f.turn
			m := &nativeMessage{epoch: h.epoch, item: 3, text: "A new answer", open: f.steerTurnLocked(), placed: make(chan struct{})}
			h.inbox = []*nativeMessage{m}
			h.blocks = 1
			waiting := &nativeTurn{t: newRunnerTurn(4), returned: true}
			f.queued = waiting
			before := len(f.events)
			output, taken := reviewApply(t, h, `"hook_event_name":"`+event+`","prompt_id":"old"`)
			if output != "" || len(taken) != 0 || len(h.inbox) != 1 || h.blocks != 1 || active.stopped ||
				waiting.toolAfterReturn || f.turn != active || len(f.events) != before {
				t.Fatal("A hook from the previous prompt affected this turn or its queued answer.")
			}
			output, taken = reviewApply(t, h, `"hook_event_name":"PostToolUse","prompt_id":"new"`)
			if !strings.Contains(output, m.text) || len(taken) != 1 || taken[0] != m || !waiting.toolAfterReturn || len(f.events) != before {
				t.Fatal("Only the active tool should take the answer, without reporting it delivered before a receipt.")
			}
			h.commit(t.Context(), taken, false)
			if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED); got[m.item] != 1 {
				t.Fatalf("The confirmed answer should be reported once. Got %v.", got)
			}
		})
	}
}

func TestNativeToolResultsOnlyAdvanceTheirOwnTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Old","prompt_id":"old"`)
	f.append(t, `{"type":"assistant","uuid":"first","message":{"content":[{"type":"tool_use","id":"shell","name":"Bash"}]}}`)
	f.hook(t, `"hook_event_name":"Stop","prompt_id":"old"`)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"New","prompt_id":"new"`)
	f.append(t, `{"type":"assistant","uuid":"second","message":{"content":[{"type":"tool_use","id":"shell","name":"Bash"}]}}`)
	f.pollTranscript()
	var call string
	for _, event := range f.events {
		row := event.GetThreadOutput()
		if row.GetTerminalTurnId() == f.turn.transcript.terminalID && row.GetTool() != nil {
			call = row.GetItemId()
		}
	}
	if call == "" {
		t.Fatal("The new tool did not open.")
	}
	before := len(f.events)
	f.append(t, `{"type":"user","uuid":"late","promptId":"old","message":{"content":[{"type":"tool_result","tool_use_id":"shell","content":"old output"}]}}
{"type":"assistant","uuid":"late-call","promptId":"old","message":{"content":[{"type":"tool_use","id":"late","name":"Bash"}]}}
{"type":"user","uuid":"orphan","message":{"content":[{"type":"tool_result","tool_use_id":"missing","content":"orphan"}]}}`)
	f.pollTranscript()
	if len(f.events) != before {
		t.Fatalf("A stale call or result produced %d reports in the new turn.", len(f.events)-before)
	}
	f.append(t, `{"type":"user","uuid":"valid","promptId":"new","message":{"content":[{"type":"tool_result","tool_use_id":"shell","content":"success","is_error":true}]}}`)
	f.pollTranscript()
	rows := f.events[before:]
	if len(rows) != 3 || rows[0].GetThreadOutput().GetToolOutput().GetText() != "success" ||
		rows[1].GetThreadOutput().GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED || !rows[2].GetThreadOutput().GetInteractiveProgress() {
		t.Fatalf("The structured failure did not end the active call. Got %v.", rows)
	}
	for _, event := range rows[:2] {
		if row := event.GetThreadOutput(); row.GetItemId() != call || row.GetTerminalTurnId() != f.turn.transcript.terminalID {
			t.Fatal("The result lost the active turn or item identity.")
		}
	}
	before = len(f.events)
	f.append(t, `{"type":"user","uuid":"duplicate","message":{"content":[{"type":"tool_result","tool_use_id":"shell","content":"duplicate"}]}}`)
	f.pollTranscript()
	if len(f.events) != before {
		t.Fatal("A duplicate result counted as fresh progress.")
	}
}

func TestACPToolResultDoesNotCreateACall(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"orphan", strings.Repeat("x", 128<<10)} {
		script := toolUpdateFrame(`"toolCallId":"old",`+textContent(body)+`,"status":"completed","sessionUpdate":"tool_call_update"`) +
			toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"current","status":"in_progress","title":"Current"`) +
			toolUpdateFrame(`"rawOutput":"result","toolCallId":"current","status":"failed","sessionUpdate":"tool_call_update"`)
		rows, notes := runOutputReports(t, 4096, script)
		revisions, output := toolRows(t, rows)
		if len(revisions) != 2 || len(notes) != 1 || notes[0] != omittedToolDiagnostic || output != "result\n" ||
			revisions[0].GetTitle() != "Current" || revisions[1].GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED {
			t.Fatalf("Only the current call should receive a result. Got %v, %d bytes of output and %v.", revisions, len(output), notes)
		}
	}
}

func TestACPToolFailureSurvivesStaleUpdates(t *testing.T) {
	t.Parallel()
	script := toolCallFrame(1, "tool_call", "in_progress", "Current") +
		toolCallFrame(1, "tool_call_update", "completed", "") +
		toolCallFrame(1, "tool_call_update", "pending", "") +
		toolCallFrame(1, "tool_call_update", "cancelled", "") +
		toolCallFrame(1, "tool_call_update", "in_progress", "") +
		toolCallFrame(1, "tool_call_update", "completed", "")
	revisions, output := toolRows(t, runToolFrames(t, "", script))
	if len(revisions) != 3 || output != "" || revisions[2].GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED {
		t.Fatalf("A stale update reopened or cleared a terminal failure. Got %v.", revisions)
	}
	var calls codexCalls
	calls.observe(&toolFrame{id: "call", start: true, mcp: true, server: toolsServerName, tool: "read_worker", status: "in_progress"})
	calls.observe(&toolFrame{id: "call", status: "cancelled"})
	if len(calls.open) != 0 {
		t.Fatal("The cancelled tool still counted as waiting for approval.")
	}
}

func TestACPUnboundBodyRespectsTheOutputBudget(t *testing.T) {
	t.Parallel()
	script := toolUpdateFrame(`"toolCallId":"call",` + textContent(strings.Repeat("x", 128<<10)) + `,"status":"failed","sessionUpdate":"tool_call"`)
	rows, notes := runOutputReports(t, 4096, script)
	if len(rows) != 1 || len(notes) != 1 || notes[0] != unboundToolDiagnostic || rows[0].GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED {
		t.Fatalf("The oversized body should retain the result and produce a diagnostic. Got %v, %v.", rows, notes)
	}
}

func TestNativeQueuedAnswerEvidenceExpiresWithTheTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	h := reviewHookState(f)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Old","prompt_id":"old"`)
	f.append(t, `{"type":"attachment","uuid":"old","attachment":{"type":"queued_command","prompt":"Again"}}`)
	f.pollTranscript()
	f.hook(t, `"hook_event_name":"Stop","prompt_id":"old"`)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"New","prompt_id":"new"`)
	answer := &nativeTurn{t: newRunnerTurn(3), returned: true, submitted: true, fromQueue: true, dispatched: true, prompt: newNativePrompt("Again")}
	f.pending = []*nativeTurn{answer}
	reviewApply(t, h, `"hook_event_name":"PostToolUse","prompt_id":"new"`)
	f.append(t, `{"type":"attachment","uuid":"late","promptId":"old","attachment":{"type":"queued_command","prompt":"Again"}}`)
	f.pollTranscript()
	if _, _, deliveries := reviewOutcomes(f); len(deliveries) != 0 || answer.used {
		t.Fatal("An earlier turn's queued command confirmed a new delivery with the same text.")
	}
	f.append(t, `{"type":"attachment","uuid":"current","attachment":{"type":"queued_command","prompt":"Again"}}`)
	f.pollTranscript()
	if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED); got[3] != 1 {
		t.Fatalf("The current turn's queued command should confirm the delivery once. Got %v.", got)
	}
}

func TestACPOrphanDoesNotSplitTheAnswer(t *testing.T) {
	t.Parallel()
	script := outputTextFrame("Before ") +
		toolUpdateFrame(`"toolCallId":"old","rawOutput":"late","status":"completed","sessionUpdate":"tool_call_update"`) +
		outputTextFrame("after") +
		toolUpdateFrame(`"rawOutput":"current","status":"completed","toolCallId":"new","sessionUpdate":"tool_call"`)
	rows, notes := runOutputReports(t, 4096, script)
	if len(rows) != 4 || len(notes) != 1 || rows[0].GetText().GetText() != "Before after" {
		t.Fatalf("An orphan interrupted the answer or the next tool. Got %v, %v.", rows, notes)
	}
	_, output := toolRows(t, rows[1:])
	if output != "current\n" {
		t.Fatalf("The next tool received %q.", output)
	}
}
