package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func fileText(path string) string {
	text, err := os.ReadFile(path)
	if err != nil {
		return "missing"
	}
	return string(text)
}

// The machine runs one agent, and each step needs one. The idle agent of a finished step gives its
// place to the next step, also when it leads the project. The next step finds the committed work, and
// a file that the first agent did not commit stays where it is, also when Git ignores it. After the run
// each clean folder is given back.
func TestWorkflowStepsTakeTurnsOnOnePlace(t *testing.T) {
	t.Parallel()
	const own, shared = webv1.AgentFolder_AGENT_FOLDER_OWN, webv1.AgentFolder_AGENT_FOLDER_LEAD
	for name, c := range map[string]struct {
		agent                               string
		folder                              webv1.AgentFolder
		withoutRepository, unsaved, ignored bool
	}{
		"the same agent place":             {agent: "main", folder: own},
		"another agent place":              {agent: "next", folder: own, unsaved: true},
		"no repository":                    {agent: "next", folder: own, withoutRepository: true},
		"the lead's checkout":              {agent: "next", folder: shared},
		"the lead's checkout with a draft": {agent: "next", folder: shared, unsaved: true},
		"an ignored draft":                 {agent: "next", folder: shared, unsaved: true, ignored: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
			place := func(folder webv1.AgentFolder) func(*webv1.WorkflowAgent) {
				return func(a *webv1.WorkflowAgent) { a.Folder, a.ResultsFrom = folder, []string{"main", "next"} }
			}
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "three", Name: "Three", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", place(own)),
				ownPlace("next", "starter", place(c.folder))},
				Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: c.agent, After: []string{"do"}, Instructions: "Go on."},
					&webv1.WorkflowStep{Id: "end", Name: "End", Agent: c.agent, After: []string{"more"}, Instructions: "End it."})})
			turn := func() []sprintSevenAction {
				return []sprintSevenAction{{Where: "where"}, sevenWait("go"), returnResult("result", "Done."), sevenText("Finished")}
			}
			f.stepTurns(map[string][]sprintSevenAction{"Do": turn(), "More": turn(), "End": turn()})
			project := f.create(t, "three", "Write a note", !c.withoutRepository)
			agent := project.GetLeadAgentId()
			var before string
			var folders []string
			for _, step := range []string{"do", "more", "end"} {
				if step != "do" {
					run := f.waitRun(t, project.GetProjectId(), "the step "+step, stepIs(step, stepWorking, 1))
					agent = runStep(run, step).GetAgentId()
				}
				start, _ := f.startAgentOf(t, agent)
				folder := f.where(t, start, "where").Folder
				if step != "do" {
					if c.folder == shared && folder != folders[0] {
						t.Fatalf("The step %s works in %s, want the lead's folder.", step, folder)
					}
					if text := fileText(filepath.Join(folder, before+".txt")); text != before {
						t.Fatalf("The step %s finds the committed work of the step %s %s.", step, before, text)
					}
					draft := map[bool]string{true: "draft of " + before, false: "missing"}[c.unsaved && c.folder == shared]
					if text := fileText(filepath.Join(folder, "draft.txt")); text != draft {
						t.Fatalf("The step %s finds the draft %q, want %q.", step, text, draft)
					}
				}
				if err := os.WriteFile(filepath.Join(folder, step+".txt"), []byte(step), 0o600); err != nil {
					t.Fatal(err)
				}
				workflowGit(t, folder, "add", step+".txt")
				if c.ignored {
					if err := os.WriteFile(filepath.Join(folder, ".gitignore"), []byte("draft.txt\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					workflowGit(t, folder, "add", ".gitignore")
				}
				workflowGit(t, folder, "commit", "--quiet", "-m", "Do the step "+step)
				if c.unsaved {
					if err := os.WriteFile(filepath.Join(folder, "draft.txt"), []byte("draft of "+step), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				f.release(t, start, "go")
				f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_STOPPED)
				folders = append(folders, folder)
				if last := step == "end"; c.unsaved && !last && fileText(filepath.Join(folder, "draft.txt")) != "draft of "+step {
					t.Fatalf("The draft of the step %s is gone.", step)
				}
				before = step
			}
			f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
			left := c.unsaved && !c.ignored
			defer func() {
				if t.Failed() {
					for _, folder := range folders {
						t.Logf("The folder %s holds do.txt: %s.", filepath.Base(folder), fileText(filepath.Join(folder, "do.txt")))
					}
					t.Log(f.stops(t), scalar[string](t, f.db, "SELECT string_agg(a.id || ' ' || a.state || ' ' || a.holds_folder || ' ' || coalesce(a.worktree_path, '-') || ' ' || w.folder_kept, '; ') FROM agents a JOIN workflow_assignments w ON w.agent_id = a.id"))
				}
			}()
			waitFor(t, sprintSixWait, "the folders after the run", func() bool {
				return !slices.ContainsFunc(folders, func(folder string) bool { return (fileText(filepath.Join(folder, "do.txt")) == "do") != left }) &&
					scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE holds_folder") == 0
			})
		})
	}
}

