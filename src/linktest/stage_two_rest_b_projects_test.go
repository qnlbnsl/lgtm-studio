package linktest

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// B3. Rename and restore preserve the project and its branch. A goal edit reaches the lead,
// and a deletion removes the archived project from an open watch and a fresh snapshot.
func TestStageTwoRestBProjectLifecycle(t *testing.T) {
	f := newS1RepoFixture(t, lifecycleOptions{})
	projectID, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Build the first settings page"})
	original := f.project(t, projectID, "the project and its branch", func(p *webv1.Project) bool { return p.GetBranch() != "" })
	worktree := f.leadWorktree(t, lead)
	const renamed = "Renamed settings project"
	const goal = "Let the owner see the current settings"
	name, newGoal := renamed, goal
	updated, err := f.projects.UpdateProject(t.Context(), s1RepoKeyed(&webv1.UpdateProjectRequest{
		ProjectId: projectID, Name: &name, Goal: &newGoal,
	}))
	if err != nil {
		t.Fatalf("The project update failed: %v.", err)
	}
	if updated.Msg.GetProject().GetName() != renamed {
		t.Errorf("UpdateProject returned the name %q, want %q.", updated.Msg.GetProject().GetName(), renamed)
	}
	seen := f.project(t, projectID, "the renamed project", func(p *webv1.Project) bool { return p.GetName() == renamed })
	if seen.GetBranch() != original.GetBranch() || seen.GetGoal() != goal {
		t.Errorf("The renamed project has branch %q and goal %q, want %q and %q.",
			seen.GetBranch(), seen.GetGoal(), original.GetBranch(), goal)
	}
	f.waitThread(t, lead, "the goal-change notice", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE &&
				item.GetText() == "The owner changed the goal: "+goal
		})
	})
	_, err = f.projects.DeleteProject(t.Context(), s1RepoKeyed(&webv1.DeleteProjectRequest{ProjectId: projectID}))
	restBCheckError(t, err, connect.CodeFailedPrecondition, "")

	const work = "Keep the lead's draft on the machine.\n"
	draft := filepath.Join(worktree, "local-draft.txt")
	if err := os.WriteFile(draft, []byte(work), 0600); err != nil {
		t.Fatal(err)
	}
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop before archiving", lead, lifecycleStopped)
	if body, err := os.ReadFile(draft); err != nil || string(body) != work {
		t.Fatalf("The lead's draft was missing before archiving: %q, %v.", body, err)
	}

	archive := func() {
		t.Helper()
		if _, err := f.projects.ArchiveProject(t.Context(), s1RepoKeyed(&webv1.ArchiveProjectRequest{ProjectId: projectID})); err != nil {
			t.Fatalf("Could not archive the project: %v.", err)
		}
		f.project(t, projectID, "the archived project", (*webv1.Project).GetArchived)
	}
	archive()
	restored, err := f.projects.RestoreProject(t.Context(), s1RepoKeyed(&webv1.RestoreProjectRequest{ProjectId: projectID}))
	if err != nil {
		t.Fatalf("Could not restore the archived project: %v.", err)
	}
	if p := restored.Msg.GetProject(); p.GetArchived() || p.GetBranch() != original.GetBranch() || p.GetName() != renamed {
		t.Errorf("RestoreProject did not restore the renamed project on its original branch: %v.", p)
	}
	f.project(t, projectID, "the restored project", func(p *webv1.Project) bool { return !p.GetArchived() })
	archive()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	watch, err := f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() || !slices.ContainsFunc(watch.Msg().GetAll().GetProjects(), func(p *webv1.Project) bool {
		return p.GetId() == projectID && p.GetArchived()
	}) {
		t.Fatal("The open project watch did not contain the archived project before deletion.")
	}
	agentWatch, err := f.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer agentWatch.Close()
	if !agentWatch.Receive() || !slices.ContainsFunc(agentWatch.Msg().GetAll().GetAgents(), func(a *webv1.Agent) bool {
		return a.GetId() == lead && a.GetProjectId() == projectID
	}) {
		t.Fatal("The open agent watch did not contain the lead before deletion.")
	}
	if _, err := f.projects.DeleteProject(t.Context(), s1RepoKeyed(&webv1.DeleteProjectRequest{ProjectId: projectID})); err != nil {
		t.Errorf("Could not delete the archived project: %v.", err)
		return
	}
	removed := false
	for watch.Receive() {
		if watch.Msg().GetRemovedId() == projectID {
			removed = true
			break
		}
	}
	if !removed {
		t.Errorf("The open project watch sent no removed change for the deleted project: %v.", watch.Err())
	}
	removed = false
	for agentWatch.Receive() {
		if agentWatch.Msg().GetRemovedId() == lead {
			removed = true
			break
		}
	}
	if !removed {
		t.Errorf("The open agent watch sent no removed change for the deleted project's lead: %v.", agentWatch.Err())
	}
	fresh := partThreeASnapshot(t, "projects after deletion", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
		return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	}).GetAll().GetProjects()
	if slices.ContainsFunc(fresh, func(p *webv1.Project) bool { return p.GetId() == projectID }) {
		t.Error("The deleted project is still in a fresh project list.")
	}
	agents := partThreeASnapshot(t, "agents after deletion", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchAgentsResponse], error) {
		return f.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	}).GetAll().GetAgents()
	if slices.ContainsFunc(agents, func(a *webv1.Agent) bool { return a.GetProjectId() == projectID }) {
		t.Error("A fresh agent list still shows work associated with the deleted project.")
	}
	if body, err := os.ReadFile(draft); err != nil || string(body) != work {
		t.Errorf("Deleting the archived project did not preserve the lead's draft: %q, %v.", body, err)
	}
	_, err = f.projects.RestoreProject(t.Context(), s1RepoKeyed(&webv1.RestoreProjectRequest{ProjectId: projectID}))
	restBCheckError(t, err, connect.CodeNotFound, "")
}

