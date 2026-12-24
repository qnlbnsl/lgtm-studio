package linktest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// oneAgentAtWork starts a project whose only agent works until the test releases it, and returns the
// agent and its worktree.
func (f *workflowsFixture) oneAgentAtWork(t *testing.T) (projectID, agentID, folder string) {
	t.Helper()
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenWait("end")}}
		return config
	}
	project := f.create(t, "one", "One agent", true)
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	return project.GetProjectId(), project.GetLeadAgentId(), f.where(t, start, "where").Folder
}

// loseTheStop has the machine go away while the stop of the agent is on its way to it.
func (f *workflowsFixture) loseTheStop(t *testing.T, stop func()) {
	t.Helper()
	f.loseStop.Store(true)
	stop()
	receive(t, f.leg.done, "the stream to end at the stop")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	f.loseStop.Store(false)
}

func (f *workflowsFixture) stops(t *testing.T) string {
	t.Helper()
	return scalar[string](t, f.db, "SELECT coalesce(string_agg(coalesce(outcome, 'open'), ' ' ORDER BY seq), '') FROM link_commands WHERE action = 'stop_agent'")
}

// The machine goes away with a stop on its way, and the stop expires. The runner starts again and
// adopts the process, which still runs. The server settles the expired stop and queues one new stop,
// also after a restart of its own. The agent ends, and its files stay.
func TestStopThatExpiredWhileTheMachineWasAway(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("server restart %t", restart), func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			_, agent, folder := f.oneAgentAtWork(t)
			unsaved := filepath.Join(folder, "unsaved.txt")
			if err := os.WriteFile(unsaved, []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
			f.loseTheStop(t, func() { f.stopAgent(t, agent) })
			f.run.stop(t)
			if got := f.stops(t); got != "open" {
				t.Fatalf("The stops are %q, want the one on its way.", got)
			}
			execute(t, f.db, "UPDATE link_commands SET expires_at = now() - interval '1 minute' WHERE action = 'stop_agent'")
			if restart {
				f.server.Restart(t)
			}
			f.relay.blockNew.Store(false)
			f.run = startRunner(t, f.opts)
			f.leg = f.nextWelcomed(t, "the stream of the runner that started again")
			f.log.wait(t, sprintSixWait, "the agent to stop", agent, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
			waitFor(t, sprintSixWait, "the result of the second stop", func() bool { return f.stops(t) == "timed_out done" })
			if text, err := os.ReadFile(unsaved); err != nil || string(text) != "kept" {
				t.Fatalf("The checkout lost its files: %q, %v", text, err)
			}
			if n := f.stopIntents(t, agent); n != 0 {
				t.Fatalf("The ended agent has %d open stops.", n)
			}
		})
	}
}

// A stop that can still be delivered is delivered again and not doubled.
func TestStopThatDidNotExpireIsNotDoubled(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	_, agent, _ := f.oneAgentAtWork(t)
	f.loseTheStop(t, func() { f.stopAgent(t, agent) })
	f.reopen(t)
	f.log.wait(t, sprintSixWait, "the agent to stop", agent, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
	waitFor(t, sprintSixWait, "the result of the stop", func() bool { return f.stops(t) == "done" })
}

// The owner stops an agent, and the profile is revoked, in either order. An ordinary stop removes a
// clean worktree. A stop of a revocation keeps it, and that decision wins in both orders.
func TestStopOfARevocationKeepsTheCheckout(t *testing.T) {
	t.Parallel()
	ref := globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "starter")
	for _, first := range []string{"none", "stop", "revoke"} {
		t.Run(first, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			_, agent, folder := f.oneAgentAtWork(t)
			stop := func() { f.stopAgent(t, agent) }
			revoke := func() { f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE) }
			want := "done"
			switch first {
			case "none":
				stop()
			case "stop":
				f.loseTheStop(t, stop)
				revoke()
				// The machine can come back at once: the decision itself replaced the stop.
				if !scalar[bool](t, f.db, "SELECT coalesce(bool_or(keep_checkout), false) FROM agent_stop_intents") {
					t.Fatal("The revocation returned while a stop could still remove the checkout.")
				}
				f.reopen(t)
				want = "timed_out done"
			case "revoke":
				f.loseTheStop(t, revoke)
				stop()
				f.reopen(t)
			}
			f.log.wait(t, sprintSixWait, "the agent to stop", agent, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
			waitFor(t, sprintSixWait, "the results of the stops", func() bool { return f.stops(t) == want })
			_, err := os.Stat(folder)
			if kept := err == nil; kept != (first != "none") {
				t.Fatalf("The checkout is there: %t, %v.", kept, err)
			}
		})
	}
}
