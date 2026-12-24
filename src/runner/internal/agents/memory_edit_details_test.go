package agents

import (
	"bufio"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestMemoryEditDetails(t *testing.T) {
	t.Parallel()
	const worktree = "/fixture/worktree"
	for _, sample := range []struct {
		name, source, preview, added string
	}{
		{"absolute diff", `"content":[{"type":"diff","path":"/fixture/worktree/notes/MEMORY.md","oldText":"Old note","newText":"Saved note"}]`, "File: notes/MEMORY.md", "+Saved note"},
		{"detail without diff", `"rawInput":{"file_path":"/fixture/worktree/notes/MEMORY.md"}`, "File: notes/MEMORY.md", ""},
		{"outside checkout", `"locations":[{"path":"/fixture/worktree-other/notes/MEMORY.md"}]`, "", ""},
		{"parent traversal", `"rawInput":{"file_path":"notes/../MEMORY.md"}`, "", ""},
	} {
		t.Run(sample.name, func(t *testing.T) {
			t.Parallel()
			var recorded outputEventRecorder
			opts := outputFixtureOptions(&recorded)
			opts.checkoutPath = worktree
			script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"edit","title":"Edit memory","kind":"edit","status":"in_progress",`+sample.source) +
				toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"edit","status":"completed"`)
			if err := RunOutput(t.Context(), bufio.NewReader(strings.NewReader(script)), opts); err != nil {
				t.Fatal(err)
			}
			var rows []*linkv1.ThreadOutput
			for _, event := range recorded.snapshot() {
				rows = append(rows, event.GetThreadOutput())
			}
			revisions, whole := toolRows(t, rows)
			last := revisions[len(revisions)-1]
			place, _, _ := strings.Cut(last.GetPreview(), "\n")
			if last.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || place != sample.preview {
				t.Errorf("The completed edit has preview place %q, want %q.", place, sample.preview)
			}
			if sample.added != "" && !strings.Contains(whole, sample.added) {
				t.Errorf("The edit diff lacks the added line %q.", sample.added)
			}
		})
	}
}
