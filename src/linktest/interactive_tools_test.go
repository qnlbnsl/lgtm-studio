package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// interactiveToolsRecord mirrors native-<session>.json of the stand-in (testdata/stand-in/native.go).
type interactiveToolsRecord struct {
	Args    []string `json:"args"`
	Servers []string `json:"servers"`
	Status  string   `json:"status"`
	Tools   []string `json:"tools"`
	Allowed string   `json:"allowed"`
	Started bool     `json:"started"`
	Prompts []string `json:"prompts"`
	// Ended is the reason of the program's SessionEnd hook when it ended on /exit.
	Ended string `json:"ended"`
	Call  *struct {
		Name    string `json:"name"`
		IsError bool   `json:"is_error"`
		Text    string `json:"text"`
	} `json:"call"`
}

// Issue 1905. A lead in the interactive mode gets LGTM Studio's tools through the single-use tool
// ticket, as a lead through the Agent Client Protocol does. The owner saves Interactive for Claude
// Code, and a new project's lead starts in that mode. The stand-in plays Claude Code's own program:
// it starts the servers that its command line names, lists their tools, and calls list_workers on
// the goal's turn. The call reaches the server through the client.
//
// The case starts a server, a client and the stand-in, and waits for no limit of the product.
func TestInteractiveLeadGetsItsTools(t *testing.T) {
	t.Parallel()
	const goal = "interactive lead lists its workers"
	f := newInteractiveFixture(t)
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	interactive := &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
		Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
		InteractiveSupport: webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE,
	}}}
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: interactive})); err != nil {
		t.Fatalf("Saving Interactive for Claude Code on the fixture machine failed: %v.", err)
	}

	lead, _, _ := f.createLead(t, goal)
	_, start := f.startAgentOf(t, lead)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD {
		t.Fatalf("The lead started with the run mode %v and the tool set %v, want Interactive with the lead's tools.",
			start.GetRunMode(), start.GetToolSet())
	}

	var record interactiveToolsRecord
	deadline := time.Now().Add(fixtureWait(t, 45*time.Second))
	for record.Call == nil {
		if time.Now().After(deadline) {
			agent := f.log.latest(lead)
			t.Fatalf("The interactive lead's program did not call list_workers: started %v, prompts %q, servers %q (%s), tools %q; the lead is %v with the failure %v.",
				record.Started, record.Prompts, record.Servers, record.Status, record.Tools, agent.GetState(), agent.GetFailure())
		}
		time.Sleep(100 * time.Millisecond)
		found, _ := filepath.Glob(filepath.Join(f.scripts, "native-*.json"))
		if len(found) == 1 {
			if seen, err := os.ReadFile(found[0]); err == nil {
				_ = json.Unmarshal(seen, &record)
			}
		}
	}
	if !slices.Contains(record.Args, "--strict-mcp-config") || !slices.Equal(record.Servers, []string{"lgtm"}) ||
		record.Status != "connected" || record.Allowed != "mcp__lgtm" {
		t.Fatalf("The interactive lead's program got the servers %q (%s) with the rule %q and the arguments %q, "+
			"want only LGTM Studio's server lgtm, connected, with its tools allowed.", record.Servers, record.Status, record.Allowed, record.Args)
	}
	for _, tool := range []string{"start_worker", "list_workers", "post", "read_posts", "list_tasks"} {
		if !slices.Contains(record.Tools, tool) {
			t.Fatalf("The interactive lead's tool server lists %q without %s.", record.Tools, tool)
		}
	}
	if slices.Contains(record.Tools, "claim_task") {
		t.Fatalf("The interactive lead's tool server lists a worker's tool: %q.", record.Tools)
	}
	if record.Call.IsError || !strings.Contains(record.Call.Text, "workers") {
		t.Fatalf("The interactive lead's call of list_workers answered %q (error %v).", record.Call.Text, record.Call.IsError)
	}
	if mcpConfig := record.Args[slices.Index(record.Args, "--mcp-config")+1]; !strings.Contains(mcpConfig, "${LGTM_TOOLS_TICKET}") {
		t.Fatalf("The ticket is not named by reference in %s.", mcpConfig)
	}

	f.stopAgent(t, lead)
	f.log.wait(t, 30*time.Second, "the interactive lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
}
