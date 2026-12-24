package agents

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCurrentStudioViewIsolatedTool(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	shared := true
	m := &mcpToolServer{output: &out, readView: func() (string, bool) { return "design", shared }}
	m.handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if !strings.Contains(out.String(), "current_studio_view") || strings.Count(out.String(), `"name"`) != 1 {
		t.Fatal(out.String())
	}
	call := func(raw string) bool { return m.call(t.Context(), json.RawMessage(raw))["isError"] != true }
	const ask = `{"name":"current_studio_view","arguments":{}}`
	if !call(ask) || call(`{"name":"other"}`) || call(`{"name":"current_studio_view","arguments":{"path":"other"}}`) {
		t.Fatal("wrong tool scope")
	}
	shared = false
	if call(ask) {
		t.Fatal("reported a hidden page")
	}
}
