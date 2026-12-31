package linktest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of sprint B of stage 1, part 3: the build loop as the default workflow. They
// run on the fixture of sprint A: the real server and the real runner against a real PostgreSQL,
// with the stand-in for the harness and a real Git.
//
// The stand-in needs nothing new for sprint B. It calls any tool by its name, so it calls the tools
// and fields of sprint B as it calls those of sprint A, and its action "where" reports the branch
// and the commit of its folder, which is how a check observes the start point of a worktree.
//
// The checks choose these readings of the design:
//   - The arguments of the fields of sprint B are their names in tools.proto, as s1-loop-B-C1 built
//     them: fix, fix_reason, statements, tests_task_id, users_cannot_see, verdict, grade, flags,
//     the role team_lead and sprint_id, and the tool write_end_result.
//   - The server has no setting for a folder of workflow files yet (see the result of
//     s1-loop-A-X1). A check that needs a sprint planned under another workflow file gives the
//     sprint a kept copy of the changed workflow in the database. That is the state that the server
//     keeps for a sprint planned under such a file: a sprint reads its workflow only from its copy.

// partThreeBFixture is the fixture of sprint A with the owner's calls of sprint B.
type partThreeBFixture struct {
	*partThreeAFixture
}

// newPartThreeBFixture starts the fixture of sprint A, whose machine runs Claude Code only.
func newPartThreeBFixture(t *testing.T) *partThreeBFixture {
	t.Helper()
	return &partThreeBFixture{partThreeAFixture: newPartThreeAFixture(t)}
}

// newPartThreeBCodexFixture starts the fixture of sprint 8, whose machine runs Claude Code and
// Codex, with a client of WorkService.
func newPartThreeBCodexFixture(t *testing.T) *partThreeBFixture {
	t.Helper()
	return newPartThreeBCodexWithOptions(t, lifecycleOptions{})
}

func newPartThreeBCodexWithOptions(t *testing.T, options lifecycleOptions) *partThreeBFixture {
	t.Helper()
	eight := newSprintEightWithOptions(t, options)
	return &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: eight.sprintSevenFixture,
		work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(eight.server.HTTPClient), eight.server.URL)}}
}

// refusedWith waits for a call that must be refused, and checks the kind of the server's refusal.
// It returns the sentence that the agent read.
func (f *partThreeBFixture) refusedWith(t *testing.T, startID, agentID, name string, want linkv1.ToolRefusalKind,
	match func(*linkv1.CallToolRequest) bool,
) string {
	t.Helper()
	if kind := f.refused(t, startID, agentID, name, match); kind != want {
		t.Fatalf("The call %s was refused as %s, want %s. The agent read: %s", name, kind, want, f.record(t, startID, name).text())
	}
	return f.record(t, startID, name).text()
}

// partThreeBKeyed wraps a call of the owner with its own request key.
func partThreeBKeyed[T any](msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	return req
}

// stage returns the project's phase and end result, as WatchProjectStages shows them.
func (f *partThreeBFixture) stage(t *testing.T, projectID string) *webv1.ProjectStage {
	t.Helper()
	stages := partThreeASnapshot(t, "project stages", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectStagesResponse], error) {
		return f.work.WatchProjectStages(ctx, connect.NewRequest(&webv1.WatchProjectStagesRequest{ProjectId: &projectID}))
	}).GetAll().GetStages()
	if index := slices.IndexFunc(stages, func(stage *webv1.ProjectStage) bool { return stage.GetId() == projectID }); index >= 0 {
		return stages[index]
	}
	t.Fatal("WatchProjectStages did not show the project.")
	return nil
}

// teams returns the project's teams, as WatchTeams shows them.
func (f *partThreeBFixture) teams(t *testing.T, projectID string) []*webv1.Team {
	t.Helper()
	return partThreeASnapshot(t, "teams", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchTeamsResponse], error) {
		return f.work.WatchTeams(ctx, connect.NewRequest(&webv1.WatchTeamsRequest{ProjectId: projectID}))
	}).GetAll().GetTeams()
}

// sprint returns one sprint of the project, as WatchSprints shows it.
func (f *partThreeBFixture) sprint(t *testing.T, projectID, sprintID string) *webv1.Sprint {
	t.Helper()
	sprints := f.sprints(t, projectID)
	if index := slices.IndexFunc(sprints, func(sprint *webv1.Sprint) bool { return sprint.GetId() == sprintID }); index >= 0 {
		return sprints[index]
	}
	t.Fatal("WatchSprints did not show the sprint.")
	return nil
}

