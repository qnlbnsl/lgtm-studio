package linktest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const unexpectedStart = "Studio could not start the agent again because of an unexpected error."

// refuseStart changes what the server stores of an agent, so that its next start is refused by its
// profile, or ends with an error that no rule gives. It returns the sentence that the owner reads.
func refuseStart(t *testing.T, db *pgx.Conn, agentID string, unexpected bool) string {
	t.Helper()
	var body []byte
	if err := db.QueryRow(t.Context(), "SELECT body FROM workflow_assignments WHERE agent_id = $1", agentID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	why := "lacks the permission repository.read"
	body = bytes.ReplaceAll(body, []byte(`"repository.read"`), []byte(`"board.read"`))
	if unexpected {
		body, why = []byte("not a profile"), unexpectedStart
	}
	if _, err := db.Exec(t.Context(), "UPDATE workflow_assignments SET body = $2 WHERE agent_id = $1", agentID, body); err != nil {
		t.Fatal(err)
	}
	return why
}

func hasNote(items []*webv1.ThreadItem, why string) bool {
	for _, item := range items {
		if strings.Contains(item.GetNote().GetSubject(), why) {
			return true
		}
	}
	return false
}

var refusedStarts = map[string]bool{"refused": false, "unexpected": true}

// The machine restarts under two projects. The step of the first one needs the map, which the owner
// stopped to share meanwhile, or its start ends with an unexpected error. The second project goes on,
// and the first one shows the reason in the thread of its agent and at its step. The owner's Retry
// begins the step again when the reason is gone.
func TestWorkflowOneRefusedResumeLeavesTheOthers(t *testing.T) {
	t.Parallel()
	for name, unexpected := range refusedStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.shareMap(t, true)
			profile := starterProfile("cartographer", "Read the map.")
			profile.Tools, profile.Permissions = append(profile.Tools, "map_find"), append(profile.Permissions, "map.read")
			f.saveProfile(t, 0, profile)
			f.saveProfile(t, 0, starterProfile("starter", "Work."))
			steps := oneStep("main")
			steps[0].Requires = []*webv1.WorkflowRequirement{{Action: "map_find", Target: "project"}}
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "map", Name: "Map", Steps: steps, Agents: []*webv1.WorkflowAgent{ownPlace("main", "cartographer", nil)}})
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
			f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				config.SessionID = "refused-" + start.GetAgentId()
				config.Sessions = []string{config.SessionID}
				config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
				return config
			}
			first := f.create(t, "map", "Read", true)
			reader, other := first.GetLeadAgentId(), f.create(t, "one", "Work", false).GetLeadAgentId()
			started := map[string]string{}
			for _, id := range []string{reader, other} {
				started[id], _ = f.startAgentOf(t, id)
				f.waitAgent(t, id, webv1.AgentState_AGENT_STATE_WORKING)
			}
			var keepers []survivalKeeperRecord
			var guards []sprintNineGuardRecord
			for _, id := range []string{reader, other} {
				keepers, guards = append(keepers, survivalKeeperOf(t, f.opts.StateDir, started[id])), append(guards, survivalGuard(t, f.opts.StateDir, started[id]))
			}
			f.run.stop(t)
			for i := range keepers {
				_ = unix.Kill(keepers[i].KeeperPID, unix.SIGKILL)
				_ = unix.Kill(guards[i].SupervisorPID, unix.SIGKILL)
				_ = unix.Kill(-guards[i].GroupID, unix.SIGKILL)
			}
			survivalNewBoot(t, f.opts.StateDir)
			why := "does not share its architecture map"
			if unexpected {
				why = refuseStart(t, f.db, reader, true)
			} else {
				f.shareMap(t, false)
			}
			f.run = startRunner(t, f.opts)
			f.leg = f.nextWelcomed(t, "the stream of the runner after the restart of the machine")
			waitFor(t, sprintSixWait, "the agent of the other project to start again", func() bool {
				id, _ := f.startAgentOf(t, other)
				return id != started[other]
			})
			if n := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE resume_mark IS NOT NULL"); n != 0 {
				t.Fatalf("%d agents still wait for their automatic resume.", n)
			}
			f.waitAgent(t, reader, webv1.AgentState_AGENT_STATE_FAILED)
			waitFor(t, sprintSixWait, "the reason in the thread", func() bool { return hasNote(f.thread(t, reader), why) })
			run := f.runOf(t, first.GetProjectId())
			if step := runStep(run, "do"); step.GetState() != stepBlocked || !strings.Contains(step.GetResult(), why) || !step.GetCanStartAgain() {
				t.Fatalf("The step shows %v, want %q.", step, why)
			}
			f.shareMap(t, true)
			if _, err := f.db.Exec(t.Context(), `UPDATE workflow_assignments SET body =
    (SELECT r.body FROM workflow_run_agents r WHERE r.run_id = workflow_assignments.run_id AND r.place = workflow_assignments.place) WHERE agent_id = $1`, reader); err != nil {
				t.Fatal(err)
			}
			if err := f.retryStep(t, run, "do", 1); err != nil {
				t.Fatalf("The step does not begin again: %v", err)
			}
			run = f.waitRun(t, first.GetProjectId(), "the second attempt", stepIs("do", stepWorking, 2))
			if step := runStep(run, "do"); step.GetResult() != "" {
				t.Fatalf("The second attempt shows the old reason: %v", step)
			}
		})
	}
}

