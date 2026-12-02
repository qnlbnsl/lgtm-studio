package linktest

import (
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// C8-1, item 1. A Codex lead gets LGTM Studio's tool server in session/new. Codex starts it with an
// empty environment and expands no reference, so the lead's call of start_worker reaches the
// server only when the secret travels as its value. Codex asks to approve each call in the
// adapter's frames, and the runner allows exactly a tool of its own server lgtm: start_worker is
// allowed once, and a tool that lgtm does not offer is cancelled before it runs.
//
// The case starts a server, a client and the stand-in, and waits for no limit of the product.
func TestSprintEightCodexTools(t *testing.T) {
	const goal = "sprint eight codex lead goal"
	f := newSprintEightFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if start.GetHarness() == "codex" {
			config.AskTools = true
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask,
					map[string]any{"model_id": "fixture-model", "effort_id": "high", "permission_level": "automatic_review"})}),
				sevenCall(sprintSevenCall{Tool: "run_shell", Result: "refused", Arguments: map[string]any{"command": "true"}}),
				sevenText("the Codex lead started a builder"),
			}}
		}
		return config
	}
	lead, leadStart := f.createCodexLead(t, goal)

	started := f.record(t, leadStart, "started")
	if !started.Given || started.Status != "connected" {
		t.Fatal("The Codex lead's tool server lgtm did not answer its handshake, so it did not receive the start's secret.")
	}
	if !started.Asked || started.Permission != "allow_once" || !started.succeeded() {
		t.Fatalf("The runner answered Codex's approval of start_worker with %q, want allow_once, and the call ended with %s %s.",
			started.Permission, started.Result, started.Error)
	}
	refused := f.record(t, leadStart, "refused")
	if !refused.Asked || refused.Permission != "cancel" || refused.Result != nil {
		t.Fatalf("The runner answered Codex's approval of a tool that lgtm does not offer with %q, want cancel.", refused.Permission)
	}

	worker := f.worker(t, lead)
	if worker.GetRole() != webv1.AgentRole_AGENT_ROLE_BUILDER || worker.GetTask() != sprintSevenTask || worker.GetHarness() != "claude" {
		t.Fatal("The Codex lead's call did not start a builder with its task.")
	}
	_, leadAgentStart := f.startAgentOf(t, lead)
	if leadAgentStart.GetHarness() != "codex" || leadAgentStart.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD {
		t.Fatal("The Codex lead's start did not offer the tools.")
	}

	journal := f.journal(t, leadStart)
	launch := readSprintSevenFile[sprintSevenLaunch](t, f.marker(leadStart, "mcp-lgtm.json"))
	secret := sprintEightCodexOpening(t, journal, launch)
	if !slices.Equal(launch.Env, []string{"LGTM_TOOLS_SECRET=" + secret}) {
		t.Fatal("The tool server of the Codex lead was not started with exactly the start's secret.")
	}
}
