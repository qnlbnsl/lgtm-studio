package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The run may hold one agent. The agent of the first step is finished, and the next step waits for its place.
// The owner is typing in the terminal of that agent, so its machine refuses the server's stop. The agent stays,
// the run view shows why, and the server asks once a minute. When the text is sent, the agent ends after that
// turn. When it is cleared, the agent ends at the next look. Issue 2600.
func TestFinishedAgentStaysWhileTheOwnerTypes(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]string{"the text is sent": "\r", "the text is cleared": "\x15"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const goal, draft, holds = `call return_result {"result":"Done."}; hold typed`, "owner draft", "Its terminal has unsent text."
			interactive := newInteractiveFixture(t)
			runModeSaveInteractive(t, interactive)
			f := &workflowsFixture{partThreeBFixture: &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: interactive.sprintSevenFixture,
				work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(interactive.server.HTTPClient), interactive.server.URL)}},
				flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(interactive.server.HTTPClient), interactive.server.URL)}
			f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "turns", Name: "Turns", AgentLimit: 1, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
				Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."})})
			project := f.create(t, "turns", goal, true)
			agent := project.GetLeadAgentId()
			_, start := f.startAgentOf(t, agent)
			if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
				t.Fatalf("The agent started in %v.", start.GetRunMode())
			}
			f.waitRun(t, project.GetProjectId(), "the end of the first step", stepIs("do", webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DONE, 1))

			client := *f.server.HTTPClient
			client.Timeout = 0
			terminals := lgtmv1connect.NewTerminalServiceClient(&client, f.server.URL)
			ctx, cancel := fixtureContext(t, 2*time.Minute)
			defer cancel()
			page, err := terminals.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: start.GetTerminalId()}))
			if err != nil {
				t.Fatal(err)
			}
			defer page.Close()
			if !page.Receive() || page.Msg().GetAttached() == nil {
				t.Fatalf("The page did not attach: %v", page.Err())
			}
			attached, sequence := page.Msg().GetAttached().GetAttachId(), uint64(0)
			keys := func(text string) {
				t.Helper()
				sequence++
				if _, err := terminals.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{TerminalId: start.GetTerminalId(),
					AttachId: attached, Sequence: sequence, Data: []byte(text)})); err != nil {
					t.Fatal(err)
				}
			}
			keys(draft)
			for shown := ""; !strings.Contains(shown, draft); shown += string(page.Msg().GetOutput().GetData()) {
				if !page.Receive() {
					t.Fatalf("The terminal did not show the text: %v", page.Err())
				}
			}
			if err := os.WriteFile(filepath.Join(f.scripts, "typed"), nil, 0o600); err != nil {
				t.Fatal(err)
			}

			stays := func(run *webv1.WorkflowRun) bool {
				step := runStep(run, "do")
				return strings.Contains(step.GetWaitsFor(), holds) && step.GetResolver() != "" && queueSays(holds)(run) && run.GetAgentsNow() == 1
			}
			f.waitRun(t, project.GetProjectId(), "the agent that stays", stays)
			for _, stops := range []string{"failed", "failed failed"} {
				if stops != "failed" {
					// A minute passes.
					storetest.Exec(t, f.db, "UPDATE workflow_assignments SET stop_refused_at = stop_refused_at - interval '1 minute' WHERE agent_id = $1", agent)
				}
				waitFor(t, sprintSixWait, "the refused stops "+stops, func() bool { return f.stops(t) == stops })
				time.Sleep(twoPasses)
				if state := scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", agent); state != "idle" || f.stops(t) != stops || !stays(f.runOf(t, project.GetProjectId())) {
					t.Fatalf("The agent is %s with the stops %q after %q.", state, f.stops(t), stops)
				}
			}

			keys(" goes on" + end)
			if end == "\r" {
				waitFor(t, sprintSixWait, "the turn of the whole text", func() bool { return slices.Contains(runModePrompts(t, f.scripts), draft+" goes on") })
				f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_IDLE)
			}
			// The runner takes keys of the last three seconds for text that is not drawn yet.
			time.Sleep(4 * time.Second)
			storetest.Exec(t, f.db, "UPDATE workflow_assignments SET stop_refused_at = stop_refused_at - interval '1 minute' WHERE agent_id = $1", agent)
			f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_STOPPED)
			f.waitRun(t, project.GetProjectId(), "the next step on the free place", func(run *webv1.WorkflowRun) bool {
				return runStep(run, "more").GetAttempt() == 1 && runStep(run, "more").GetAgentId() != "" && runStep(run, "do").GetWaitsFor() == ""
			})
		})
	}
}
