package app

import (
	"encoding/json"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// sprint5Tool writes one tool update. An empty title leaves the field out.
func sprint5Tool(index int, kind, status, title string) json.RawMessage {
	fields := fmt.Sprintf(`"sessionUpdate":%q,"toolCallId":"fixture-call-%02d","status":%q`, kind, index, status)
	if title != "" {
		quoted, err := json.Marshal(title)
		if err != nil {
			panic("a fixture tool title cannot be encoded")
		}
		fields += `,"title":` + string(quoted)
	}
	return json.RawMessage(`{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
		sprint5AppSession + `","update":{` + fields + `}}}}`)
}

// TestSprint5EveryToolCallReachesLink is the runner test of issue 1743. The decision of
// 2026-11-29 removes the limit of eight tool slots: a lead with twelve calls in flight reports
// all twelve and every update of each through the runner's output to the link.
func TestSprint5EveryToolCallReachesLink(t *testing.T) {
	t.Parallel()
	const count = 12
	tools := buildSprint5AppTools(t)
	p := newSprint5AppPeer(t)
	c := startSprint5App(t, p, tools)
	dir := sprint5AppCheckout(t, c.home, "lead")
	start := sprint5AppStart(1743, 1744, dir)
	stop := sprint5AppStop(1745, start)

	title := func(index int) string { return fmt.Sprintf("Fixture call %02d", index) }
	steps := sprint5Session()
	for index := range count {
		steps = append(steps, sprint5Tool(index, "tool_call", "pending", title(index)))
	}
	for index := range count {
		steps = append(steps, sprint5Tool(index, "tool_call_update", "in_progress", ""))
	}
	for index := range count {
		steps = append(steps, sprint5Tool(index, "tool_call_update", "completed", ""))
	}
	steps = append(steps, sprint5Reply(sprint5Fields{"stopReason": "end_turn"}), sprint5Fields{"wait_file": "never-released"})
	tools.script(t, start.GetId(), steps)

	first := p.accept(t)
	first.welcome(p, 0)
	first.until(true, "the first stream did not send its fresh reports", func(map[string]*linkv1.CommandResult) bool {
		return len(first.seen) >= 3
	})
	first.command(start)
	first.until(true, "the lead's first turn did not end", func(map[string]*linkv1.CommandResult) bool {
		for _, e := range first.seen {
			if e.GetTurnEnded() != nil {
				return true
			}
		}
		return false
	})

	type call struct {
		title    string
		statuses []linkv1.ToolStatus
	}
	calls := make(map[string]*call, count)
	var order []string
	for _, e := range first.seen {
		out := e.GetThreadOutput()
		if out.GetTool() == nil {
			continue
		}
		if out.GetStartId() != start.GetId() {
			t.Fatal("a tool row named another start")
		}
		tool := out.GetTool()
		entry := calls[out.GetItemId()]
		if entry == nil {
			entry = &call{title: tool.GetTitle()}
			calls[out.GetItemId()] = entry
			order = append(order, tool.GetTitle())
		}
		if tool.GetRevision() != uint64(len(entry.statuses)+1) || tool.GetTitle() != entry.title {
			t.Errorf("the call %q skipped or repeated a revision or lost its title", entry.title)
		}
		entry.statuses = append(entry.statuses, tool.GetStatus())
	}
	if len(calls) != count {
		t.Fatalf("the link received %d of %d tool calls in flight", len(calls), count)
	}
	want := []linkv1.ToolStatus{
		linkv1.ToolStatus_TOOL_STATUS_PENDING, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS, linkv1.ToolStatus_TOOL_STATUS_COMPLETED,
	}
	for index, got := range order {
		if got != title(index) {
			t.Errorf("tool call %d reached the link as %q, want %q", index, got, title(index))
		}
	}
	for _, entry := range calls {
		if len(entry.statuses) != len(want) {
			t.Errorf("a tool call reached the link with %d of its %d reports", len(entry.statuses), len(want))
			continue
		}
		for step, status := range want {
			if entry.statuses[step] != status {
				t.Errorf("report %d of a tool call reached the link as %s, want %s", step+1, entry.statuses[step], status)
			}
		}
	}

	first.command(stop)
	first.until(true, "the stop result", func(results map[string]*linkv1.CommandResult) bool {
		return results[stop.GetId()] != nil
	})
	c.cancel()
	c.finished()
}