// passedProduct returns the evidence lines that the pass of a product review needs, one for each check
// of the sprint.
func (f *partThreeAFixture) passedProduct(t *testing.T, projectID, sprintID, result string) string {
	t.Helper()
	var lines []string
	for _, sprint := range f.sprints(t, projectID) {
		if sprint.GetId() == sprintID {
			for _, check := range sprint.GetAcceptance() {
				lines = append(lines, check.GetId()+": "+result)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// passedChecks returns the evidence lines that a pass needs, one for each check of the review's brief.
func passedChecks(review *webv1.Task, result string) string {
	var lines []string
	for line := range strings.SplitSeq(review.GetBrief(), "\n") {
		if check, _, ok := strings.Cut(line, ": <evidence>"); ok {
			lines = append(lines, check+": "+result)
		}
	}
	return strings.Join(lines, "\n")
}

// reviewOf waits until the project holds a review task of the subject that no holder finished yet,
// other than the review tasks in skip, and returns it.
func (f *partThreeBFixture) reviewOf(t *testing.T, projectID, subjectID string, skip ...string) *webv1.Task {
	t.Helper()
	var found *webv1.Task
	waitFor(t, sprintSixWait, "the review task that the server adds", func() bool {
		for _, task := range f.tasks(t, projectID) {
			if task.GetKind() == webv1.TaskKind_TASK_KIND_REVIEW && task.GetSubjectTaskId() == subjectID &&
				!slices.Contains(skip, task.GetId()) {
				found = task
				return true
			}
		}
		return false
	})
	return found
}

// keepChangedCopy gives a sprint a kept copy of its workflow that change altered, as if the sprint
// had been planned under a changed workflow file. It returns a function that gives the sprint its
// earlier copy back.
func (f *partThreeBFixture) keepChangedCopy(t *testing.T, sprintID string, change func(workflow map[string]any)) func() {
	t.Helper()
	earlier := scalar[[]byte](t, f.db, "SELECT workflow_sha256 FROM sprints WHERE id = $1", sprintID)
	body := scalar[[]byte](t, f.db, "SELECT body FROM workflow_copies WHERE sha256 = $1", earlier)
	var workflow map[string]any
	if json.Unmarshal(body, &workflow) != nil {
		t.Fatal("The sprint's kept copy of its workflow is not a JSON object.")
	}
	change(workflow)
	changed, err := json.Marshal(workflow)
	if err != nil {
		t.Fatal("Could not encode the changed workflow.")
	}
	sum := sha256.Sum256(changed)
	execute(t, f.db, "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2) ON CONFLICT (sha256) DO NOTHING", sum[:], changed)
	execute(t, f.db, "UPDATE sprints SET workflow_sha256 = $2 WHERE id = $1", sprintID, sum[:])
	return func() { execute(t, f.db, "UPDATE sprints SET workflow_sha256 = $2 WHERE id = $1", sprintID, earlier) }
}

// These board scenarios have no test runner. Only their sprint skips the run
// requirement. TestTestingPoolGatesTheBuildTree exercises that requirement.
func (f *partThreeBFixture) withoutTestRuns(t *testing.T, sprintID string) {
	t.Helper()
	f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		workflow["settings"].(map[string]any)["tests"] = false
	})
}

// partThreeBSetSteps changes the steps of one phase of a workflow in its JSON form.
func partThreeBSetSteps(t *testing.T, workflow map[string]any, phaseID, steps string) {
	t.Helper()
	phases, _ := workflow["phases"].([]any)
	for _, entry := range phases {
		if phase, _ := entry.(map[string]any); phase != nil && phase["id"] == phaseID {
			phase["steps"] = steps
			return
		}
	}
	t.Fatalf("The workflow has no phase %s.", phaseID)
}

// partThreeBSetReviewVendor changes the rule of a reviewer's vendor of a workflow in its JSON form.
func partThreeBSetReviewVendor(t *testing.T, workflow map[string]any, rule webv1.ReviewVendorRule) {
	t.Helper()
	settings, _ := workflow["settings"].(map[string]any)
	if settings == nil {
		t.Fatal("The workflow has no settings.")
	}
	settings["review_vendor"] = rule.String()
}

// shippedSteps returns the steps of a phase of the project's effective workflow, which is the
// shipped build loop while the server has no folder of workflow files.
func (f *partThreeBFixture) shippedSteps(t *testing.T, projectID, phaseID string) string {
	t.Helper()
	reply, err := f.work.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: projectID}))
	if err != nil || reply.Msg.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED {
		t.Fatalf("GetWorkflow did not return the shipped build loop (%s).", connect.CodeOf(err))
	}
	for _, phase := range reply.Msg.GetWorkflow().GetPhases() {
		if phase.GetId() == phaseID {
			if steps := strings.TrimRight(phase.GetSteps(), "\n"); steps != "" {
				return steps
			}
		}
	}
	t.Fatalf("The shipped build loop has no steps for the phase %s.", phaseID)
	return ""
}

// partThreeBStatement returns the statement of a number, or nil.
func partThreeBStatement(result *webv1.EndResult, number uint32) *webv1.Statement {
	statements := result.GetStatements()
	if index := slices.IndexFunc(statements, func(s *webv1.Statement) bool { return s.GetNumber() == number }); index >= 0 {
		return statements[index]
	}
	return nil
}

// partThreeBNumbers returns the numbers of a tool's result list.
func partThreeBNumbers(fields map[string]any, key string) []uint32 {
	list, _ := fields[key].([]any)
	numbers := make([]uint32, 0, len(list))
	for _, entry := range list {
		if number, ok := entry.(float64); ok {
			numbers = append(numbers, uint32(number))
		}
	}
	return numbers
}

// partThreeBNumber returns a number field of a tool's result, or zero.
func partThreeBNumber(fields map[string]any, key string) uint32 {
	number, _ := fields[key].(float64)
	return uint32(number)
}
