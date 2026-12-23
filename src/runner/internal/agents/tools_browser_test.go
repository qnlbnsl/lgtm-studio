package agents

import (
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestBrowserTool(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"action":"open","url":"https://example.org/a","focus":false}`,
		`{"action":"read"}`, `{"action":"scroll","delta":-20}`,
		`{"action":"click","selector":"ref:0123456789abcdef0123456789abcdef"}`,
		`{"action":"fill","selector":"ref:0123456789abcdef0123456789abcdef","text":"hello"}`,
		`{"action":"navigate","url":"https://example.test/page"}`,
	} {
		request, refusal := toolRequest(browserTabTool, json.RawMessage(raw))
		if refusal != "" || request.GetBrowserTab() == nil {
			t.Fatalf("%s returned %v, %s", raw, request, refusal)
		}
	}
	for _, raw := range []string{
		`{"action":"open"}`, `{"action":"open","url":"javascript:alert(1)"}`, `{"action":"read","focus":false}`,
		`{"action":"click","selector":"body > :nth-child(1)"}`, `{"action":"fill","selector":"ref:1234","text":"hello"}`,
		`{"action":"read","token":"secret"}`, `{"action":"read","agent_id":"other"}`,
		`{"action":"read","selector":"body"}`, `{"action":"click","selector":"input[value]"}`,
		`{"action":"navigate","url":"javascript:alert(1)"}`, `{"action":"navigate","url":"https://u:p@example.test"}`,
		`{"action":"scroll","delta":-10001}`, `{"action":"scroll","delta":1.5}`, `{"action":"eval"}`,
	} {
		if _, refusal := toolRequest(browserTabTool, json.RawMessage(raw)); refusal == "" {
			t.Fatalf("accepted %s", raw)
		}
	}
	response := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_BrowserTab{BrowserTab: &linkv1.BrowserTabResult{Result: "page"}}}
	if got := toolResultText(t, response); got != `{"result":"page"}` {
		t.Fatalf("MCP reply: %s", got)
	}
}

func TestBrowserToolDoesNotWaitForDisconnectedRunner(t *testing.T) {
	t.Parallel()
	k := &keeper{}
	req, refusal := toolRequest(browserTabTool, json.RawMessage(`{"action":"read"}`))
	if refusal != "" {
		t.Fatal(refusal)
	}
	if _, err := k.CallTool(t.Context(), req); err != errBrowserLost || len(k.tools) != 0 {
		t.Fatalf("A disconnected keeper held a browser call: %v", err)
	}
}
