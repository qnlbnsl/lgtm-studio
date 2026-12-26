package linktest

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// An action of an agent runs a shell on the machine when the owner revokes the workflow above, or chooses
// another workflow for the project. The server cancels the action, and its processes end. The machine is away
// during the revocation, the first cancellation expires, and the server restarts before the machine comes
// back. The action holds its place until then. An action of runs that finished goes on when the owner chooses
// another workflow, and ends when the owner then revokes the old workflow above. The action that the owner
// started runs to its end.
func TestRunningActionEndsWithItsWorkflow(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	const away, chosen, finished = "revoked while the machine is away", "another workflow chosen", "finished, another workflow chosen, old one revoked"
	for _, name := range []string{away, chosen, finished} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRestFFixture(t, true)
			f := &workflowsFixture{partThreeBFixture: r.work,
				flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(r.server.HTTPClient), r.server.URL)}
			profile := starterProfile("acting", "Do your step.")
			profile.Tools, profile.Permissions = append(profile.Tools, "run_action"), append(profile.Permissions, "actions.run")
			f.saveProfile(t, 0, profile)
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", Steps: []*webv1.WorkflowStep{agentStep("build", "Build", "main")}, Agents: []*webv1.WorkflowAgent{ownPlace("main", "acting", nil)}})
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "outer", Name: "Outer", Steps: []*webv1.WorkflowStep{startsWorkflow("make", "Make", "inner")}, Agents: []*webv1.WorkflowAgent{ownPlace("main", "acting", nil)}})
			r.setPlan(func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "run_action", Result: "run-action", ArgumentsFile: "run-action-args"}), sevenWait("end"), returnResult("result", "Done."), sevenText("Finished")}}
				return config
			})
			project := f.create(t, "outer", "Run a slow action", true)
			start, _ := f.startAgentOf(t, project.GetLeadAgentId())
			head, _ := restFHead(t, r.worktree(t, project.GetLeadAgentId()))
			r.approveWorkflow(t, project.GetProjectId(), "", restFSlow)
			f.writeArguments(t, start, "run-action-args", map[string]any{"path": restFSlow, "commit": head})
			slow := partThreeAText(f.succeeded(t, start, "run-action"), "run_id")
			shell, child := r.waitForProcess(t, slow, "shell"), r.waitForProcess(t, slow, "child")
			owners := r.run(t, &webv1.RunActionRequest{RepositoryId: f.repositoryID, Path: restFCheck}).GetId()
			at := func(id string) string {
				return scalar[string](t, f.db, "SELECT state || ' ' || reason FROM action_runs WHERE id = $1", id)
			}

			reason := "was stopped"
			if name == away {
				reason = "revoked version 1 of the workflow Outer"
				f.cut(t)
				waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
				f.decide(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "outer"), 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
				const cancels = "SELECT count(*) FROM link_commands WHERE action = 'cancel_action_run'"
				waitFor(t, sprintSixWait, "the cancellation", func() bool { return scalar[int](t, f.db, cancels) == 1 })
				execute(t, f.db, "UPDATE link_commands SET expires_at = now() - interval '1 minute' WHERE action = 'cancel_action_run'")
				f.server.Restart(t)
				if text := at(slow); !strings.HasPrefix(text, "2 ") || !strings.Contains(text, reason) {
					t.Errorf("The action on the machine that is away says %q.", text)
				}
				if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE resource = 'action' AND released_at IS NULL"); n != 1 {
					t.Errorf("The action on the machine that is away holds %d places.", n)
				}
				f.reopen(t)
				waitFor(t, sprintSixWait, "the second cancellation", func() bool { return scalar[int](t, f.db, cancels) == 2 })
			} else {
				if name == finished {
					f.release(t, start, "end")
					waitFor(t, sprintSixWait, "both runs to finish", func() bool {
						return scalar[int](t, f.db, "SELECT count(*) FROM workflow_runs WHERE project_id = $1 AND state = 'finished'", project.GetProjectId()) == 2
					})
					f.waitAgent(t, project.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_IDLE)
				}
				f.stopAgent(t, project.GetLeadAgentId())
				f.log.wait(t, sprintSixWait, "the agent to stop", project.GetLeadAgentId(), func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
				if text := at(slow); text != "2 " {
					t.Errorf("The action of the stopped agent says %q.", text)
				}
				if _, err := f.flows.ChooseWorkflow(t.Context(), partThreeBKeyed(&webv1.ChooseWorkflowRequest{
					Subject: &webv1.ChooseWorkflowRequest_ProjectId{ProjectId: project.GetProjectId()}, WorkflowId: "inner"})); err != nil {
					t.Fatal(err)
				}
				if name == finished {
					time.Sleep(3 * time.Second) // Several passes over the actions.
					if text := at(slow); text != "2 " {
						t.Fatalf("The action of the finished run says %q after another workflow was chosen.", text)
					}
					reason = "revoked version 1 of the workflow Outer"
					f.decide(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "outer"), 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
				}
			}
			shell()
			child()
			waitFor(t, restFRunWait, "the end of the action", func() bool { text := at(slow); return strings.HasPrefix(text, "5 ") && strings.Contains(text, reason) })
			waitFor(t, restFRunWait, "the owner's action to pass", func() bool { return at(owners) == "3 " })
			waitFor(t, sprintSixWait, "the place of the action", func() bool {
				return scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE resource = 'action' AND released_at IS NULL") == 0
			})
		})
	}
}