// The harness processes of two agents die. The restart of the first one is refused, and the second one
// starts again.
func TestWorkflowOneRefusedCrashRestartLeavesTheOthers(t *testing.T) {
	t.Parallel()
	for name, unexpected := range refusedStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRestDStallFixture(t)
			exit := 1
			f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				config.SessionID = "refused-" + start.GetAgentId()
				config.Sessions = []string{config.SessionID}
				config.Turns = [][]sprintSevenAction{{sevenWait("crash"), {sprintSixAction: sprintSixAction{Exit: &exit}}}}
				return config
			}
			refusedLead, refusedOld, _ := f.createLead(t, "The first project")
			other, otherOld, _ := f.createLead(t, "The second project")
			for _, id := range []string{refusedLead, other} {
				f.log.wait(t, sprintSixWait, "the work of both agents", id, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_WORKING })
			}
			why := refuseStart(t, f.db, refusedLead, unexpected)
			f.release(t, refusedOld, "crash")
			f.release(t, otherOld, "crash")
			waitFor(t, sprintSixWait, "the restart of the second agent", func() bool {
				id, _ := f.startAgentOf(t, other)
				return id != otherOld
			})
			waitFor(t, sprintSixWait, "the reason in the thread of the first agent", func() bool { return hasNote(f.thread(t, refusedLead), why) })
			if id, _ := f.startAgentOf(t, refusedLead); id != refusedOld {
				t.Fatal("The refused agent started again.")
			}
		})
	}
}

// The sign-in of two agents gets another token. The new start of the first one is refused, and the
// second one goes on with the new token.
func TestWorkflowOneRefusedRenewalLeavesTheOthers(t *testing.T) {
	t.Parallel()
	for name, unexpected := range refusedStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSignInFixture(t)
			desk := f.addMachine(t, "Desk", false)
			f.setAccepted(t, signInTokenA)
			account := f.addSignIn(t, "Personal", signInTokenA)
			desk.rescan(t)
			desk.waitChoiceWithSignIn(t, true, account)
			repository := desk.addRepository(t)
			var leads []string
			for _, goal := range []string{"the first project", "the second project"} {
				lead := desk.createLead(t, repository, goal, nil)
				f.idle(t, lead, "the first turn")
				leads = append(leads, lead)
			}
			starts := desk.startCount()
			why := refuseStart(t, f.db, leads[0], unexpected)
			f.setAccepted(t, signInTokenB)
			desk.writeDescription(t)
			f.replace(t, account, signInTokenB)
			f.waitRenewed(t, desk, leads[1], signInTokenB, starts)
			waitFor(t, signInWait, "the end of the refused renewal", func() bool { return f.renewal(t, desk, leads[0]).Mark == "" })
			if r := f.renewal(t, desk, leads[0]); r.State != "stopped" {
				t.Fatalf("The refused agent is %s, want stopped.", r.State)
			}
			if !hasNote(f.thread(t, leads[0]), why) {
				t.Fatalf("The thread does not say %q.", why)
			}
		})
	}
}