// The lead of a finished step keeps its place while the machine has room for the next step, so the
// owner can still talk to it. The lead of a workflow with phases has no step that ends, and it keeps
// its place also when one of its own starts waits for the machine.
func TestWorkflowLeadStaysWhereNoStepNeedsItsPlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.limitAgents(t, 2)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "two", Name: "Two", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("result", "Done."), sevenText("Finished")}, "More": {sevenWait("end")}})
	project := f.create(t, "two", "Two steps", true)
	run := f.waitRun(t, project.GetProjectId(), "the second step", stepIs("more", stepWorking, 1))
	f.startAgentOf(t, runStep(run, "more").GetAgentId())
	f.waitAgent(t, project.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_IDLE)

	f.stopAgent(t, project.GetLeadAgentId())
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "helper", Arguments: sprintSevenStartArguments("builder", "Help", nil)}), sevenText("Waiting")}}
		return config
	}
	phased := f.create(t, "build-loop", "Phases", true)
	start, _ := f.startAgentOf(t, phased.GetLeadAgentId())
	if reply := f.succeeded(t, start, "helper"); partThreeAText(reply, "queued_start_id") == "" {
		t.Fatalf("The start on the full machine was answered with %v.", reply)
	}
	f.waitAgent(t, phased.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_IDLE)
	f.stopAgent(t, runStep(run, "more").GetAgentId())
	f.waitRun(t, phased.GetProjectId(), "the start that waited", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 && run.GetAgentsNow() == 2 })
	f.waitAgent(t, phased.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_IDLE)
	if n := scalar[int](t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'stop_agent'"); n != 2 {
		t.Fatalf("The machine got %d stops, want the two of the owner.", n)
	}
}

// A lead that cannot read the repository starts each helper that its workflow allows, in a project
// with a repository and in one without. A helper that cannot read the repository either works in an empty folder of its
// own, and the others work in a checkout of the project's repository. Each of them resumes in its own
// folder. A helper that would share the checkout of such a lead is refused, because there is none.
func TestWorkflowPrivateLeadStartsItsHelpers(t *testing.T) {
	t.Parallel()
	for name, withRepository := range map[string]bool{"a repository": true, "no repository": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			privateLeadStartsItsHelpers(t, withRepository)
		})
	}
}

