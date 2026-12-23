package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The owner's stop is recorded, and the machine has not carried it out. The lead's next calls
// change nothing, although the server still counts the lead as working.
func TestStoppingAgentsToolsAreRefused(t *testing.T) {
	t.Parallel()
	f := newPartThreeAFixture(t)
	builder := map[string]any{"role": "builder", "task": "Work that must not begin.", "in_lead_checkout": true, "complexity": "low"}
	tab := map[string]any{"action": "read"}
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{
			// The runner repeats this call until the server holds the start. It never repeats a browser action.
			sevenCall(sprintSevenCall{Tool: "list_workers", Result: "started", Arguments: map[string]any{}}),
			sevenCall(sprintSevenCall{Tool: "browser_tab", Result: "tab-before", Arguments: tab}),
			sevenWait("stop-requested"),
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "worker-after", Arguments: builder}),
			sevenCall(sprintSevenCall{Tool: "browser_tab", Result: "tab-after", Arguments: tab}),
			sevenText("the lead was still running"),
		}}
		return config
	}
	lead, start, _ := f.createLead(t, "stopping goal")
	if text := toolAnswer(f.called(t, start, "tab-before")); !strings.Contains(text, "not sharing a browser tab") {
		t.Fatalf("The call before the stop did not reach the browser part: %s", text)
	}
	// The command identifier keeps the sweep from sending the stop during the test.
	execute(t, f.db, `
INSERT INTO agent_stop_intents (machine_id, start_id, agent_id, owner_requested_by, requested_at, unknown_start, command_id)
VALUES ($1, $2, $3, 'owner', now(), false, $4)`, f.id, start, lead, newPairedID())
	f.release(t, start, "stop-requested")
	if text := toolAnswer(f.called(t, start, "worker-after")); !strings.Contains(text, "This agent is stopping.") {
		t.Errorf("A stopping lead's start_worker returned %s", text)
	}
	if text := toolAnswer(f.called(t, start, "tab-after")); strings.Contains(text, "not sharing a browser tab") {
		t.Errorf("A stopping lead's browser action reached the browser part: %s", text)
	}
	if count := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE started_by_agent_id = $1", lead); count != 0 {
		t.Errorf("A stopping lead started %d workers.", count)
	}
}

func toolAnswer(record sprintSevenRecord) string { return string(record.Result) + string(record.Error) }
