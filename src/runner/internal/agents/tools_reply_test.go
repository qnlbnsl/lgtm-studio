package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// reply_on_mockup reaches the link over the runner's socket with its comment, its text and the
// revision it names, and the agent reads the identifier of its reply. record_mocks carries the
// design file and the screens of each component.
func TestReplyOnMockupRelaysOverRunnerSocket(t *testing.T) {
	t.Parallel()
	const agent, start, run = "agent-lead", "start-lead", "run-lead"
	const commit = "1234567890abcdef1234567890abcdef12345678"
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_ReplyOnMockup{ReplyOnMockup: &linkv1.ReplyOnMockupResult{CommentId: "7"}}},
		{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: &linkv1.RecordMocksResult{Revision: 1}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: run, Limit: 1, Tools: caller,
		toolsSocket: shortRunnerSocket(t),
		Emit:        func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		r.workers.Wait()
	})
	l := newLead(agent, start, run)
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD}.scope()
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}

	tool := startFixtureTool(t, server)
	_, failure, reply := listAndCall(t, tool, "reply_on_mockup", map[string]any{"comment_id": "3", "text": "Made it bigger.", "rev": 2})
	if failure != "" || reply != `{"comment_id":"7"}` {
		t.Fatalf("reply_on_mockup returned %q with list error %q", reply, failure)
	}
	_, failure, mocks := listAndCall(t, tool, "record_mocks", map[string]any{
		"commit": commit, "design_file": "design/app.fig",
		"preview_site": map[string]any{"command": "node serve.mjs", "port": 4311},
		"screens":      []map[string]any{{"id": "home", "name": "Home", "kind": "phone", "path": "home.html"}},
		"components":   []map[string]any{{"id": "button", "name": "Button", "screen_ids": []string{"home"}}},
	})
	if failure != "" || mocks != `{"changed_screens":[],"revision":1}` {
		t.Fatalf("record_mocks returned %q with list error %q", mocks, failure)
	}

	calls := caller.recorded()
	if len(calls) != 2 {
		t.Fatalf("the link received %d calls, want 2", len(calls))
	}
	got := calls[0].GetReplyOnMockup()
	if calls[0].GetAgentId() != agent || calls[0].GetStartId() != start || got.GetCommentId() != "3" ||
		got.GetText() != "Made it bigger." || got.Rev == nil || got.GetRev() != 2 {
		t.Fatalf("reply_on_mockup reached the link as %v", calls[0])
	}
	mock := calls[1].GetRecordMocks()
	if mock.GetPreviewSite().GetCommand() != "node serve.mjs" || mock.GetPreviewSite().GetPort() != 4311 ||
		mock.GetDesignFile() != "design/app.fig" || len(mock.GetComponents()) != 1 || len(mock.GetComponents()[0].GetScreenIds()) != 1 {
		t.Fatalf("record_mocks reached the link as %v", calls[1])
	}
	codex := codexCalls{open: map[string]string{"reply": "reply_on_mockup"}}
	if !codex.approves(acpPermission{callID: "reply", mcpApproval: true}, leadToolNames) {
		t.Fatal("Codex refused reply_on_mockup")
	}
}