func privateLeadStartsItsHelpers(t *testing.T, withRepository bool) {
	// The reviewer runs on another vendor than the builder.
	base := newPartThreeBCodexWithOptions(t, lifecycleOptions{agentLimit: 8})
	f := &workflowsFixture{partThreeBFixture: base, flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(base.server.HTTPClient), base.server.URL)}
	blind := starterProfile("blind", "Coordinate.")
	blind.Permissions = []string{"repository.write", "agents.start", "result.return"}
	f.saveProfile(t, 0, blind)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "team", Name: "Team", AgentLimit: 8, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"team"} }),
		ownPlace("team", "blind", func(a *webv1.WorkflowAgent) { a.Starts = []string{"private", "builder", "reviewer", "guest"} }),
		ownPlace("private", "blind", nil), ownPlace("builder", "starter", nil),
		ownPlace("reviewer", "blind", func(a *webv1.WorkflowAgent) { a.Work = webv1.AgentWork_AGENT_WORK_REVIEW }),
		ownPlace("guest", "starter", func(a *webv1.WorkflowAgent) { a.Folder = webv1.AgentFolder_AGENT_FOLDER_LEAD })}})
	start := func(result, role string, more map[string]any) sprintSevenAction {
		more["agent"] = result
		return sevenCall(sprintSevenCall{Tool: "start_worker", Result: result, Arguments: sprintSevenStartArguments(role, "Task of "+result, more)})
	}
	f.plan7 = func(n int, id string, command *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.SessionID = "session-of-" + command.GetAgentId()
		config.Sessions = []string{config.SessionID}
		turn := []sprintSevenAction{{Where: "where"}, sevenWait("end")}
		switch {
		case n == 0:
			turn = []sprintSevenAction{{Where: "where"}, start("team", "team_lead", map[string]any{}), sevenWait("end")}
		case command.GetGoal() == "Task of team" && command.ResumeSessionId == nil:
			turn = []sprintSevenAction{{Where: "where"}, sevenWait("team-ready"), start("private", "builder", map[string]any{}), start("builder", "builder", map[string]any{}),
				start("guest", "builder", map[string]any{}), sevenWait("built"), sevenCall(sprintSevenCall{Tool: "start_worker", Result: "reviewer", ArgumentsFile: "review"}), sevenWait("end")}
		}
		config.Turns = [][]sprintSevenAction{turn}
		return config
	}
	project := f.create(t, "team", "A team", withRepository)
	leadStart, _ := f.startAgentOf(t, project.GetLeadAgentId())
	repository := func(folder string) string {
		return strings.TrimSpace(sprintSevenGit(t, folder, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	}
	shared := repository(f.where(t, leadStart, "where").Folder)
	team := partThreeAText(f.succeeded(t, leadStart, "team"), "worker_id")
	teamStart, _ := f.startAgentOf(t, team)
	f.quietMachine(t)
	f.release(t, teamStart, "team-ready")
	agents := map[string]string{"team": team}
	for _, name := range []string{"private", "builder"} {
		agents[name] = partThreeAText(f.succeeded(t, teamStart, name), "worker_id")
	}
	if record := f.called(t, teamStart, "guest"); !record.refused() {
		t.Fatalf("The helper in the checkout that the lead lacks was answered with %s.", record.Result)
	}
	folders := map[string]string{}
	check := func(name string) {
		t.Helper()
		start, _ := f.startAgentOf(t, agents[name])
		folder := f.where(t, start, "where").Folder
		if reads := repository(folder) == shared; reads != (name == "builder") {
			t.Fatalf("The agent %s works in the project's repository: %t.", name, reads)
		}
		if folders[name] != "" && folders[name] != folder {
			t.Fatalf("The agent %s resumed in %s, want its own folder.", name, filepath.Base(folder))
		}
		folders[name] = folder
	}
	for _, name := range []string{"team", "private", "builder"} {
		check(name)
	}
	f.writeArguments(t, teamStart, "review", sprintSevenStartArguments("reviewer", "Task of reviewer", map[string]any{"agent": "reviewer", "reviewed_subject_id": agents["builder"]}))
	f.waitAgent(t, agents["builder"], webv1.AgentState_AGENT_STATE_WORKING)
	f.quietMachine(t)
	f.release(t, teamStart, "built")
	agents["reviewer"] = partThreeAText(f.succeeded(t, teamStart, "reviewer"), "worker_id")
	check("reviewer")
	seen := map[string]bool{}
	for name, folder := range folders {
		if seen[folder] {
			t.Fatalf("The agent %s shares its folder.", name)
		}
		seen[folder] = true
	}
	for _, name := range []string{"private", "builder", "reviewer", "team"} {
		if err := os.WriteFile(filepath.Join(folders[name], "draft.txt"), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		old, _ := f.startAgentOf(t, agents[name])
		f.stopAgent(t, agents[name])
		f.waitAgent(t, agents[name], webv1.AgentState_AGENT_STATE_STOPPED)
		f.quietMachine(t)
		waitFor(t, sprintSixWait, "the resume of the agent "+name, func() bool {
			text := "Go on."
			_, err := f.resume(t, agents[name], &text)
			return err == nil
		})
		waitFor(t, sprintSixWait, "the new start of the agent "+name, func() bool {
			next, _ := f.startAgentOf(t, agents[name])
			return next != old
		})
		check(name)
		if text := fileText(filepath.Join(folders[name], "draft.txt")); text != name {
			t.Fatalf("The draft of the agent %s is %s after its resume.", name, text)
		}
	}
}
