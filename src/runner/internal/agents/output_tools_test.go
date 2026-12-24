package agents

import (
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// toolCallFrame returns one tool frame. An empty title leaves the field out.
func toolCallFrame(index int, kind, status, title string) string {
	fields := fmt.Sprintf(`"sessionUpdate":%q,"toolCallId":"fixture-call-%02d","status":%q`, kind, index, status)
	if title != "" {
		fields += `,"title":` + outputJSON(title)
	}
	return outputUpdate("{" + fields + "}")
}

// longToolTitle is a title of exactly outputTitleLimit bytes, so the table holds its largest titles.
func longToolTitle(index int) string {
	prefix := fmt.Sprintf("Fixture call %02d ", index)
	return prefix + strings.Repeat("t", outputTitleLimit-len(prefix))
}

// TestSprint5EveryToolCallShown is the runner test of issue 1743. The decision of 2026-11-29
// removes the limit of eight tool slots: the thread shows every call and its updates, within
// the existing per-agent budget of 65,536 bytes, which runOutputReports checks on every change.
func TestSprint5EveryToolCallShown(t *testing.T) {
	t.Parallel()
	t.Run("twelve_in_flight_with_their_updates", func(t *testing.T) {
		t.Parallel()
		const count = 12
		var script strings.Builder
		for index := range count {
			script.WriteString(toolCallFrame(index, "tool_call", "pending", longToolTitle(index)))
		}
		for index := range count {
			script.WriteString(toolCallFrame(index, "tool_call_update", "in_progress", ""))
		}
		for index := range count {
			script.WriteString(toolCallFrame(index, "tool_call_update", "completed", ""))
		}
		rows, diagnostics := runOutputReports(t, 4096, script.String())
		if len(rows) != 3*count || len(diagnostics) != 0 {
			t.Fatalf("twelve calls in flight numbered %d rows and produced %d diagnostics, want %d rows and none",
				len(rows), len(diagnostics), 3*count)
		}
		statuses := []linkv1.ToolStatus{
			linkv1.ToolStatus_TOOL_STATUS_PENDING, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS, linkv1.ToolStatus_TOOL_STATUS_COMPLETED,
		}
		items := make(map[string]bool, count)
		for index := range count {
			first := rows[index]
			if items[first.GetItemId()] {
				t.Errorf("call %d reused the item of an earlier call", index)
			}
			items[first.GetItemId()] = true
			for step, status := range statuses {
				row := rows[step*count+index]
				requireOutputIdentity(t, row)
				tool := row.GetTool()
				if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS || row.GetItemId() != first.GetItemId() ||
					tool.GetTitle() != longToolTitle(index) || tool.GetStatus() != status || tool.GetRevision() != uint64(step+1) {
					t.Errorf("call %d did not report revision %d with its title and status %s", index, step+1, status)
				}
			}
		}
	})

	t.Run("many_in_flight_stay_within_the_budget", func(t *testing.T) {
		t.Parallel()
		// A table that holds more calls than the budget allows refuses the extra starts with the
		// fixed diagnostic of a full table. Every start is either numbered or refused, and the
		// budget holds at least 32 calls with titles of the largest size.
		const count, least = 200, 32
		var script strings.Builder
		for index := range count {
			script.WriteString(toolCallFrame(index, "tool_call", "in_progress", longToolTitle(index%100)))
		}
		rows, diagnostics := runOutputReports(t, 4096, script.String())
		if len(rows)+len(diagnostics) != count || len(rows) < least {
			t.Fatalf("%d calls in flight numbered %d rows and produced %d diagnostics, want at least %d rows and one report for each call",
				count, len(rows), len(diagnostics), least)
		}
		for _, diagnostic := range diagnostics {
			if diagnostic != fullToolDiagnostic {
				t.Error("a refused start did not use the fixed diagnostic of a full tool table")
			}
		}
		for index, row := range rows {
			tool := row.GetTool()
			if tool.GetTitle() != longToolTitle(index%100) || tool.GetRevision() != 1 ||
				tool.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS {
				t.Errorf("numbered call %d is not the call that started in that place", index)
			}
		}
	})
}
