package linktest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	restDShipped    = webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED
	restDService    = webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE
	restDRepository = webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	restDFile       = "build-loop.json"
)

// D3 and D5 use the fixture's real client, whose relay forwards the service stream, so the
// repository's files are those of the fixture's main checkout. The stand-in and the machine's join
// can take more than 20 seconds under load.
func TestStageTwoRestDWorkflowOverrides(t *testing.T) {
	t.Parallel()
	ownerFolder := t.TempDir()
	seven := newSprintSevenFixture(t, lifecycleOptions{server: func(options *servertest.Options) {
		options.WorkflowsFolder = ownerFolder
	}})
	f := &partThreeBFixture{partThreeAFixture: &partThreeAFixture{
		sprintSevenFixture: seven,
		work:               lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(seven.server.HTTPClient), seven.server.URL),
	}}
	workflows := lgtmv1connect.NewWorkflowServiceClient(f.server.HTTPClient, f.server.URL)

	f.planMu.Lock()
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{
			sevenWait(partThreeAAgreed),
			partThreeANoScreenChanges(),
			sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "before", Arguments: map[string]any{
				"name": "Before the edit", "goal": "Keep the original workflow."}}),
			sevenWait("workflow-saved"),
			sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "after", Arguments: map[string]any{
				"name": "After the edit", "goal": "Keep the repository workflow."}}),
			sevenCall(sprintSevenCall{Tool: "move_sprint", Result: "move", ArgumentsFile: "move-to-build"}),
		}}
		return config
	}
	f.planMu.Unlock()
	lead, leadStart, project := f.createLead(t, "Use the repository workflow")
	f.agree(t, project, leadStart)
	before := partThreeAText(f.succeeded(t, leadStart, "before"), "sprint_id")
	shipped := restDWorkflow(t, workflows, restDShipped, nil, nil).GetWorkflow()

	repositoryFile := filepath.Join(f.checkout, ".lgtm", restDFile)
	restDSaveWorkflow(t, workflows, restDRepository, &f.repositoryID, 0, shipped)
	restDAssertWorkflowFile(t, repositoryFile, shipped)

	edited := proto.CloneOf(shipped)
	buildIndex := slices.IndexFunc(edited.Phases, func(phase *webv1.WorkflowPhase) bool {
		return phase.GetId() == "build"
	})
	if buildIndex < 0 {
		t.Fatal("The shipped workflow has no Build phase.")
	}
	edited.Phases[buildIndex].Blocks = []*webv1.WorkflowBlock{{
		Id: "build-fixture", Name: "Build the fixture", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		Steps: "Build the fixture before checking it.",
	}}
	edited.Phases = append(edited.Phases, &webv1.WorkflowPhase{
		Id: "fixture-review", Name: "Fixture review", Scope: webv1.PhaseScope_PHASE_SCOPE_SPRINT,
		Lane: webv1.SprintLane_SPRINT_LANE_REVIEW,
		Blocks: []*webv1.WorkflowBlock{{
			Id: "review-fixture", Name: "Review the fixture", Role: webv1.AgentRole_AGENT_ROLE_REVIEWER,
			Steps: "Read the fixture before accepting it.",
		}},
	})
	move := &webv1.WorkflowMove{
		FromPhaseId: "build", FromBlockId: "build-fixture", ToPhaseId: "missing-phase", ToBlockId: "review-fixture",
		By: webv1.MoveActor_MOVE_ACTOR_OWNER, Gate: "tasks_done", Label: "Move to fixture review",
	}
	edited.Moves = append(edited.Moves, move)
	edited.Settings.FullRounds = shipped.GetSettings().GetFullRounds() + 1

	validation, err := workflows.ValidateWorkflow(t.Context(), connect.NewRequest(&webv1.ValidateWorkflowRequest{Workflow: edited}))
	if err != nil || !slices.ContainsFunc(validation.Msg.GetProblems(), func(problem *webv1.WorkflowProblem) bool {
		return strings.Contains(problem.GetReason(), fmt.Sprintf("Move %d", len(edited.Moves))) &&
			strings.Contains(problem.GetReason(), "phase that the workflow does not have")
	}) {
		t.Errorf("Validation returned %v, %v. Want a problem at the move to the missing phase.", validation, err)
	}
	if _, err := workflows.SaveWorkflow(t.Context(), partThreeBKeyed(&webv1.SaveWorkflowRequest{
		Scope: restDRepository, RepositoryId: &f.repositoryID, BaseVersion: 1, Workflow: edited,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Saving the invalid move returned %v. Want invalid_argument.", err)
	}
	restDAssertWorkflowFile(t, repositoryFile, shipped)

	move.ToPhaseId = "fixture-review"
	restDSaveWorkflow(t, workflows, restDRepository, &f.repositoryID, 1, edited)
	restDAssertWorkflowFile(t, repositoryFile, edited)
	restDEffectiveWorkflow(t, f, project, webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY, edited)
	f.release(t, leadStart, "workflow-saved")
	after := partThreeAText(f.succeeded(t, leadStart, "after"), "sprint_id")
	f.writeArguments(t, leadStart, "move-to-build", map[string]any{"sprint_id": after, "to_phase_id": "build"})
	f.succeeded(t, leadStart, "move")
	f.waitThread(t, lead, "the lead's instructions from the new sprint's block", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return strings.Contains(item.GetText(), "Build the fixture before checking it.") &&
				strings.Contains(strings.ToLower(item.GetText()), "builder")
		})
	})
	restDAssertSprintWorkflow(t, f, project, before, shipped)
	restDAssertSprintWorkflow(t, f, project, after, edited)

	// D5. Store the workflow defaults in the service's override while the repository still wins.
	owner := proto.CloneOf(shipped)
	owner.Name = "Owner workflow"
	owner.Settings.TestsFirst = !shipped.Settings.TestsFirst
	owner.Settings.AgentReview = !shipped.Settings.AgentReview
	owner.Settings.FullRounds = 5
	restDSaveWorkflow(t, workflows, restDService, nil, 0, owner)
	ownerFile := filepath.Join(ownerFolder, restDFile)
	restDAssertWorkflowFile(t, ownerFile, owner)
	restDEffectiveWorkflow(t, f, project, webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY, edited)
	restDAssertWorkflowUse(t, workflows, restDRepository, f.repositoryID)
	restDDeleteWorkflow(t, workflows, restDRepository, &f.repositoryID, repositoryFile)
	restDEffectiveWorkflow(t, f, project, webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER, owner)
	restDAssertWorkflowUse(t, workflows, restDService, "")
	restDDeleteWorkflow(t, workflows, restDService, nil, ownerFile)
	restDEffectiveWorkflow(t, f, project, webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED, shipped)
	restDAssertWorkflowUse(t, workflows, restDShipped, "")
	restDAssertSprintWorkflow(t, f, project, after, edited)
}

