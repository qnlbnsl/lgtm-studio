package linktest

import (
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// C8-1, item 1. A Codex lead gets LGTM Studio's tool server in session/new. Codex starts it with an
// empty environment and expands no reference, so the lead's call of start_worker reaches the
// server only when the ticket travels as its value. Codex asks to approve each call in the
// adapter's frames, and the agent supervisor allows exactly a tool of its own server lgtm: start_worker is
// allowed once. Since stage 1, part 2, the approval of a tool that lgtm does not offer waits for
// the owner on the website ("The level decides which requests reach the owner" in
// docs/specs/2026-12-01-permissions-design.md). The owner denies it once, and the agent supervisor selects
// Codex's cancel, its only rejecting option ("How an answer reaches the harness"), before it runs.
//
// The case starts a server, a runner and the stand-in, and waits for no limit of the product.
func TestSprintEightCodexTools(t *testing.T) {
	t.Parallel()
	const goal = "sprint eight codex lead goal"
	f := newSprintEightFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if start.GetHarness() == "codex" {
			config.AskTools = true
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask,
					map[string]any{"work_area": "debugging", "permission_level": "automatic_review"})}),
				sevenCall(sprintSevenCall{Tool: "run_shell", Result: "refused", Arguments: map[string]any{"command": "true"}}),
				sevenText("the Codex lead started a builder"),
			}}
		}
		return config
	}
	lead, leadStart := f.createCodexLead(t, goal)

	started := f.record(t, leadStart, "started")
	if !started.Given || started.Status != "connected" {
		t.Fatal("The Codex lead's tool server lgtm did not answer its handshake, so it did not receive the start's ticket.")
	}
	if !started.Asked || started.Permission != "allow_once" || !started.succeeded() {
		t.Fatalf("The runner answered Codex's approval of start_worker with %q, want allow_once, and the call ended with %s %s.",
			started.Permission, started.Result, started.Error)
	}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	held := stageOneWaitRequest(t, requests, "the approval of run_shell to wait for the owner", func(request *webv1.Request) bool {
		return request.GetAgentId() == lead && request.GetState() == webv1.RequestState_REQUEST_STATE_OPEN &&
			request.GetPermission().GetAction() == webv1.RequestAction_REQUEST_ACTION_TOOL &&
			request.GetPermission().GetTool().GetName() == "run_shell"
	})
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: held.GetId(),
		Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_DENY}}); err != nil {
		t.Fatalf("The server refused the owner's denial of run_shell (%s).", connect.CodeOf(err))
	}
	refused := f.record(t, leadStart, "refused")
	if !refused.Asked || refused.Permission != "cancel" || refused.Result != nil {
		t.Fatalf("The runner answered the owner's denial of a tool that lgtm does not offer with %q, want cancel.", refused.Permission)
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
	sprintEightCodexOpening(t, journal, launch)
	if _, _, err := sprintSevenToolProcess(t, launch, "list_workers", map[string]any{}); err == nil {
		t.Fatal("A second tool process accepted the spent ticket while the lead was still running.")
	}
}