// B4. Real lead tools create immutable workflow copies and exercise the fix-sprint gate.
// The passing full-run record stands in for sprint F's runner. Three agent starts and a merge
// check can take over 20 seconds under load.
func TestStageTwoRestBProjectWorkflow(t *testing.T) {
	f := newS1RepoFixture(t, lifecycleOptions{})
	work := lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	const goal = "Repair the indexing bug"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again {
			return nil
		}
		switch openingGoal(start) {
		case goal:
			return [][]sprintNineAction{{
				nineWait("agreed"),
				nine(partThreeANoScreenChanges()),
				nineCall(sprintSevenCall{Tool: "plan_sprint", Result: "earlier", Arguments: map[string]any{
					"name": "Earlier sprint", "goal": "Prepare the index."}}),
				nineWait("settings-saved"),
				nineCall(sprintSevenCall{Tool: "plan_sprint", Result: "fix", Arguments: map[string]any{
					"name": "Index fix", "goal": "Repair the index.", "fix": true, "fix_reason": "Index rotation dropped pages."}}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "team", ArgumentsFile: "start-team"}),
				nineWait("full-run-passed"),
				restBMove("build"), restBMove("verify"), restBMove("review"), restBMove("handover"), restBMove("done"),
			}}
		case "Request the base merge":
			return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-arguments"})}}
		}
		return nil
	})
	projectID, lead := f.create(t, &webv1.CreateProjectRequest{Goal: goal})
	project := f.project(t, projectID, "the new project", func(p *webv1.Project) bool { return p.GetBranch() != "" })
	if p := project.GetSettings(); p != nil && (!p.GetAutoMergeFix() || !p.GetNightlyFullRun()) {
		t.Error("The new project does not default both automatic fix merges and nightly full runs to on.")
	}
	if !scalar[bool](t, f.db, "SELECT auto_merge_fix AND nightly_full_run FROM projects WHERE id = $1", projectID) {
		t.Error("The new project's persisted settings do not default both switches to on.")
	}
	leadStart, _ := f.startAgentOf(t, lead)
	if _, err := work.AgreeEndResult(t.Context(), s1RepoKeyed(&webv1.AgreeEndResultRequest{ProjectId: projectID})); err != nil {
		t.Fatalf("Could not agree the end result before planning: %v.", err)
	}
	f.release(t, leadStart, "agreed")
	earlier := s1RepoText(f.fields(t, leadStart, "earlier"), "sprint_id")
	body, oldSettings := restBWorkflowCopy(t, f, earlier)
	if !oldSettings.GetAgentReview() {
		t.Fatal("The earlier workflow copy must have agent review enabled for this comparison.")
	}
	review, rounds := false, uint32(2)
	fullAction := ".github/workflows/full.yml"
	request := &webv1.SetProjectSettingsRequest{ProjectId: projectID, Settings: &webv1.ProjectSettings{
		AgentReview: &review, FullRounds: &rounds, AutoMergeFix: true, NightlyFullRun: true, FullRunAction: &fullAction,
	}}
	if _, err := f.projects.SetProjectSettings(t.Context(), s1RepoKeyed(request)); err != nil {
		t.Fatalf("Could not save the project's workflow overrides: %v.", err)
	}
	f.release(t, leadStart, "settings-saved")
	fix := s1RepoText(f.fields(t, leadStart, "fix"), "sprint_id")
	_, settings := restBWorkflowCopy(t, f, fix)
	if settings.GetAgentReview() || settings.GetFullRounds() != 2 {
		t.Errorf("The later sprint copied agent review %v and %d full rounds, want off and 2.", settings.GetAgentReview(), settings.GetFullRounds())
	}
	if latest, _ := restBWorkflowCopy(t, f, earlier); !bytes.Equal(body, latest) {
		t.Error("Saving project settings rewrote the earlier sprint's workflow copy.")
	}

	f.writeArguments(t, leadStart, "start-team", map[string]any{
		"role": "team_lead", "sprint_id": fix, "harness": "claude", "task": "Lead the index fix.",
		"model_id": partThreeAModel, "effort_id": partThreeAEffort,
	})
	team := restBWorkerID(t, f.sprintNineFixture, leadStart, "team")
	teamAgent := f.worktreeOf(t, team)
	teamHead := s1RepoWriteCommit(t, teamAgent.GetWorktreePath(), "index-fix.txt", "Index rotation preserves pages.\n")
	// The lead waits for "full-run-passed" inside its turn, so it is not idle here; only its
	// worktree is needed.
	worktree := f.log.wait(t, sprintSixWait, "the lead's worktree", lead, func(agent *webv1.Agent) bool {
		return agent.GetWorktreePath() != ""
	}).GetWorktreePath()
	base := sprintSevenGit(t, f.checkout, "rev-parse", "main")
	leadHead := s1RepoWriteCommit(t, worktree, "index-fixture.txt", "Report the index version.\n")
	// Seed only the finished run, with the current head of the fix branch and the configured full
	// action. The move, merge and their Git effects still have to happen through the product.
	run := newPairedID()
	execute(t, f.db, `INSERT INTO action_runs
		(id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role, starter, state, ended_at)
		VALUES ($1, $2, $3, $4, 'Full tests', $5, $6, $7, $8, 2, 'owner', 3, clock_timestamp())`,
		run, projectID, f.repositoryID, fullAction, teamHead, teamAgent.GetBranch(), f.id, teamAgent.GetWorktreePath())
	if !scalar[bool](t, f.db, "SELECT role = 2 AND state = 3 AND commit = $2 FROM action_runs WHERE id = $1", run, teamHead) {
		t.Fatal("The fixture did not record a passing full run at the fix branch's head.")
	}
	for _, phase := range []string{"build", "verify", "review", "handover", "done"} {
		f.writeArguments(t, leadStart, "move-"+phase+"-arguments", map[string]any{
			"sprint_id": fix, "to_phase_id": phase, "users_cannot_see": phase == "done",
		})
	}
	f.release(t, leadStart, "full-run-passed")
	if phase := s1RepoText(f.fields(t, leadStart, "move-done"), "phase_id"); phase != "done" {
		t.Errorf("The lead's fix sprint move ended in phase %q, want done.", phase)
	}
	deadline := time.Now().Add(4 * time.Second)
	for !restBAncestor(t, worktree, teamHead) {
		if time.Now().After(deadline) {
			t.Error("The fix reached Done with a passing full run, but its commit was never merged into the project branch.")
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if head := sprintSevenGit(t, f.checkout, "rev-parse", "main"); head != base {
		t.Errorf("The automatic fix merge advanced the base branch to %s without owner approval.", head)
	}
	if !restBAncestor(t, worktree, leadHead) {
		t.Error("The project lost its existing commit while integrating the fix.")
	}
	_, _, repositoryStart := f.repositoryAgent(t, "Request the base merge")
	f.writeArguments(t, repositoryStart, "merge-arguments", map[string]any{"project_id": projectID})
	if outcome := s1RepoText(f.fields(t, repositoryStart, "merge"), "outcome"); outcome != "waiting_for_owner" {
		t.Errorf("The base merge returned %q, want waiting_for_owner.", outcome)
	}
	if head := sprintSevenGit(t, f.checkout, "rev-parse", "main"); head != base {
		t.Error("The base branch advanced while the owner had given no approval.")
	}
}

func restBMove(phase string) sprintNineAction {
	// The arguments and the result are two files, so that the check never reads its own arguments
	// back as the call's result.
	name := "move-" + phase
	return nineCall(sprintSevenCall{Tool: "move_sprint", Result: name, ArgumentsFile: name + "-arguments"})
}

func restBWorkflowCopy(t *testing.T, f *s1RepoFixture, sprint string) ([]byte, *webv1.WorkflowSettings) {
	t.Helper()
	body := scalar[[]byte](t, f.db, `SELECT c.body FROM workflow_copies c JOIN sprints s ON s.workflow_sha256 = c.sha256 WHERE s.id = $1`, sprint)
	var workflow webv1.Workflow
	if err := protojson.Unmarshal(body, &workflow); err != nil {
		t.Fatalf("Could not decode the saved sprint workflow: %v.", err)
	}
	return body, workflow.GetSettings()
}

func restBAncestor(t *testing.T, checkout, commit string) bool {
	t.Helper()
	parents := sprintSevenGit(t, checkout, "rev-list", "HEAD")
	return slices.Contains(strings.Fields(parents), commit)
}