// D4. Two editors open version 1. The older edit is refused, and restoring version 1 creates
// version 3. More saves exercise actual rotation of the copies beside the workflow file.
func TestStageTwoRestDWorkflowVersions(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	folder := t.TempDir()
	server := startPairedServer(t, servertest.Options{Password: fixturePassword, WorkflowsFolder: folder})
	server.Clients(t)
	workflows := lgtmv1connect.NewWorkflowServiceClient(server.HTTPClient, server.URL)
	shipped := restDWorkflow(t, workflows, restDShipped, nil, nil).GetWorkflow()
	restDSaveWorkflow(t, workflows, restDService, nil, 0, shipped)
	first := restDWorkflow(t, workflows, restDService, nil, nil)
	second := restDWorkflow(t, workflows, restDService, nil, nil)

	first.Workflow.Name = "First editor"
	restDSaveWorkflow(t, workflows, restDService, nil, first.GetVersion(), first.GetWorkflow())
	second.Workflow.Name = "Second editor"
	_, err := workflows.SaveWorkflow(t.Context(), partThreeBKeyed(&webv1.SaveWorkflowRequest{
		Scope: restDService, BaseVersion: second.GetVersion(), Workflow: second.GetWorkflow(),
	}))
	if connect.CodeOf(err) != connect.CodeAborted || !strings.Contains(err.Error(), "The workflow changed since you opened it.") {
		t.Errorf("The stale editor's save returned %v. Want the version conflict.", err)
	}
	restDAssertWorkflowFile(t, filepath.Join(folder, restDFile), first.GetWorkflow())

	original := restDWorkflow(t, workflows, restDService, nil, proto.Uint32(1)).GetWorkflow()
	restDSaveWorkflow(t, workflows, restDService, nil, 2, original)
	restDAssertWorkflowFile(t, filepath.Join(folder, restDFile), shipped)
	if restored := restDWorkflow(t, workflows, restDService, nil, nil); restored.GetVersion() != 3 ||
		!proto.Equal(restored.GetWorkflow(), shipped) {
		t.Errorf("The restored workflow is version %d. Want version 3 with the shipped content.", restored.GetVersion())
	}

	for version := uint32(4); version <= 21; version++ {
		draft := proto.CloneOf(shipped)
		draft.Name = fmt.Sprintf("Saved version %d", version)
		restDSaveWorkflow(t, workflows, restDService, nil, version-1, draft)
	}
	versionsFolder := filepath.Join(folder, "versions")
	versions, err := os.ReadDir(versionsFolder)
	if err != nil || len(versions) != 20 {
		t.Errorf("The versions folder holds %d copies: %v. Want 20.", len(versions), err)
	}
	for version := 2; version <= 21; version++ {
		if _, err := os.Stat(filepath.Join(versionsFolder, fmt.Sprintf("build-loop.%d.json", version))); err != nil {
			t.Errorf("The versions folder lacks version %d: %v.", version, err)
		}
	}
	got := restDWorkflow(t, workflows, restDService, nil, nil)
	if len(got.GetVersions()) != 20 || got.GetVersions()[0].GetVersion() != 21 || got.GetVersions()[19].GetVersion() != 2 {
		t.Errorf("The published version list does not show versions 21 through 2: %v.", got.GetVersions())
	}
	if _, err := workflows.GetWorkflowDefinition(t.Context(), connect.NewRequest(&webv1.GetWorkflowDefinitionRequest{
		Scope: restDService, Version: proto.Uint32(1),
	})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Reading the pruned version returned %v. Want not_found.", err)
	}
}

