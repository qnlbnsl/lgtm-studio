package runner

import (
	"bufio"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSprint5LiveToolLedger is the test of finding 2 of the review of the client item. It runs
// 320 calls that start in progress and later complete, in bursts of 40, so every burst passes
// the eight finished slots. The charge left before the sender's reset must be exactly the
// workspace, the tool storage and 160 bytes for each slot beyond eight, and the reported credit
// must never fall below the workspace.
func TestSprint5LiveToolLedger(t *testing.T) {
	t.Parallel()
	const burstSize, bursts = 40, 8
	var script strings.Builder
	for burst := range bursts {
		for i := range burstSize {
			index := burst*burstSize + i
			script.WriteString(toolCallFrame(index, "tool_call", "in_progress", longToolTitle(index)))
		}
		for i := range burstSize {
			script.WriteString(toolCallFrame(burst*burstSize+i, "tool_call_update", "completed", ""))
		}
	}

	var recorded outputEventRecorder
	var diagnostics []string
	var credit, beforeReset, peak int
	lowest := outputWorkspace
	opts := outputFixtureOptions(&recorded)
	opts.Diagnostic = func(note string) { diagnostics = append(diagnostics, note) }
	opts.Credit = func(current int) {
		// Check the preceding report so the final reset is excluded from the minimum.
		if peak != 0 {
			lowest = min(lowest, credit)
		}
		beforeReset, credit = credit, current
		peak = max(peak, current)
	}
	err := RunOutput(t.Context(), bufio.NewReader(strings.NewReader(script.String())), opts)
	if err != nil {
		t.Errorf("the tool stream ended with %v", err)
	}
	// After the first burst, eight completed calls remain. Later bursts add
	// forty live calls alongside them, leaving forty spare slots after trimming.
	const remaining = outputWorkspace + outputToolStorage + burstSize*160
	if beforeReset != remaining {
		t.Errorf("the tool ledger retained %d bytes before reset, want %d", beforeReset, remaining)
	}
	if lowest < outputWorkspace || peak > outputBudget || credit != 0 {
		t.Errorf("the tool ledger ranged from %d to %d bytes and reset to %d, want a range within %d to %d and a reset to zero",
			lowest, peak, credit, outputWorkspace, outputBudget)
	}
	rows := recorded.snapshot()
	if len(rows) != 2*bursts*burstSize || len(diagnostics) != 0 {
		t.Fatalf("the tool stream delivered %d of %d reports with %d diagnostics", len(rows), 2*bursts*burstSize, len(diagnostics))
	}
	for burst := range bursts {
		base := 2 * burst * burstSize
		for i := range burstSize {
			start := rows[base+i].GetThreadOutput()
			finish := rows[base+burstSize+i].GetThreadOutput()
			if start.GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS || start.GetTool().GetRevision() != 1 ||
				finish.GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || finish.GetTool().GetRevision() != 2 ||
				start.GetItemId() != finish.GetItemId() || start.GetTool().GetTitle() != finish.GetTool().GetTitle() {
				t.Fatalf("call %d did not keep its item and title from start to completion", burst*burstSize+i)
			}
		}
	}
}
