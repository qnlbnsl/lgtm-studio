package agents

import (
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// A review of a repair goes back to the reviewer that knows the work only when that reviewer has the
// same place in the run. Another place gets its own agent, with its own profile.
func TestReviewerIsUsedAgainInItsPlaceOnly(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	f.withWorkflows(t)
	reviewer := func(id string) *webv1.WorkflowAgent {
		return &webv1.WorkflowAgent{Id: id, Profile: "reviewer", Folder: webv1.AgentFolder_AGENT_FOLDER_LEAD_READ_ONLY,
			Work: webv1.AgentWork_AGENT_WORK_REVIEW, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}
	}
	storetest.Exec(t, f.observer, "DELETE FROM workflow_assignments")
	workflowtest.Run(t, f.db, f.leadReport.project, &webv1.Workflow{Version: 1, Id: "two-reviewers", Name: "Two reviewers",
		Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
			WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Starts: []string{"style", "safety"}}, reviewer("style"), reviewer("safety")},
		Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."}}})
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, _, err := f.service.Workflows.AssignFirst(ctx, tx, f.leadReport.project, f.leadReport.agent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	start := func(place, previous string) StartedWorker {
		t.Helper()
		started, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Agent: place, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: "Check the submission.",
			Harness: "claude", InLeadCheckout: true, PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, PreviousReviewer: previous})
		if err != nil {
			t.Fatal(err)
		}
		return started
	}
	first := start("style", "")
	worker := f.workerReport(t, first)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopWorker(ctx, tx, worker.machine, f.leadReport.agent, worker.agent)
	})
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if other := start("safety", first.ID); other.ID == first.ID {
		t.Fatal("The reviewer of one place was used in another place.")
	}
	if again := start("style", first.ID); again.ID != first.ID || again.StartID == first.StartID {
		t.Fatalf("The reviewer %s of the same place was not used again: %s.", first.ID, again.ID)
	}
}

// An import explorer gets the prompt that its run pinned, also after the owner changed it, and the
// scope of its part of the import stays with it.
func TestExplorerGetsItsPinnedPromptAndItsScope(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	setupImportInstructions(t, f.actionsFixture)
	workflowtest.Exec(t, f.db, actionTables)
	workflowtest.OtherWork(t, f.db)
	workflowtest.Exec(t, f.db, "UPDATE projects SET import_request_id = 'import' WHERE id = $1", f.leadReport.project)
	workflowtest.Exec(t, f.db, `INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256)
 SELECT id,repository_id,'define',$2 FROM projects WHERE id=$1`, f.leadReport.project, make([]byte, 32))
	profile := func(version int, prompt string) {
		t.Helper()
		body, err := protojson.Marshal(&webv1.AgentProfile{Id: "import-explorer", Name: "Import explorer", Purpose: "Reads", Prompt: prompt,
			Permissions: []string{"repository.read", "result.return"}, Tools: []string{"submit_discovery_report"}})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		workflowtest.Exec(t, f.db, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'import-explorer', $1, 'Import explorer', $2, $3, 'approved', now())`, version, body, sum[:])
	}
	profile(1, "Read the way the owner asked for.")
	f.service.Workflows = workflow.NewService(f.db)
	workflowtest.Adopt(t, f.db)
	profile(2, "A text from after the start of the run.")
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_EXPLORER, Agent: "explorer", Task: "Report your findings.",
		Harness: "claude", InLeadCheckout: true, DiscoveryPart: "products", PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, ReadOnlyBoundary: true,
		RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}})
	if err != nil {
		t.Fatal(err)
	}
	got := storetest.Scalar[string](t, f.observer, "SELECT text FROM role_instructions WHERE agent_id = $1", worker.ID)
	if !strings.Contains(got, "Read the way the owner asked for.") || !strings.Contains(got, "read-only import explorer for products") || strings.Contains(got, "A text from after") {
		t.Fatalf("The explorer got the instructions %q.", got)
	}
	// Only a start that holds a part of the discovery gets the tool that hands in its report.
	start := f.lastStart(t)
	offers := func(when string, tools ...string) {
		t.Helper()
		if !slices.Equal(start.GetTools(), tools) || (len(tools) > 0 && start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER) {
			t.Fatalf("The explorer's %s has the tool set %s with %v, want %v.", when, start.GetToolSet(), start.GetTools(), tools)
		}
	}
	offers("start", "submit_discovery_report")
	workflowtest.Exec(t, f.db, "INSERT INTO import_discovery(project_id,part,worker_id) VALUES($1,'products',$2)", f.leadReport.project, worker.ID)
	resume := func() {
		t.Helper()
		start.Tools = nil
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, _, err := f.service.composeResumeInstructions(ctx, tx, worker.ID, f.leadReport.project, "claude", start)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	resume()
	offers("resume", "submit_discovery_report")
	workflowtest.Exec(t, f.db, "UPDATE import_discovery SET worker_id='another'")
	resume()
	offers("resume without its part")
}