func restDWorkflow(t *testing.T, service lgtmv1connect.WorkflowServiceClient, scope webv1.WorkflowScope, repository *string, version *uint32) *webv1.GetWorkflowDefinitionResponse {
	t.Helper()
	reply, err := service.GetWorkflowDefinition(t.Context(), connect.NewRequest(&webv1.GetWorkflowDefinitionRequest{
		Scope: scope, RepositoryId: repository, Version: version,
	}))
	if err != nil {
		t.Fatalf("The workflow definition in %s could not be read: %v.", scope, err)
	}
	return reply.Msg
}

func restDSaveWorkflow(t *testing.T, service lgtmv1connect.WorkflowServiceClient, scope webv1.WorkflowScope, repository *string, base uint32, workflow *webv1.Workflow) {
	t.Helper()
	reply, err := service.SaveWorkflow(t.Context(), partThreeBKeyed(&webv1.SaveWorkflowRequest{
		Scope: scope, RepositoryId: repository, BaseVersion: base, Workflow: workflow,
	}))
	if err != nil {
		t.Errorf("Saving the workflow in %s on base %d failed: %v.", scope, base, err)
		t.FailNow()
	}
	if reply.Msg.GetVersion() != base+1 {
		t.Errorf("The workflow save returned version %d. Want %d.", reply.Msg.GetVersion(), base+1)
	}
}

func restDAssertWorkflowFile(t *testing.T, file string, want *webv1.Workflow) {
	t.Helper()
	body, err := os.ReadFile(file)
	if err != nil {
		t.Errorf("The workflow file could not be read: %v.", err)
		return
	}
	restDAssertWorkflowBody(t, body, want)
}

func restDAssertWorkflowBody(t *testing.T, body []byte, want *webv1.Workflow) {
	t.Helper()
	var got webv1.Workflow
	if err := protojson.Unmarshal(body, &got); err != nil {
		t.Errorf("The workflow copy could not be decoded: %v.", err)
	} else if !proto.Equal(&got, want) {
		t.Errorf("The workflow copy %q differs from the expected definition %q.", got.GetName(), want.GetName())
	}
}

func restDAssertSprintWorkflow(t *testing.T, f *partThreeBFixture, project, sprint string, want *webv1.Workflow) {
	t.Helper()
	sum := f.sprint(t, project, sprint).GetWorkflowSha256()
	body := scalar[[]byte](t, f.db, "SELECT body FROM workflow_copies WHERE sha256 = $1", sum)
	restDAssertWorkflowBody(t, body, want)
}

func restDEffectiveWorkflow(t *testing.T, f *partThreeBFixture, project string, source webv1.WorkflowSource, workflow *webv1.Workflow) {
	t.Helper()
	reply, err := f.work.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: project}))
	if err != nil {
		t.Errorf("The project's workflow could not be read: %v.", err)
		return
	}
	if reply.Msg.GetSource() != source || !proto.Equal(reply.Msg.GetWorkflow(), workflow) {
		t.Errorf("The project uses %s from %s. Want %s from %s.",
			reply.Msg.GetWorkflow().GetName(), reply.Msg.GetSource(), workflow.GetName(), source)
	}
}

func restDDeleteWorkflow(t *testing.T, service lgtmv1connect.WorkflowServiceClient, scope webv1.WorkflowScope, repository *string, file string) {
	t.Helper()
	_, err := service.DeleteWorkflow(t.Context(), partThreeBKeyed(&webv1.DeleteWorkflowRequest{
		Scope: scope, RepositoryId: repository,
	}))
	if err != nil {
		t.Errorf("Deleting the %s override failed: %v.", scope, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("The deleted override file is still present: %v.", err)
	}
	versions, err := os.ReadDir(filepath.Join(filepath.Dir(file), "versions"))
	if !os.IsNotExist(err) && (err != nil || len(versions) != 0) {
		t.Errorf("The deleted override still has %d version copies: %v.", len(versions), err)
	}
}

func restDAssertWorkflowUse(t *testing.T, service lgtmv1connect.WorkflowServiceClient, scope webv1.WorkflowScope, repository string) {
	t.Helper()
	list, err := service.ListWorkflows(t.Context(), connect.NewRequest(&webv1.ListWorkflowsRequest{}))
	if err != nil {
		t.Errorf("The workflow scopes could not be listed: %v.", err)
		return
	}
	if !slices.ContainsFunc(list.Msg.GetEntries(), func(entry *webv1.WorkflowEntry) bool {
		return entry.GetScope() == scope && entry.GetRepositoryId() == repository && entry.GetProjects() > 0
	}) {
		t.Errorf("The workflow list does not show a project using %s.", scope)
	}
}
