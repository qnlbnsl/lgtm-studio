package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The states of a task, as the table stores them.
const (
	stateQueued  = "queued"
	stateClaimed = "claimed"
	stateReview  = "review"
	stateBlocked = "blocked"
	stateDone    = "done"
	stateDropped = "dropped"
)

var stateValues = map[string]linkv1.TaskState{
	stateQueued:  linkv1.TaskState_TASK_STATE_QUEUED,
	stateClaimed: linkv1.TaskState_TASK_STATE_CLAIMED,
	stateReview:  linkv1.TaskState_TASK_STATE_REVIEW,
	stateBlocked: linkv1.TaskState_TASK_STATE_BLOCKED,
	stateDone:    linkv1.TaskState_TASK_STATE_DONE,
	stateDropped: linkv1.TaskState_TASK_STATE_DROPPED,
}

func stateName(state linkv1.TaskState) string {
	for name, value := range stateValues {
		if value == state {
			return name
		}
	}
	return ""
}

// maxBriefMessageBytes bounds the composed brief that a worker receives as a message. A longer
// brief is cut, and the worker reads the whole task with read_task.
const maxBriefMessageBytes = 30 << 10

var commitForm = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// maxClaimCandidates is the most ready tasks that an unnamed claim considers, oldest first.
const maxClaimCandidates = 64

// taskRow is a task as the Board's rules read it.
type taskRow struct {
	ReadOnlyBoundary       bool
	WholeFlowReview        bool
	WorkArea               webv1.ModelWorkArea
	ComplexityReason       string
	RequiredCapabilities   []int32
	ClassificationRevision uint64
	PairedBuildID          *string
	ID                     string
	ProjectID              string
	SprintID               string
	SprintNumber           int
	SprintName             string
	Number                 int
	Title                  string
	Brief                  string
	Kind                   linkv1.TaskKind
	Files                  []string
	DependsOn              []string
	DoneWhen               string
	Complexity             linkv1.WorkerComplexity
	PlanSection            *string
	State                  string
	Holder                 *string
	HolderName             string
	HolderEnded            bool
	LastEvent              uint32
	Outcome                *int32
	Summary                string
	Commit                 *string
	// HeadCommit is the head of the holder's checkout at the finish, as its runner read it.
	HeadCommit  *string
	HandoffNote string
	// TestsTaskID is the tests task of a build task, and SubjectID the task that a review task
	// that the server added reviews.
	TestsTaskID *string
	SubjectID   *string
}

func (t taskRow) label() string { return strconv.Itoa(t.SprintNumber) + "." + strconv.Itoa(t.Number) }

const taskRowSelect = `
SELECT t.id, t.project_id, t.sprint_id, s.number, s.name, t.number, t.title, t.brief, t.kind, t.files,
    t.depends_on, t.done_when, t.complexity, t.plan_section, t.state, t.holder_agent_id,
    coalesce(a.name, ''), coalesce(a.state IN ('stopped', 'failed') AND a.resume_mark IS NULL, false),
    t.outcome, t.summary, t.commit, t.handoff_note, t.tests_task_id, t.subject_task_id, t.work_area,t.complexity_reason,t.required_capabilities,t.classification_revision,t.paired_build_task_id,t.read_only_boundary,t.whole_flow_review,t.head_commit,t.last_event_number
FROM tasks t JOIN sprints s ON s.id = t.sprint_id LEFT JOIN agents a ON a.id = t.holder_agent_id`

func scanTaskRow(row pgx.Row) (taskRow, error) {
	var t taskRow
	var kind, complexity int32
	err := row.Scan(&t.ID, &t.ProjectID, &t.SprintID, &t.SprintNumber, &t.SprintName, &t.Number, &t.Title, &t.Brief,
		&kind, &t.Files, &t.DependsOn, &t.DoneWhen, &complexity, &t.PlanSection, &t.State, &t.Holder, &t.HolderName,
		&t.HolderEnded, &t.Outcome, &t.Summary, &t.Commit, &t.HandoffNote, &t.TestsTaskID, &t.SubjectID, &t.WorkArea, &t.ComplexityReason, &t.RequiredCapabilities, &t.ClassificationRevision, &t.PairedBuildID, &t.ReadOnlyBoundary, &t.WholeFlowReview, &t.HeadCommit, &t.LastEvent)
	t.Kind, t.Complexity = linkv1.TaskKind(kind), linkv1.WorkerComplexity(complexity)
	return t, err
}

// readTask reads a task of a project. It returns found false when the project has no such task.
func readTask(ctx context.Context, q querier, projectID, taskID string) (taskRow, bool, error) {
	if !validID(taskID) {
		return taskRow{}, false, nil
	}
	t, err := scanTaskRow(q.QueryRow(ctx, taskRowSelect+" WHERE t.id = $1 AND ($2 = '' OR t.project_id = $2)", taskID, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, nil
	}
	return t, err == nil, err
}

// revision is the commit that a review of the task reads: the one that its holder named, or else the
// head of the holder's checkout at the finish. It is empty when neither is known.
func (t taskRow) revision() string {
	if t.Commit != nil {
		return *t.Commit
	}
	if t.HeadCommit != nil {
		return *t.HeadCommit
	}
	return ""
}

func (t taskRow) summary() *linkv1.TaskSummary {
	caps := make([]webv1.ModelCapability, 0, len(t.RequiredCapabilities))
	for _, c := range t.RequiredCapabilities {
		caps = append(caps, webv1.ModelCapability(c))
	}
	paired := derefTaskID(t.TestsTaskID)
	if paired == "" {
		paired = derefTaskID(t.PairedBuildID)
	}
	return &linkv1.TaskSummary{LastEvent: t.LastEvent,
		ReadOnlyBoundary: t.ReadOnlyBoundary, WholeFlowReview: t.WholeFlowReview, WorkArea: t.WorkArea, ComplexityReason: t.ComplexityReason, RequiredCapabilities: caps, ClassificationRevision: t.ClassificationRevision, PairedAssignmentId: paired, ReviewedSubjectId: derefTaskID(t.SubjectID),
		TaskId: t.ID, SprintId: t.SprintID, Label: t.label(), Title: t.Title, Kind: t.Kind, State: stateValues[t.State],
		HolderAgentId: t.Holder, HolderName: t.HolderName, HolderEnded: t.HolderEnded, Complexity: t.Complexity,
	}
}

// event is one event of a task's history.
type event struct {
	kind     webv1.TaskEventKind
	agent    *Agent
	byOwner  bool
	withSeat bool
	outcome  *linkv1.TaskOutcome
	commit   *string
	note     string
}

// addEvent appends an event to a task's history and keeps the newest 128.
func addEvent(ctx context.Context, tx *store.Tx, taskID string, e event) error {
	var number int
	if err := tx.QueryRow(ctx, "UPDATE tasks SET last_event_number = last_event_number + 1 WHERE id = $1 RETURNING last_event_number",
		taskID).Scan(&number); err != nil {
		return err
	}
	var agentID *string
	var harness, model, effort string
	if e.agent != nil {
		agentID = &e.agent.ID
		if e.withSeat {
			harness, model, effort = e.agent.Harness, e.agent.ModelID, e.agent.EffortID
		}
	}
	var outcome *int32
	if e.outcome != nil {
		value := int32(*e.outcome)
		outcome = &value
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO task_events (task_id, number, kind, agent_id, by_owner, harness, model_id, effort_id, outcome, commit, note)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		taskID, number, int32(e.kind), agentID, e.byOwner, harness, model, effort, outcome, e.commit,
		cut(e.note, maxEventNoteBytes)); err != nil {
		return err
	}
	if number > maxHistory {
		if _, err := tx.Exec(ctx, "DELETE FROM task_events WHERE task_id = $1 AND number <= $2", taskID, number-maxHistory); err != nil {
			return err
		}
	}
	return recordTask(ctx, tx, taskID)
}

// taskSpec is a task to add, checked.
type taskSpec struct {
	spec *linkv1.TaskSpec
	// dependsOn holds the identifiers of existing tasks, and earlier holds the places of earlier
	// tasks of the same call, counted from 1.
	dependsOn []string
	earlier   []int
	// testsTask names an existing tests task of a build task, and testsEarlier the place of a tests
	// task of the same call. The build task depends on it.
	testsTask    string
	testsEarlier int
}

// checkSpec checks one task to add. A task of a call may depend on an earlier task of the same
// call as "#n", where n is its place in the call, counted from 1.
func checkSpec(ctx context.Context, q querier, p project, spec *linkv1.TaskSpec, place int) (taskSpec, error) {
	projectID := p.ID
	checked := taskSpec{spec: spec}
	switch {
	case p.Import && (spec.GetKind() == linkv1.TaskKind_TASK_KIND_REVIEW || spec.GetWholeFlowReview()):
		return checked, invalid("Studio schedules the parallel review of the complete import candidate after submission.")
	case !validLine(spec.GetTitle(), maxTitleBytes):
		return checked, invalid("A task's title must be one nonblank line of at most 256 bytes.")
	case !validText(spec.GetBrief(), maxBriefBytes) || blank(spec.GetBrief()):
		return checked, invalid("A task's brief must be nonblank text of at most 16,384 bytes.")
	case spec.GetKind() == linkv1.TaskKind_TASK_KIND_UNSPECIFIED || linkv1.TaskKind_name[int32(spec.GetKind())] == "":
		return checked, invalid("A task's kind must be build, tests, review or other.")
	case !validText(spec.GetDoneWhen(), maxDoneWhenBytes):
		return checked, invalid("A task's \"done when\" checks must be text of at most 4,096 bytes.")
	case len(taskChecks("", spec.GetTitle(), spec.GetDoneWhen())) > 128:
		return checked, invalid("Split more than 128 acceptance checks across smaller tasks before assigning work.")
	case spec.GetComplexity() == linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED ||
		linkv1.WorkerComplexity_name[int32(spec.GetComplexity())] == "":
		return checked, invalid("A task's complexity must be low, medium or high.")
	case spec.PlanSection != nil && !validText(spec.GetPlanSection(), maxPlanSectionBytes):
		return checked, invalid("A task's section of the plan must be at most 256 bytes.")
	}
	if subject := spec.ReviewedSubjectId; subject != "" {
		if slices.Contains(spec.DependsOn, subject) {
			return checked, invalid("A review waits for submission automatically. Remove the dependency on its subject.")
		}
		if spec.Kind != linkv1.TaskKind_TASK_KIND_REVIEW {
			return checked, invalid("Only a review task names a reviewed subject.")
		}
		if _, found, err := readTask(ctx, q, projectID, subject); err != nil {
			return checked, err
		} else if !found {
			return checked, errTaskUnknown
		}
	}
	if paired := spec.PairedAssignmentId; paired != "" {
		if spec.Kind != linkv1.TaskKind_TASK_KIND_TESTS {
			return checked, invalid("Only a tests task names its paired build task.")
		}
		build, found, err := readTask(ctx, q, projectID, paired)
		if err != nil {
			return checked, err
		}
		if !found || build.Kind != linkv1.TaskKind_TASK_KIND_BUILD {
			return checked, invalid("The paired build task must belong to this project.")
		}
	}
	files, err := taskFiles(spec.GetFiles())
	if err != nil {
		return checked, err
	}
	// The caller's message is a part of its request, which stays as it was sent.
	checked.spec = proto.CloneOf(spec)
	checked.spec.Files = files
	if len(spec.GetDependsOn()) > maxTaskDepends {
		return checked, invalid("A task depends on at most 32 tasks.")
	}
	seen := map[string]bool{}
	for _, dependency := range spec.GetDependsOn() {
		if seen[dependency] {
			return checked, invalid("A task names the same dependency twice.")
		}
		seen[dependency] = true
		if rest, ok := strings.CutPrefix(dependency, "#"); ok {
			n, err := strconv.Atoi(rest)
			if err != nil || n < 1 || n >= place || place == 0 {
				return checked, invalid("A task may depend on an earlier task of the same call as \"#n\", where n is its place in the call.")
			}
			checked.earlier = append(checked.earlier, n)
			continue
		}
		if _, found, err := readTask(ctx, q, projectID, dependency); err != nil {
			return checked, err
		} else if !found {
			return checked, errTaskUnknown
		}
		checked.dependsOn = append(checked.dependsOn, dependency)
	}
	if err := checkTestsTask(ctx, q, projectID, spec, place, &checked); err != nil {
		return checked, err
	}
	return checked, nil
}

// checkTestsTask checks the tests task that a build task names: a tests task of the project, or
// "#n" for an earlier task of the same call, whose kind AddTasks checks. The build task then
// depends on it.
func checkTestsTask(ctx context.Context, q querier, projectID string, spec *linkv1.TaskSpec, place int, checked *taskSpec) error {
	if spec.TestsTaskId == nil {
		return nil
	}
	if spec.GetKind() != linkv1.TaskKind_TASK_KIND_BUILD {
		return invalid("Only a build task names its tests task.")
	}
	ref := spec.GetTestsTaskId()
	if rest, ok := strings.CutPrefix(ref, "#"); ok {
		n, err := strconv.Atoi(rest)
		if err != nil || n < 1 || n >= place || place == 0 {
			return invalid("A build task may name an earlier tests task of the same call as \"#n\", where n is its place in the call.")
		}
		checked.testsEarlier = n
		if !slices.Contains(checked.earlier, n) {
			checked.earlier = append(checked.earlier, n)
		}
	} else {
		tests, found, err := readTask(ctx, q, projectID, ref)
		switch {
		case err != nil:
			return err
		case !found:
			return errTaskUnknown
		case tests.Kind != linkv1.TaskKind_TASK_KIND_TESTS:
			return invalid("The tests task of a build task must be a task of the kind tests.")
		}
		checked.testsTask = ref
		if !slices.Contains(checked.dependsOn, ref) {
			checked.dependsOn = append(checked.dependsOn, ref)
		}
	}
	if len(checked.dependsOn)+len(checked.earlier) > maxTaskDepends {
		return invalid("A task depends on at most 32 tasks, its tests task among them.")
	}
	return nil
}

// setTestsTask stores the tests task of a build task, or clears it.
func setTestsTask(ctx context.Context, tx *store.Tx, taskID string, testsTaskID *string) error {
	_, err := tx.Exec(ctx, "UPDATE tasks SET tests_task_id = $2 WHERE id = $1", taskID, testsTaskID)
	return err
}

// taskFiles returns the files of a task in the one spelling of the repository.
func taskFiles(files []string) ([]string, error) {
	if len(files) > maxTaskFiles {
		return nil, invalid("A task names at most 64 files.")
	}
	const each = "Each file of a task must be one nonblank line of at most 1,024 bytes, named once."
	named, err := repositoryFiles(files, each)
	if err != nil {
		return nil, err
	}
	if len(named) < len(files) {
		return nil, invalid(each)
	}
	if size(files) > maxFilesBytes {
		return nil, invalid("The files of a task hold at most 8,192 bytes together.")
	}
	return named, nil
}

// repositoryFiles returns each file once, by its path from the root of the repository. It refuses a name that
// is no line of text with the sentence, and one that can stand for another file.
func repositoryFiles(files []string, sentence string) ([]string, error) {
	var named []string
	for _, file := range files {
		if !validLine(file, maxPathBytes) {
			return nil, invalid(sentence)
		}
		name, ok := importpaths.File(file)
		if !ok {
			return nil, invalid("Name each file by its path from the root of the repository, with / between the folders. \"" + file + "\" is no such path.")
		}
		if !slices.Contains(named, name) {
			named = append(named, name)
		}
	}
	return named, nil
}

func size(files []string) (total int) {
	for _, file := range files {
		total += len(file)
	}
	return total
}

// insertTask stores a new task in a sprint and returns its identifier and number.
func insertTask(ctx context.Context, tx *store.Tx, projectID, sprintID string, spec *linkv1.TaskSpec, dependsOn []string, byOwner bool) (string, int, error) {
	if subject := spec.GetReviewedSubjectId(); subject != "" {
		// A lead may schedule the review early. A second outstanding review
		// could apply a delayed verdict after the author has made repairs.
		var eligible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tasks t
            WHERE t.id=$1 AND t.sprint_id=$2 AND t.kind<>$3 AND t.state IN ('queued','claimed','blocked')
            AND NOT EXISTS (SELECT 1 FROM tasks r WHERE r.subject_task_id=t.id AND r.state NOT IN ('done','dropped')))`, subject, sprintID, int32(linkv1.TaskKind_TASK_KIND_REVIEW)).Scan(&eligible); err != nil {
			return "", 0, err
		}
		if !eligible || slices.Contains(dependsOn, subject) {
			return "", 0, invalid("Schedule one review in the same sprint before submission. It waits for the submission automatically.")
		}
	}
	var closed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sprints s JOIN projects p ON p.id=s.project_id WHERE s.id=$1 AND p.import_request_id IS NOT NULL AND s.phase_id IN ('done','inventory'))`, sprintID).Scan(&closed); err != nil {
		return "", 0, err
	}
	if closed {
		return "", 0, invalid("Add tasks during the split or execution phase of the import.")
	}
	id, err := store.NewID()
	if err != nil {
		return "", 0, err
	}
	var number int
	if err := tx.QueryRow(ctx, "UPDATE sprints SET last_task_number = last_task_number + 1 WHERE id = $1 RETURNING last_task_number",
		sprintID).Scan(&number); err != nil {
		return "", 0, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when,
    complexity, plan_section, state, added_by_owner,work_area,complexity_reason,required_capabilities,paired_build_task_id,read_only_boundary,whole_flow_review,subject_task_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'queued', $13,$14,$15,$16,$17,$18,$19,$20)`,
		id, projectID, sprintID, number, spec.GetTitle(), spec.GetBrief(), int32(spec.GetKind()), nonNil(spec.GetFiles()),
		nonNil(dependsOn), spec.GetDoneWhen(), int32(spec.GetComplexity()), emptyNil(spec.PlanSection),
		byOwner, spec.GetWorkArea(), spec.GetComplexityReason(), capabilityNumbers(spec.RequiredCapabilities), emptyTaskID(spec.GetPairedAssignmentId()), spec.ReadOnlyBoundary, spec.WholeFlowReview, emptyTaskID(spec.ReviewedSubjectId))
	if err != nil {
		return "", 0, err
	}
	return id, number, nameStatements(ctx, tx, id, spec.GetStatements())
}

// nameStatements keeps the statements that a task delivers. They must be statements of its sprint.
func nameStatements(ctx context.Context, tx *store.Tx, taskID string, numbers []uint32) error {
	if len(numbers) > maxSprintStatements {
		return invalid("A task names at most 128 statements.")
	}
	for _, number := range numbers {
		tag, err := tx.Exec(ctx, `
INSERT INTO task_statements (task_id, number)
SELECT t.id, e.number FROM tasks t JOIN sprints s ON s.id = t.sprint_id JOIN end_result_statements e ON e.project_id = s.project_id
WHERE t.id = $1 AND e.number = $2 AND e.number = ANY(s.statements) AND NOT e.removed AND NOT e.exclusion
ON CONFLICT DO NOTHING`, taskID, int64(number))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return invalid(fmt.Sprintf("A task names each statement once, and only statements that its sprint delivers. E%d is not one of them.", number))
		}
	}
	return nil
}

var errSprintDone = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "The sprint is done, so it takes no new task.")

// AddTasks is the lead's tool add_tasks: up to 16 tasks of at most 61,440 bytes together.
func (b *Board) AddTasks(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.AddTasksRequest) (*linkv1.AddTasksResult, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	lead, p, err := b.callerLead(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	sprint, found, err := readSprint(ctx, tx, p.ID, req.GetSprintId())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errSprintUnkown
	}
	if sprint.Lane == webv1.SprintLane_SPRINT_LANE_DONE {
		return nil, errSprintDone
	}
	specs := req.GetTasks()
	size := 0
	for _, spec := range specs {
		size += proto.Size(spec)
	}
	if len(specs) == 0 || len(specs) > maxTasksPerCall || size > maxTasksCallBytes {
		return nil, invalid("A call adds from 1 to 16 tasks of at most 61,440 bytes together.")
	}
	checked := make([]taskSpec, len(specs))
	for i, spec := range specs {
		if b.modelPolicy != nil {
			if err := validateTaskClassification(ctx, tx, sprint.ID, "", spec); err != nil {
				return nil, err
			}
		}
		if checked[i], err = checkSpec(ctx, tx, p, spec, i+1); err != nil {
			return nil, err
		}
		if n := checked[i].testsEarlier; n > 0 && specs[n-1].GetKind() != linkv1.TaskKind_TASK_KIND_TESTS {
			return nil, invalid("The tests task of a build task must be a task of the kind tests.")
		}
	}
	result := &linkv1.AddTasksResult{}
	ids := make([]string, len(specs))
	for i, c := range checked {
		dependsOn := c.dependsOn
		for _, n := range c.earlier {
			dependsOn = append(dependsOn, ids[n-1])
		}
		id, number, err := insertTask(ctx, tx, p.ID, sprint.ID, c.spec, dependsOn, false)
		if err != nil {
			return nil, err
		}
		ids[i] = id
		switch {
		case c.testsEarlier > 0:
			err = setTestsTask(ctx, tx, id, &ids[c.testsEarlier-1])
		case c.testsTask != "":
			err = setTestsTask(ctx, tx, id, &c.testsTask)
		}
		if err != nil {
			return nil, err
		}
		if err := addEvent(ctx, tx, id, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_ADDED, agent: &lead}); err != nil {
			return nil, err
		}
		result.Tasks = append(result.Tasks, &linkv1.TaskRef{TaskId: id, Label: sprint.label() + "." + strconv.Itoa(number)})
	}
	return result, nil
}

// UpdateTask is the lead's tool update_task. A field that is present replaces the stored one. A
// task that is done or dropped does not change, and a task is dropped only while it is queued or
// blocked.
func (b *Board) UpdateTask(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.UpdateTaskRequest) (*linkv1.UpdateTaskResult, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	lead, p, err := b.callerLead(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	task, found, err := readTask(ctx, tx, p.ID, req.GetTaskId())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errTaskUnknown
	}
	if task.State == stateReview || (task.State != stateQueued && req.DoneWhen != nil && *req.DoneWhen != task.DoneWhen) {
		return nil, invalid("Keep the submitted work and its acceptance checks intact. Add a separate task for new scope.")
	}
	if task.State == stateDone || task.State == stateDropped {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "The task is "+task.State+", so it does not change.")
	}
	if req.GetDrop() {
		if task.State != stateQueued && task.State != stateBlocked {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "A task is dropped only while it is queued or blocked.")
		}
		if err := checkReviewDrop(ctx, tx, task); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state = 'dropped', holder_agent_id = NULL WHERE id = $1", task.ID); err != nil {
			return nil, err
		}
		if err := addEvent(ctx, tx, task.ID, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_DROPPED, agent: &lead}); err != nil {
			return nil, err
		}
		return b.updatedTask(ctx, tx, p.ID, task.ID)
	}
	// The fields are checked as a whole task, with the stored values in place of absent ones.
	spec := &linkv1.TaskSpec{
		Title: task.Title, Brief: task.Brief, Kind: task.Kind, Files: task.Files, DoneWhen: task.DoneWhen,
		Complexity: task.Complexity, PlanSection: task.PlanSection, TestsTaskId: task.TestsTaskID,
		ReadOnlyBoundary: task.ReadOnlyBoundary, WholeFlowReview: task.WholeFlowReview, WorkArea: task.WorkArea, ComplexityReason: task.ComplexityReason, RequiredCapabilities: task.summary().RequiredCapabilities, PairedAssignmentId: derefTaskID(task.PairedBuildID), ReviewedSubjectId: derefTaskID(task.SubjectID),
	}
	if req.ReadOnlyBoundary != nil {
		spec.ReadOnlyBoundary = *req.ReadOnlyBoundary
	}
	if req.WholeFlowReview != nil {
		spec.WholeFlowReview = *req.WholeFlowReview
	}
	if req.WorkArea != 0 {
		spec.WorkArea = req.WorkArea
	}
	if req.ComplexityReason != "" {
		spec.ComplexityReason = req.ComplexityReason
	}
	if len(req.RequiredCapabilities) > 0 {
		spec.RequiredCapabilities = req.RequiredCapabilities
	}
	if req.PairedAssignmentId != "" {
		spec.PairedAssignmentId = req.PairedAssignmentId
	}
	if req.ReviewedSubjectId != "" && req.ReviewedSubjectId != derefTaskID(task.SubjectID) {
		return nil, invalid("A reviewed subject is set by the review workflow.")
	}
	if req.Title != nil {
		spec.Title = req.GetTitle()
	}
	if req.Brief != nil {
		spec.Brief = req.GetBrief()
	}
	if req.DoneWhen != nil {
		spec.DoneWhen = req.GetDoneWhen()
	}
	if req.Complexity != nil {
		spec.Complexity = req.GetComplexity()
	}
	if req.PlanSection != nil {
		spec.PlanSection = req.PlanSection
	}
	if req.Files != nil {
		spec.Files = req.GetFiles().GetPaths()
	}
	if req.DependsOn != nil {
		spec.DependsOn = req.GetDependsOn().GetIds()
	}
	// An empty tests task removes it. The dependency on it stays until the lead replaces the list.
	switch {
	case req.TestsTaskId == nil:
	case req.GetTestsTaskId() == "":
		spec.TestsTaskId = nil
	default:
		spec.TestsTaskId = req.TestsTaskId
	}
	checked, err := checkSpec(ctx, tx, p, spec, 0)
	if err != nil {
		return nil, err
	}
	spec = checked.spec
	if req.DependsOn != nil {
		if err := checkNoCycle(ctx, tx, task.ID, checked.dependsOn); err != nil {
			return nil, err
		}
	} else {
		dependsOn := task.DependsOn
		if checked.testsTask != "" && !slices.Contains(dependsOn, checked.testsTask) {
			dependsOn = append(dependsOn, checked.testsTask)
		}
		checked.dependsOn = dependsOn
	}
	changedClass := spec.ReadOnlyBoundary != task.ReadOnlyBoundary || spec.WholeFlowReview != task.WholeFlowReview || spec.WorkArea != task.WorkArea || spec.Complexity != task.Complexity || spec.ComplexityReason != task.ComplexityReason || !slices.Equal(capabilityNumbers(spec.RequiredCapabilities), task.RequiredCapabilities) || !slices.Equal(spec.Files, task.Files) || spec.PairedAssignmentId != derefTaskID(task.PairedBuildID) || derefTaskID(spec.TestsTaskId) != derefTaskID(task.TestsTaskID)
	if req.ClassificationRevision != 0 && req.ClassificationRevision != task.ClassificationRevision {
		return nil, invalid("The task classification changed. Read it again.")
	}
	if b.modelPolicy != nil {
		if err := validateTaskClassification(ctx, tx, task.SprintID, task.ID, spec); err != nil {
			return nil, err
		}
	}
	if spec.ReadOnlyBoundary && !task.ReadOnlyBoundary && task.Holder != nil {
		limited := task
		limited.ReadOnlyBoundary = true
		if err := b.checkAccess(ctx, tx, limited, *task.Holder); err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(ctx, `
UPDATE tasks SET title = $2, brief = $3, done_when = $4, complexity = $5, plan_section = $6,
    files = $7, depends_on = $8,work_area=$9,complexity_reason=$10,required_capabilities=$11,paired_build_task_id=$12,read_only_boundary=$14,whole_flow_review=$15,classification_revision=classification_revision+CASE WHEN $13 THEN 1 ELSE 0 END
WHERE id = $1`, task.ID, spec.GetTitle(), spec.GetBrief(), spec.GetDoneWhen(),
		int32(spec.GetComplexity()), emptyNil(spec.PlanSection), nonNil(spec.GetFiles()), nonNil(checked.dependsOn), spec.WorkArea, spec.ComplexityReason, capabilityNumbers(spec.RequiredCapabilities), emptyTaskID(spec.PairedAssignmentId), changedClass, spec.ReadOnlyBoundary, spec.WholeFlowReview)
	if err != nil {
		return nil, err
	}
	if changedClass && b.modelPolicy != nil {
		if err := b.modelPolicy.InvalidateTask(ctx, tx, task.ID); err != nil {
			return nil, err
		}
	}
	if err := setTestsTask(ctx, tx, task.ID, spec.TestsTaskId); err != nil {
		return nil, err
	}
	if err := addEvent(ctx, tx, task.ID, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_EDITED, agent: &lead}); err != nil {
		return nil, err
	}
	return b.updatedTask(ctx, tx, p.ID, task.ID)
}

func (b *Board) updatedTask(ctx context.Context, tx *store.Tx, projectID, taskID string) (*linkv1.UpdateTaskResult, error) {
	task, _, err := readTask(ctx, tx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	return &linkv1.UpdateTaskResult{Task: task.summary()}, nil
}

// checkNoCycle refuses dependencies that would lead back to the task itself.
func checkNoCycle(ctx context.Context, q querier, taskID string, dependsOn []string) error {
	var cycle bool
	err := q.QueryRow(ctx, `
WITH RECURSIVE reach (id) AS (
    SELECT unnest($2::text[])
    UNION
    SELECT unnest(t.depends_on) FROM tasks t JOIN reach r ON t.id = r.id
)
SELECT EXISTS (SELECT 1 FROM reach WHERE id = $1)`, taskID, nonNil(dependsOn)).Scan(&cycle)
	if err != nil {
		return err
	}
	if cycle {
		return invalid("A task cannot depend on itself, directly or through other tasks.")
	}
	return nil
}

// ListTasks is the tool list_tasks: the tasks of the caller's project, optionally of one sprint
// and of some states, up to 128 and 61,440 bytes.
func (b *Board) ListTasks(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.ListTasksRequest) (*linkv1.ListTasksResult, error) {
	caller, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	sprintID := ""
	if req.SprintId != nil {
		sprint, found, err := readSprint(ctx, tx, caller.ProjectID, req.GetSprintId())
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errSprintUnkown
		}
		sprintID = sprint.ID
	}
	states := make([]string, 0, len(req.GetStates()))
	for _, state := range req.GetStates() {
		name := stateName(state)
		if name == "" {
			return nil, invalid("A state of the list is not known.")
		}
		states = append(states, name)
	}
	rows, err := tx.Query(ctx, taskRowSelect+`
WHERE t.project_id = $1 AND ($2 = '' OR t.sprint_id = $2) AND (cardinality($3::text[]) = 0 OR t.state = ANY($3))
ORDER BY s.number, t.number LIMIT $4`, caller.ProjectID, sprintID, states, maxListedTasks+1)
	if err != nil {
		return nil, err
	}
	tasks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (taskRow, error) { return scanTaskRow(row) })
	if err != nil {
		return nil, err
	}
	result := &linkv1.ListTasksResult{}
	size := 0
	for i, task := range tasks {
		summary := task.summary()
		size += proto.Size(summary) + 4
		if i == maxListedTasks || size > maxTasksCallBytes {
			result.More = true
			break
		}
		result.Tasks = append(result.Tasks, summary)
	}
	return result, nil
}

// ReadTask is the tool read_task: the whole task of the caller's project.
func (b *Board) ReadTask(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.ReadTaskRequest) (*linkv1.ReadTaskResult, error) {
	caller, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	task, found, err := readTask(ctx, tx, caller.ProjectID, req.GetTaskId())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errTaskUnknown
	}
	if req.StatusOnly {
		if req.ScopeAfter != nil {
			return nil, invalid("Choose either a status or a scope page.")
		}
		return taskStatus(task), nil
	}
	if req.ScopeAfter != nil {
		if err := lockWording(ctx, tx, task.ProjectID); err != nil {
			return nil, err
		}
		page, err := scopePage(ctx, tx, task.ProjectID, req.GetScopeAfter())
		if err != nil {
			return nil, err
		}
		// A brief holds the first statements. The holder receives the others here.
		if task.State == stateClaimed && deref(task.Holder) == caller.ID {
			last := int64(math.MaxInt32)
			if page.NextScopeAfter != nil {
				last = int64(page.GetNextScopeAfter())
			}
			if err := addWording(ctx, tx, task.ID, int64(req.GetScopeAfter()), last); err != nil {
				return nil, err
			}
		}
		return page, nil
	}
	return readTaskResult(ctx, tx, task)
}

// A follow-up status is intentionally small. Never present partial text as
// a complete outcome or use it in the evidence path.
func taskStatus(task taskRow) *linkv1.ReadTaskResult {
	summary := cut(task.Summary, 512)
	result := &linkv1.ReadTaskResult{Task: task.summary(), Commit: task.Commit, Summary: summary, SummaryCut: summary != task.Summary}
	if task.Outcome != nil {
		outcome := linkv1.TaskOutcome(*task.Outcome)
		result.Outcome = &outcome
	}
	return result
}

func readTaskResult(ctx context.Context, q querier, task taskRow) (*linkv1.ReadTaskResult, error) {
	result := &linkv1.ReadTaskResult{
		Task: task.summary(), SprintLabel: strconv.Itoa(task.SprintNumber), Brief: task.Brief, Files: task.Files,
		DoneWhen: task.DoneWhen, PlanSection: task.PlanSection, Summary: task.Summary, Commit: task.Commit,
		HandoffNote: task.HandoffNote,
	}
	if task.Outcome != nil {
		evidence := &webv1.Task{}
		if err := addTaskTestRuns(ctx, q, []string{task.ID}, map[string]*webv1.Task{task.ID: evidence}); err != nil {
			return nil, err
		}
		result.AcceptedTestFailures = evidence.AcceptedTestFailures
		outcome := linkv1.TaskOutcome(*task.Outcome)
		result.Outcome = &outcome
	}
	if len(task.DependsOn) > 0 {
		rows, err := q.Query(ctx, `
SELECT t.id, s.number || '.' || t.number FROM tasks t JOIN sprints s ON s.id = t.sprint_id
WHERE t.id = ANY($1) ORDER BY s.number, t.number`, task.DependsOn)
		if err != nil {
			return nil, err
		}
		refs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*linkv1.TaskRef, error) {
			var ref linkv1.TaskRef
			return &ref, row.Scan(&ref.TaskId, &ref.Label)
		})
		if err != nil {
			return nil, err
		}
		result.DependsOn = refs
	}
	return result, nil
}

// kindsOf returns the kinds of task that a worker's role takes.
func kindsOf(role string) []int32 {
	other := int32(linkv1.TaskKind_TASK_KIND_OTHER)
	switch role {
	case "explorer":
		return nil
	case "builder":
		return []int32{int32(linkv1.TaskKind_TASK_KIND_BUILD), other}
	case "test_writer":
		return []int32{int32(linkv1.TaskKind_TASK_KIND_TESTS), other}
	case "reviewer":
		return []int32{int32(linkv1.TaskKind_TASK_KIND_REVIEW), other}
	default:
		return []int32{other}
	}
}

func roleTakes(role string, kind linkv1.TaskKind) bool {
	for _, k := range kindsOf(role) {
		if k == int32(kind) {
			return true
		}
	}
	return false
}

var errRoleMismatch = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ROLE_MISMATCH,
	"A build task is taken by a builder, a tests task by a test writer, and a review task by a reviewer.")

// checkTakeable returns the refusal that stops a worker of a role from taking a task, or nil. A
// queued task must be ready. A claimed task may move only when its holder ended, and a blocked
// task only by its lead's choice.
func checkTakeable(ctx context.Context, q querier, task taskRow, role, workerID string, byLead bool) error {
	if !roleTakes(role, task.Kind) {
		return errRoleMismatch
	}
	transfer := task.State == stateClaimed || (byLead && task.State == stateBlocked)
	if blank(task.DoneWhen) || transfer {
		var importing bool
		if err := q.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id=$1", task.ProjectID).Scan(&importing); err != nil {
			return err
		}
		if importing {
			if blank(task.DoneWhen) {
				return invalid("Set done_when before assigning an import task.")
			}
			if transfer {
				return checkImportTransfer(ctx, q, task, workerID)
			}
		}
	}
	switch task.State {
	case stateQueued:
		return checkReady(ctx, q, task)
	case stateClaimed:
		if task.HolderEnded {
			return nil
		}
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD, "Another worker holds the task.")
	case stateBlocked:
		if byLead {
			return nil
		}
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "The task is blocked, and its lead decides who takes it.")
	default:
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "The task is "+task.State+", so no worker can take it.")
	}
}

// checkReady returns the refusal of a queued task that is not ready: a task it depends on is not
// done, or a claimed task of the same sprint names one of its files.
func checkReady(ctx context.Context, q querier, task taskRow) error {
	var open bool
	var held string
	err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM tasks WHERE id = ANY($1) AND state <> 'done'),
    coalesce((SELECT id FROM tasks WHERE sprint_id = $2 AND id <> $3 AND state = 'claimed' AND files && $4 ORDER BY number LIMIT 1),'')`,
		nonNil(task.DependsOn), task.SprintID, task.ID, nonNil(task.Files)).Scan(&open, &held)
	switch {
	case err != nil:
		return err
	case open:
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_NOT_READY, "A task that it depends on is not done.")
	case held != "":
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_FILES_HELD, "Task "+held+" already holds one of these files. Use read_task and resume that task if it covers the same work.")
	}
	return nil
}

// holdsClaim reports whether an agent holds a claimed task.
func holdsClaim(ctx context.Context, q querier, agentID string) (bool, error) {
	var holds bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM tasks WHERE holder_agent_id = $1 AND state = 'claimed')", agentID).Scan(&holds)
	return holds, err
}

var errHoldsTask = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ALREADY_HELD_BY_CALLER,
	"The worker already holds a claimed task. A worker holds one task at a time.")

// ErrTaskPaused lets the caller retry the same assignment without a permanent refusal.
var ErrTaskPaused = &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD, Sentence: projects.ErrPaused.Error(), Passes: true}

// hold gives a task to a worker and records the claim or the assignment with the worker's
// harness, model and effort.
func (b *Board) hold(ctx context.Context, tx *store.Tx, task taskRow, worker Agent, kind webv1.TaskEventKind, byLead *Agent) error {
	// The project lock orders claims and transfers with a pause. An old
	// holder waiting for a resume keeps its task until its writer returns.
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id=$1 FOR SHARE", task.ProjectID); err != nil {
		return err
	}
	var waiting bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id IN ($1,$2)
 AND (a.resume_mark IS NOT NULL OR `+projects.PauseCovers("a")+`))`, worker.ID, deref(task.Holder)).Scan(&waiting); err != nil {
		return err
	}
	if waiting {
		return ErrTaskPaused
	}
	// The task must still be as the checks read it. Another worker may have taken it since.
	tag, err := tx.Exec(ctx, `
UPDATE tasks SET state = 'claimed', holder_agent_id = $2
WHERE id = $1 AND state = $3 AND coalesce(holder_agent_id, '') = $4`, task.ID, worker.ID, task.State, deref(task.Holder))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD, "Another worker has just taken the task. Claim the next one.")
	}
	if b.registerSuites != nil && task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW && !task.ReadOnlyBoundary && len(task.Files) > 0 {
		if err := b.registerSuites(ctx, tx, task.ProjectID, task.Files); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM worker_retirements WHERE agent_id=$1", worker.ID); err != nil {
		return err
	}
	_, through, err := taskWording(ctx, tx, task)
	if err != nil {
		return err
	}
	if err := recordWording(ctx, tx, task.ID, through); err != nil {
		return err
	}
	if err := markReviewVendor(ctx, tx, task, worker); err != nil {
		return err
	}
	e := event{kind: kind, agent: &worker, withSeat: true}
	if byLead != nil {
		e.note = "Given by " + byLead.Name + "."
	}
	if err := addEvent(ctx, tx, task.ID, e); err != nil {
		return err
	}
	return b.taskPost(ctx, tx, task, worker, linkv1.PostKind_POST_KIND_NOTE, false, "Started.")
}

func (b *Board) checkOriginals(ctx context.Context, q querier, task taskRow, files []string) error {
	if b.beforeEdit == nil || task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW || task.ReadOnlyBoundary || len(files) == 0 {
		return nil
	}
	reason, err := b.beforeEdit(ctx, q, task.ProjectID, files)
	if unanswered := (*importscope.Unanswered)(nil); errors.As(err, &unanswered) {
		return &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: unanswered.Sentence, Passes: true}
	}
	if err != nil {
		return err
	}
	if reason != "" {
		return invalid(reason)
	}
	return nil
}

// ClaimTask is the worker's tool claim_task. Without a named task, it takes the oldest ready task
// of its lead's sprints whose kind matches its role. A task whose holder ended is taken only when
// it is named.
func (b *Board) ClaimTask(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.ClaimTaskRequest) (*linkv1.ClaimTaskResult, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	worker, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if worker.IsLead() {
		return nil, errNotWorker
	}
	if holds, err := holdsClaim(ctx, tx, worker.ID); err != nil {
		return nil, err
	} else if holds {
		return nil, errHoldsTask
	}
	if err := lockWording(ctx, tx, worker.ProjectID); err != nil {
		return nil, err
	}
	var task taskRow
	var resolution *webv1.ModelResolution
	if req.TaskId != nil {
		var found bool
		task, found, err = readTask(ctx, tx, worker.ProjectID, req.GetTaskId())
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errTaskUnknown
		}
		if err := checkClaimTeam(ctx, tx, worker, task); err != nil {
			return nil, err
		}
		if err := checkTaker(ctx, tx, task, worker.ID); err != nil {
			return nil, err
		}
		if err := b.checkAccess(ctx, tx, task, worker.ID); err != nil {
			return nil, err
		}
		if err := checkTakeable(ctx, tx, task, worker.Role, worker.ID, false); err != nil {
			return nil, err
		}
		if err := b.checkOriginals(ctx, tx, task, task.Files); err != nil {
			return nil, err
		}
		if b.modelPolicy != nil {
			resolution, err = b.modelPolicy.Assign(ctx, tx, worker.ID, task.ID)
			if err != nil {
				return nil, err
			}
		}
	} else {
		rows, err := tx.Query(ctx, `
SELECT t.id FROM tasks t JOIN sprints s ON s.id = t.sprint_id
WHERE t.project_id = $1 AND t.state = 'queued' AND t.kind = ANY($2)
    AND NOT EXISTS (SELECT 1 FROM tasks d WHERE d.id = ANY(t.depends_on) AND d.state <> 'done')
    AND NOT EXISTS (SELECT 1 FROM tasks c WHERE c.sprint_id = t.sprint_id AND c.state = 'claimed' AND c.files && t.files)
    AND `+inTeamOf("t.sprint_id", "$3::text")+`
ORDER BY t.created_at, s.number, t.number LIMIT $4`, worker.ProjectID, kindsOf(worker.Role), worker.LeadID, maxClaimCandidates)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		// The oldest ready task that this worker may take: not its own work's review, not the build
		// of its own tests. Without one, the first of those refusals answers.
		var first error
		for _, id := range ids {
			candidate, _, err := readTask(ctx, tx, worker.ProjectID, id)
			if err != nil {
				return nil, err
			}
			// Another worker may have taken it since the list was read.
			if candidate.State != "queued" {
				continue
			}
			err = checkTaker(ctx, tx, candidate, worker.ID)
			if err == nil {
				err = b.checkAccess(ctx, tx, candidate, worker.ID)
			}
			if err == nil {
				err = b.checkOriginals(ctx, tx, candidate, candidate.Files)
			}
			var refusal *Refusal
			if errors.As(err, &refusal) {
				first = cmp.Or(first, err)
				continue
			}
			if err != nil {
				return nil, err
			}
			// Assign binds the candidate. A second assignment before hold would
			// validate a continuation against a task that still has no holder.
			if b.modelPolicy != nil {
				resolution, err = b.modelPolicy.Assign(ctx, tx, worker.ID, candidate.ID)
				if err != nil {
					if errors.Is(err, modelpolicy.ErrAssignment) {
						first = cmp.Or(first, err)
						continue
					}
					return nil, err
				}
			}
			task = candidate
			break
		}
		if task.ID == "" {
			if first != nil {
				return nil, first
			}
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TASK_READY, "No ready task matches the worker's role.")
		}
	}
	if err := b.hold(ctx, tx, task, worker, webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED, nil); err != nil {
		return nil, err
	}
	task, _, err = readTask(ctx, tx, worker.ProjectID, task.ID)
	if err != nil {
		return nil, err
	}
	result, err := readTaskResult(ctx, tx, task)
	if err != nil {
		return nil, err
	}
	scope, next, err := taskWording(ctx, tx, task)
	if err != nil {
		return nil, err
	}
	if scope != "" {
		result.Scope, result.NextScopeAfter = &scope, next
	}
	return &linkv1.ClaimTaskResult{Task: result, ModelResolution: resolution}, nil
}

// assignment is a task that a lead may give to one of its workers.
type assignment struct {
	lead    Agent
	project project
	task    taskRow
}

// checkAssign returns the refusal that stops a lead from giving a task to a worker of a role.
// workerID names the worker that takes it, or is empty for a worker that start_worker starts.
func (b *Board) checkAssign(ctx context.Context, tx *store.Tx, leadID, taskID, role, workerID string) (assignment, error) {
	lead, p, err := b.callerLead(ctx, tx, leadID)
	if err != nil {
		return assignment{}, err
	}
	if err := lockWording(ctx, tx, p.ID); err != nil {
		return assignment{}, err
	}
	task, found, err := readTask(ctx, tx, p.ID, taskID)
	if err != nil {
		return assignment{}, err
	}
	if !found {
		return assignment{}, errTaskUnknown
	}
	// A lead gives the tasks of its own team's sprints, to its own workers.
	if err := checkAssignTeam(ctx, tx, lead, task); err != nil {
		return assignment{}, err
	}
	if workerID != "" {
		if err := checkTaker(ctx, tx, task, workerID); err != nil {
			return assignment{}, err
		}
		if err := b.checkAccess(ctx, tx, task, workerID); err != nil {
			return assignment{}, err
		}
	}
	if err := checkTakeable(ctx, tx, task, role, workerID, true); err != nil {
		return assignment{}, err
	}
	if err := b.checkOriginals(ctx, tx, task, task.Files); err != nil {
		return assignment{}, err
	}
	return assignment{lead: lead, project: p, task: task}, nil
}

// CheckStartTask returns the refusal that stops a lead from starting a worker of a role on a task,
// before the worker exists. The role is "builder", "test_writer" or "reviewer". The Teams part
// calls it before start_worker starts a worker, and AssignTask once the worker exists.
func (b *Board) CheckStartTask(ctx context.Context, tx *store.Tx, leadID, taskID, role string) error {
	_, err := b.checkAssign(ctx, tx, leadID, taskID, role, "")
	return err
}

// CheckAssignTask returns the refusal of assign_task, or nil, without writing. The worker must be
// a living worker of the lead that holds no claimed task. The Teams part calls it before it
// delivers the brief.
func (b *Board) CheckAssignTask(ctx context.Context, tx *store.Tx, leadID string, req *linkv1.AssignTaskRequest) error {
	_, _, err := b.checkAssignWorker(ctx, tx, leadID, req)
	return err
}

func (b *Board) checkAssignWorker(ctx context.Context, tx *store.Tx, leadID string, req *linkv1.AssignTaskRequest) (assignment, Agent, error) {
	lead, err := ReadAgent(ctx, tx, leadID)
	if err != nil {
		return assignment{}, Agent{}, err
	}
	unknown := refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "The lead started no worker with that identifier.")
	if !validID(req.GetWorkerId()) {
		return assignment{}, Agent{}, unknown
	}
	worker, err := ReadAgent(ctx, tx, req.GetWorkerId())
	var refusal *Refusal
	if errors.As(err, &refusal) || err == nil && (worker.LeadID != lead.ID || worker.isChat()) {
		return assignment{}, Agent{}, unknown
	}
	if err != nil {
		return assignment{}, Agent{}, err
	}
	if worker.IsLead() {
		return assignment{}, Agent{}, errTeamLeadTakesNoTask
	}
	if worker.Ended() {
		return assignment{}, Agent{}, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED, "The worker has stopped or failed.")
	}
	if holds, err := holdsClaim(ctx, tx, worker.ID); err != nil {
		return assignment{}, Agent{}, err
	} else if holds {
		return assignment{}, Agent{}, errHoldsTask
	}
	a, err := b.checkAssign(ctx, tx, leadID, req.GetTaskId(), worker.Role, worker.ID)
	return a, worker, err
}

// AssignTask is the board's half of the lead's tool assign_task. It gives the task to the worker
// and returns the brief that the Teams part delivers to the worker as a message. It also gives a
// task to a worker that start_worker has just made.
func (b *Board) AssignTask(ctx context.Context, tx *store.Tx, leadID string, req *linkv1.AssignTaskRequest) (Assigned, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return Assigned{}, err
		}
	}
	a, worker, err := b.checkAssignWorker(ctx, tx, leadID, req)
	if err != nil {
		return Assigned{}, err
	}
	var resolution *webv1.ModelResolution
	if b.modelPolicy != nil {
		resolution, err = b.modelPolicy.Assign(ctx, tx, worker.ID, a.task.ID)
		if err != nil {
			return Assigned{}, err
		}
	}
	// The import brief can still name the previous holder's branch here.
	brief, err := Brief(ctx, tx, a.task.ID)
	if err != nil {
		return Assigned{}, err
	}
	if err := b.hold(ctx, tx, a.task, worker, webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED, &a.lead); err != nil {
		return Assigned{}, err
	}
	return Assigned{TaskID: a.task.ID, Label: a.task.label(), Brief: brief, Resolution: resolution}, nil
}

// Assigned is a task given to a worker.
type Assigned struct {
	Resolution *webv1.ModelResolution
	TaskID     string
	Label      string
	// Brief is the composed brief that the worker receives as a message.
	Brief string
}

// Brief composes the brief that a worker receives as its first message or with assign_task: the
// task's label and title, its sprint, its files, its dependencies, its "done when" checks, the
// note of the last handoff, and the brief. It is cut to 30 kibibytes; the worker reads the rest
// with read_task.
func Brief(ctx context.Context, q querier, taskID string) (string, error) {
	task, found, err := readTask(ctx, q, "", taskID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errTaskUnknown
	}
	result, err := readTaskResult(ctx, q, task)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	p, _, err := readProject(ctx, q, task.ProjectID)
	if err != nil {
		return "", err
	}
	if p.Import {
		preview, err := importPreviewInstructions(ctx, q, task.ProjectID)
		if err != nil {
			return "", err
		}
		b.WriteString(preview)
		b.WriteString("Import board task. Work only on the assigned assets and acceptance checks. Use local fixtures, no product changes or test suites. Use finish_task with evidence for a completion, blocker or handoff. Studio routes the result once. Do not repeat it in a post. Leave shared records and integration to the team lead.\n")
	}
	b.WriteString("Your task is " + task.label() + ": " + task.Title + "\n")
	b.WriteString("Sprint " + strconv.Itoa(task.SprintNumber) + ": " + task.SprintName + "\n")
	b.WriteString("Kind: " + kindWord(task.Kind) + "\n")
	b.WriteString("Task identifier: " + task.ID + "\n")
	if p.Import {
		repair, err := importTakeoverBrief(ctx, q, task)
		if err != nil {
			return "", err
		}
		b.WriteString(repair)
	}
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW {
		b.WriteString("You may use Studio tools, including finish_task, at Read only and in plan mode. Filing changes Studio records and leaves the checkout unchanged. File the verdict or report what blocks you with finish_task before your last answer.\n")
		instructions, err := productReviewInstructions(ctx, q, task.ID)
		if err != nil {
			return "", err
		}
		b.WriteString(instructions)
	}
	if !p.Import {
		scope, next, err := taskWording(ctx, q, task)
		if err != nil {
			return "", err
		}
		if scope != "" {
			b.WriteString("\nProject scope. Respect exclusions and leave pending additions out.\n" + scope)
		}
		if next != nil {
			b.WriteString("Read the remaining decisions with read_task and scope_after " + strconv.Itoa(int(*next)) + " before you start.\n")
		}
	}
	if len(task.Files) > 0 {
		b.WriteString("\nFiles you may edit:\n")
		for _, file := range task.Files {
			b.WriteString("- " + file + "\n")
		}
	}
	if len(result.GetDependsOn()) > 0 {
		b.WriteString("\nIt depends on:")
		for i, ref := range result.GetDependsOn() {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(" " + ref.GetLabel())
		}
		b.WriteString("\n")
	}
	if task.DoneWhen != "" {
		b.WriteString("\nDone when:\n" + task.DoneWhen + "\n")
	}
	if task.PlanSection != nil && *task.PlanSection != "" {
		b.WriteString("\nSection of the plan: " + *task.PlanSection + "\n")
	}
	if task.HandoffNote != "" {
		b.WriteString("\nNote of the last holder:\n" + task.HandoffNote + "\n")
	}
	b.WriteString("\nBrief:\n" + task.Brief + "\n")
	b.WriteString("\nFinish the task with finish_task: complete, blocked or handoff, with a summary.")
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW {
		b.WriteString(" A review finishes as complete with the verdict pass or changes, a grade from 0 to 10, and its flags.")
	}
	text := b.String()
	if len(text) > maxBriefMessageBytes {
		text = cut(text, maxBriefMessageBytes-128) + "\n\nThe brief is cut here. Read the whole task with read_task."
	}
	return text, nil
}

func kindWord(kind linkv1.TaskKind) string {
	switch kind {
	case linkv1.TaskKind_TASK_KIND_BUILD:
		return "build"
	case linkv1.TaskKind_TASK_KIND_TESTS:
		return "tests"
	case linkv1.TaskKind_TASK_KIND_REVIEW:
		return "review"
	default:
		return "other"
	}
}

// checkWorkSaved refuses a completion that leaves nothing to check. It holds with the tests of the
// project off, because a commit is then the only record of the work. An assignment that may not write
// leaves no work.
func checkWorkSaved(importing bool, task taskRow, req *linkv1.FinishTaskRequest) error {
	if task.ReadOnlyBoundary {
		return nil
	}
	if importing {
		return checkObservedHead(req)
	}
	works := task.Kind == linkv1.TaskKind_TASK_KIND_BUILD || task.Kind == linkv1.TaskKind_TASK_KIND_TESTS
	if req.GetCommit() != "" || !works && len(req.GetFilesChanged()) == 0 {
		return nil
	}
	return invalid("Name the commit that holds the work. If the task needs no change, finish it as blocked and say why.")
}

// checkObservedHead holds a completion to the head that the runner read in a clean checkout. The task may
// only inspect, so it needs no commit of its own, and its review reads that head. A commit that the agent
// names must be the same one.
func checkObservedHead(req *linkv1.FinishTaskRequest) error {
	if err := checkHeadKnown(req); err != nil {
		return err
	}
	if head := req.GetHeadCommit(); req.GetCommit() != "" && req.GetCommit() != head {
		return invalid("The commit is not the head of your checkout, which is " + head + ". Finish the task with that commit, or check out the commit that holds the work.")
	}
	return nil
}

// checkHeadKnown refuses a completion when the runner did not read a head in a clean checkout.
func checkHeadKnown(req *linkv1.FinishTaskRequest) error {
	switch {
	case req.GetUncommittedChanges():
		return invalid("Your checkout holds uncommitted changes. Commit them in a worktree of your own, or let your lead commit a shared checkout. Then finish the task again.")
	case !commitForm.MatchString(req.GetHeadCommit()):
		return invalid("The runner could not read your checkout. Finish the task again. If it is refused again, finish it as blocked and say why.")
	}
	return nil
}

// checkWorkObserved refuses a completion whose commit the runner did not find. The runner names the
// tree of a commit only when it is the head of the worker's checkout and nothing there is
// uncommitted, so the text of the agent alone is never the record of a change. A review that names
// a commit claims to have read it there, so it needs the same proof, also with tests turned off. The
// work of an import passed checkObservedHead before.
func checkWorkObserved(importing bool, task taskRow, req *linkv1.FinishTaskRequest) error {
	if importing || req.GetCommit() == "" || commitForm.MatchString(req.GetTreeId()) || task.ReadOnlyBoundary {
		return nil
	}
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && len(req.GetFilesChanged()) == 0 {
		return invalid("The runner did not find this commit as the head of a clean checkout. Check out the commit that you reviewed, or finish the review without a commit.")
	}
	return invalid("The runner did not find this commit as the head of a clean checkout. Commit every change, and name the head of your worktree.")
}

// FinishTask is the worker's tool finish_task. "Complete" makes the task done. "Blocked" makes it
// blocked, and the holder keeps it. "Handoff" returns it to queued with the summary as the note
// for the next holder, and the holder releases it.
func (b *Board) FinishTask(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.FinishTaskRequest) (*linkv1.FinishTaskResult, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	worker, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if worker.IsLead() {
		return nil, errNotWorker
	}
	task, found, err := readTask(ctx, tx, worker.ProjectID, req.GetTaskId())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errTaskUnknown
	}
	if task.Holder == nil || *task.Holder != worker.ID {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD, "The worker does not hold the task.")
	}
	if task.State != stateClaimed && task.State != stateBlocked {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "The task is "+task.State+", so it cannot be finished.")
	}
	switch {
	case !validText(req.GetSummary(), maxSummaryBytes) || blank(req.GetSummary()):
		return nil, invalid("The summary must be nonblank text of at most 20,480 bytes.")
	case req.Commit != nil && !commitForm.MatchString(req.GetCommit()):
		return nil, invalid("The commit must be 40 or 64 lowercase hexadecimal characters.")
	case len(req.GetFilesChanged()) > maxChangedFiles:
		return nil, invalid("A finish names at most 256 changed files.")
	}
	if size(req.GetFilesChanged()) > maxFilesBytes {
		return nil, invalid("The changed files hold at most 8,192 bytes together.")
	}
	changed, err := repositoryFiles(req.GetFilesChanged(), "Each changed file must be one nonblank line of at most 1,024 bytes.")
	if err != nil {
		return nil, err
	}
	// The receipt of the call holds the hash of the request as it was sent.
	req = proto.CloneOf(req)
	req.FilesChanged = changed
	if err := checkReviewFinish(task, req); err != nil {
		return nil, err
	}
	var importing bool
	if err := tx.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id = $1", task.ProjectID).Scan(&importing); err != nil {
		return nil, err
	}
	var state string
	switch req.GetOutcome() {
	case linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE:
		if err := checkWorkSaved(importing, task, req); err != nil {
			return nil, err
		}
		if err := b.checkOriginals(ctx, tx, task, req.FilesChanged); err != nil {
			return nil, err
		}
		if importing && !task.ReadOnlyBoundary {
			// checkWorkSaved also binds any named commit to the observed head.
			if err := b.checkImportPaths(ctx, tx, task.ProjectID, worker.ID, req.GetHeadCommit()); err != nil {
				return nil, err
			}
		}
		state = stateDone
	case linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED:
		if task.State == stateBlocked {
			return nil, invalid("This task is already blocked. Post a Note to add context.")
		}
		state = stateBlocked
	case linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF:
		state = stateQueued
	default:
		return nil, invalid("The outcome must be complete, blocked or handoff.")
	}
	task.Commit, task.HeadCommit = req.Commit, nil
	if commitForm.MatchString(req.GetHeadCommit()) {
		task.HeadCommit = req.HeadCommit
	}
	verified, summary, err := reviewedChecks(ctx, tx, task, worker.ID, req)
	if err != nil {
		return nil, err
	}
	req.Summary = summary
	var tested *taskTestEvidence
	if state == stateDone {
		// Tool refusals commit. Check the run before giving the assignment completion credit.
		if err := checkReviewEvidence(ctx, tx, task, worker.ID, req); err != nil {
			return nil, err
		}
		tested, err = taskRun(ctx, tx, task, req)
		if err != nil {
			return nil, err
		}
		if err := checkWorkObserved(importing, task, req); err != nil {
			return nil, err
		}
		if err := checkPropertyAdmission(ctx, tx, task, tested, req); err != nil {
			return nil, err
		}
		review := false
		if !importing {
			review, err = goesToReview(ctx, tx, task)
			if err != nil {
				return nil, err
			}
			review = review || (task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW && tested != nil && len(tested.ChangedTests) > 0)
		}
		if review {
			state = stateReview
			// The reviewer starts at the commit of the work, and the owner's permission holds it. The
			// runner names the tree of a commit that it found in the checkout. An assignment that may
			// not write has no such commit, so its review reads the head of the checkout.
			if req.GetCommit() == "" || !commitForm.MatchString(req.GetTreeId()) {
				if err := checkObservedHead(req); err != nil {
					return nil, err
				}
			}
		}
		if b.modelPolicy != nil {
			if err := b.modelPolicy.CompleteAssignment(ctx, tx, worker.ID, task.ID); err != nil {
				return nil, err
			}
		}
	}
	holder := &worker.ID
	if state != stateBlocked && state != stateReview {
		holder = nil
	}
	var verdict *int32
	if req.GetVerdict() != linkv1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED {
		value := int32(req.GetVerdict())
		verdict = &value
	}
	var grade *int32
	if req.Grade != nil {
		value := int32(req.GetGrade())
		grade = &value
	}
	flags := make([]int32, 0, len(req.GetFlags()))
	for _, flag := range req.GetFlags() {
		flags = append(flags, int32(flag))
	}
	var completedBy *string
	if req.GetOutcome() == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE {
		completedBy = &worker.ID
	}
	handoff := task.HandoffNote
	if state == stateQueued {
		handoff = cut(req.GetSummary(), maxHandoffNoteBytes)
	}
	if _, err := tx.Exec(ctx, `
UPDATE tasks SET state = $2, holder_agent_id = $3, outcome = $4, summary = $5, commit = $6, files_changed = $7,
    handoff_note = $8, verdict = $9, grade = $10, flags = $11,
    completed_by_agent_id = coalesce($12, completed_by_agent_id), head_commit = $13
WHERE id = $1`, task.ID, state, holder, int32(req.GetOutcome()), req.GetSummary(), req.Commit,
		nonNil(req.GetFilesChanged()), handoff, verdict, grade, flags, completedBy, task.HeadCommit); err != nil {
		return nil, err
	}
	if tested != nil {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_task_runs (task_id, run_id, test_ms, wall_ms, accepted_failures, base_commit)
 SELECT $1,id,$3,$4,CASE WHEN $5 THEN accepted_failures ELSE '[]' END,$6 FROM test_runs WHERE id=$2
ON CONFLICT (task_id) DO UPDATE SET run_id = EXCLUDED.run_id,
    accepted_failures=EXCLUDED.accepted_failures,base_commit=EXCLUDED.base_commit,
    test_ms = EXCLUDED.test_ms, wall_ms = EXCLUDED.wall_ms, admitted_at = clock_timestamp()`,
			task.ID, tested.RunID, tested.TestMS, tested.WallMS, len(tested.Accepted) > 0, req.GetBaseCommit()); err != nil {
			return nil, err
		}
	}
	outcome := req.GetOutcome()
	commit := req.Commit
	if importing && req.GetCommit() != req.GetHeadCommit() {
		// A blocker or handoff can name a commit the runner did not see.
		// Only a verified commit is evidence of a contribution.
		commit = nil
	}
	if err := addEvent(ctx, tx, task.ID, event{
		kind: webv1.TaskEventKind_TASK_EVENT_KIND_FINISHED, agent: &worker, outcome: &outcome, commit: commit,
		note: req.GetSummary(),
	}); err != nil {
		return nil, err
	}
	if state == stateReview {
		if err := addReviewTask(ctx, tx, task, req.GetSummary(), tested); err != nil {
			return nil, err
		}
	}
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && state == stateDone {
		checks := verdictCheck(task.ID)
		acceptance.Set(checks, "verified", worker.ID, task.ID)
		for _, c := range checks {
			c.Evidence = excerpt(req.GetSummary(), 1024, task.ID)
		}
		if err := saveChecks(ctx, tx, task.ID, checks); err != nil {
			return nil, err
		}
	}
	if task.SubjectID != nil && verdict != nil {
		if err := saveChecks(ctx, tx, *task.SubjectID, verified); err != nil {
			return nil, err
		}
		if err := b.settleSubject(ctx, tx, task, worker, req); err != nil {
			return nil, err
		}
	}
	if req.GetOutcome() == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE {
		if state == stateDone && task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW && b.OnTaskCompleted != nil {
			if err := b.OnTaskCompleted(ctx, tx, task.ID, req.GetCommit()); err != nil {
				return nil, err
			}
		}
		if err := recordTaskProperties(ctx, tx, task, tested, req); err != nil {
			return nil, err
		}
	}
	kind := linkv1.PostKind_POST_KIND_HANDOFF
	if state == stateBlocked {
		kind = linkv1.PostKind_POST_KIND_BLOCKED
	}
	if state == stateDone {
		kind = linkv1.PostKind_POST_KIND_DONE
		if err := retireWorker(ctx, tx, worker.ID); err != nil {
			return nil, err
		}
	}
	// A changes verdict already returned the task to its author (or
	// escalated the blocked claim). Only the next actor gets a handoff.
	detail := req.GetSummary()
	switch state {
	case stateReview:
		detail = "Assign the queued independent review. " + detail
	case stateQueued:
		detail = "Reassign this task. " + detail
	case stateBlocked:
		detail = "Resolve this blocked task. " + detail
	case stateDone:
		if task.SubjectID != nil && req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES {
			break
		}
		ready, err := nextTaskAction(ctx, tx, task)
		if err != nil {
			return nil, err
		}
		if ready {
			kind = linkv1.PostKind_POST_KIND_HANDOFF
			detail = "Check the newly ready work or advance the sprint. " + detail
		}
	}
	// The author hears a request for changes, and nobody else has work from it. The lead can read it,
	// and the findings of a pass, in the channel.
	forLead := task.SubjectID != nil && (req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES || len(req.GetFindings()) > 0)
	if err := b.taskPost(ctx, tx, task, worker, kind, forLead, detail); err != nil {
		return nil, err
	}
	return &linkv1.FinishTaskResult{State: stateValues[state]}, nil
}

// HeldTask returns the task that a worker holds claimed, or found false. The Teams part names it
// in the notice of a turn that ends while the worker holds a task it did not finish.
func HeldTask(ctx context.Context, q querier, workerID string) (TaskRef, bool, error) {
	row := q.QueryRow(ctx, taskRowSelect+" WHERE t.holder_agent_id = $1 AND t.state = 'claimed'", workerID)
	task, err := scanTaskRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskRef{}, false, nil
	}
	if err != nil {
		return TaskRef{}, false, err
	}
	return TaskRef{ID: task.ID, Label: task.label(), Title: task.Title}, true, nil
}

// TaskRef names a task in a notice.
type TaskRef struct {
	ID, Label, Title string
}

// WorkerChanged updates the tasks that a worker holds when the worker changes: the website shows
// whether a task's holder ended, and the task's history records the end. It runs in the write of
// the change.
func WorkerChanged(ctx context.Context, tx *store.Tx, workerID string, ended bool) error {
	if ended {
		if _, err := tx.Exec(ctx, "DELETE FROM worker_retirements WHERE agent_id=$1", workerID); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, "SELECT id FROM tasks WHERE holder_agent_id = $1", workerID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !ended {
			if err := recordTask(ctx, tx, id); err != nil {
				return err
			}
			continue
		}
		worker, err := ReadAgent(ctx, tx, workerID)
		if err != nil {
			return err
		}
		if err := addEvent(ctx, tx, id, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_HOLDER_ENDED, agent: &worker}); err != nil {
			return err
		}
	}
	return nil
}

// The owner's AddTask, which WorkService calls in its keyed write.

// ownerAddTask adds a task of the owner to a sprint whose lane is not done, and tells the lead.
func (b *Board) ownerAddTask(ctx context.Context, tx *store.Tx, sprintID string, spec *webv1.TaskSpec) (string, error) {
	sprint, p, err := b.ownerSprint(ctx, tx, sprintID)
	if err != nil {
		return "", err
	}
	if sprint.Lane == webv1.SprintLane_SPRINT_LANE_DONE {
		return "", ownerError{code: codeFailedPrecondition, sentence: "The sprint is done, so it takes no new task."}
	}
	linkSpec := &linkv1.TaskSpec{
		Title: spec.GetTitle(), Brief: spec.GetBrief(), Kind: linkv1.TaskKind(spec.GetKind()), Files: spec.GetFiles(),
		DependsOn: spec.GetDependsOn(), DoneWhen: spec.GetDoneWhen(),
		Complexity: linkv1.WorkerComplexity(spec.GetComplexity()), PlanSection: spec.PlanSection, TestsTaskId: spec.TestsTaskId,
		WorkArea: spec.WorkArea, ComplexityReason: spec.ComplexityReason, RequiredCapabilities: spec.RequiredCapabilities, PairedAssignmentId: spec.PairedAssignmentId, ReviewedSubjectId: spec.ReviewedSubjectId,
	}
	checked, err := checkSpec(ctx, tx, p, linkSpec, 0)
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return "", ownerError{code: codeInvalidArgument, sentence: refusal.Sentence}
	}
	if err != nil {
		return "", err
	}
	id, number, err := insertTask(ctx, tx, p.ID, sprint.ID, checked.spec, checked.dependsOn, true)
	if err != nil {
		return "", err
	}
	if checked.testsTask != "" {
		if err := setTestsTask(ctx, tx, id, &checked.testsTask); err != nil {
			return "", err
		}
	}
	if err := addEvent(ctx, tx, id, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_ADDED, byOwner: true}); err != nil {
		return "", err
	}
	text := "The owner added task " + sprint.label() + "." + strconv.Itoa(number) + ", " + spec.GetTitle() +
		", to sprint " + sprint.label() + ", " + sprint.Name + ". Read it with read_task " + id + "."
	if err := b.tellSprintLead(ctx, tx, p, sprint.ID, text); err != nil {
		return "", err
	}
	return id, nil
}

// The records of WorkService.

const taskSelect = `
SELECT t.id, t.project_id, t.sprint_id, t.number, s.number, t.title, t.brief, t.kind, t.files, t.depends_on,
    t.done_when, t.complexity, t.plan_section, t.state, t.holder_agent_id,
    coalesce(a.state IN ('stopped', 'failed') AND a.resume_mark IS NULL, false), t.outcome, t.summary, t.commit, t.files_changed,
    t.handoff_note, t.added_by_owner, t.tests_task_id, t.subject_task_id,
    array(SELECT r.id FROM tasks r WHERE r.subject_task_id = t.id ORDER BY r.created_at, r.number),
    t.verdict, t.grade, t.flags, t.same_vendor, coalesce(a.harness, ''), coalesce(a.model_id, ''), t.series_id, t.round,
    p.code, r.letters, t.work_area, t.complexity_reason, t.required_capabilities, t.classification_revision,
    coalesce(t.tests_task_id,t.paired_build_task_id,''), coalesce(t.subject_task_id,''), coalesce(t.acceptance_result,'')
FROM tasks t JOIN sprints s ON s.id = t.sprint_id
JOIN projects p ON p.id = t.project_id AND NOT p.deleted
JOIN repositories r ON r.id = p.repository_id
LEFT JOIN agents a ON a.id = t.holder_agent_id`

// listTasks reads the tasks that match a condition on t, with their history.
func listTasks(ctx context.Context, q querier, where string, args ...any) ([]*webv1.Task, error) {
	rows, err := q.Query(ctx, taskSelect+" WHERE "+where+" ORDER BY s.number, t.number", args...)
	if err != nil {
		return nil, err
	}
	tasks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Task, error) {
		var t webv1.Task
		var number, sprintNumber, kind, complexity int32
		var state, harness, model, savedChecks string
		var outcome, verdict, grade, round *int32
		var flags, capabilities []int32
		err := row.Scan(&t.Id, &t.ProjectId, &t.SprintId, &number, &sprintNumber, &t.Title, &t.Brief, &kind, &t.Files,
			&t.DependsOnTaskIds, &t.DoneWhen, &complexity, &t.PlanSection, &state, &t.HolderAgentId,
			&t.HolderEnded, &outcome, &t.Summary, &t.Commit, &t.FilesChanged, &t.HandoffNote, &t.AddedByOwner,
			&t.TestsTaskId, &t.SubjectTaskId, &t.ReviewTaskIds, &verdict, &grade, &flags, &t.SameVendor, &harness, &model,
			&t.SeriesId, &round, &t.ProjectCode, &t.RepositoryLetters, &t.WorkArea, &t.ComplexityReason, &capabilities, &t.ClassificationRevision, &t.PairedAssignmentId, &t.ReviewedSubjectId, &savedChecks)
		for _, c := range capabilities {
			t.RequiredCapabilities = append(t.RequiredCapabilities, webv1.ModelCapability(c))
		}
		if round != nil {
			t.Round = proto.Uint32(uint32(*round))
		}
		if verdict != nil {
			value := webv1.ReviewVerdict(*verdict)
			t.Verdict = &value
		}
		if grade != nil {
			t.Grade = proto.Uint32(uint32(*grade))
		}
		for _, flag := range flags {
			t.Flags = append(t.Flags, webv1.LedgerFlag(flag))
		}
		if t.HolderAgentId != nil {
			t.HolderVendor = vendorOf(harness, model)
		}
		t.Number, t.Label = uint32(number), strconv.Itoa(int(sprintNumber))+"."+strconv.Itoa(int(number))
		t.Kind, t.Complexity = webv1.TaskKind(kind), webv1.WorkerComplexity(complexity)
		t.State = webv1.TaskState(stateValues[state])
		if outcome != nil {
			value := webv1.TaskOutcome(*outcome)
			t.Outcome = &value
		}
		displayTaskChecks(&t, state, savedChecks)
		return &t, err
	})
	if err != nil || len(tasks) == 0 {
		return tasks, err
	}
	ids := make([]string, len(tasks))
	byID := make(map[string]*webv1.Task, len(tasks))
	for i, t := range tasks {
		ids[i], byID[t.Id] = t.Id, t
	}
	if err := addTaskTestRuns(ctx, q, ids, byID); err != nil {
		return nil, err
	}
	rows, err = q.Query(ctx, `
SELECT task_id, at, kind, agent_id, by_owner, harness, model_id, effort_id, outcome, commit, note
FROM task_events WHERE task_id = ANY($1) ORDER BY task_id, number`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var taskID string
		var e webv1.TaskEvent
		var at time.Time
		var kind int32
		var outcome *int32
		if err := rows.Scan(&taskID, &at, &kind, &e.AgentId, &e.ByOwner, &e.Harness, &e.ModelId, &e.EffortId, &outcome,
			&e.Commit, &e.Note); err != nil {
			return nil, err
		}
		e.At, e.Kind = timestamppb.New(at), webv1.TaskEventKind(kind)
		if outcome != nil {
			value := webv1.TaskOutcome(*outcome)
			e.Outcome = &value
		}
		byID[taskID].History = append(byID[taskID].History, &e)
	}
	return tasks, rows.Err()
}

func loadTask(ctx context.Context, q querier, id string) (*webv1.Task, bool, error) {
	tasks, err := listTasks(ctx, q, "t.id = $1", id)
	if err != nil || len(tasks) == 0 {
		return nil, false, err
	}
	return tasks[0], true, nil
}

func addTaskTestRuns(ctx context.Context, q querier, ids []string, tasks map[string]*webv1.Task) error {
	installed, err := testGateInstalled(ctx, q)
	if err != nil || !installed {
		return err
	}
	rows, err := q.Query(ctx, `SELECT task_id, run_id,accepted_failures FROM test_task_runs WHERE task_id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var taskID, runID, accepted string
		if err := rows.Scan(&taskID, &runID, &accepted); err != nil {
			return err
		}
		tasks[taskID].TestRunId = &runID
		if err := json.Unmarshal([]byte(accepted), &tasks[taskID].AcceptedTestFailures); err != nil {
			return err
		}
	}
	return rows.Err()
}

func derefTaskID(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}
func emptyTaskID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}
func capabilityNumbers(caps []webv1.ModelCapability) []int32 {
	out := make([]int32, 0, len(caps))
	for _, c := range caps {
		out = append(out, int32(c))
	}
	return out
}
func validateTaskClassification(ctx context.Context, q querier, sprintID, taskID string, spec *linkv1.TaskSpec) error {
	if spec.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && spec.ReviewedSubjectId == "" {
		// A round review checks a saved sprint round. A task review checks
		// a specific task and still needs its own subject and verdict.
		var bound bool
		err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM review_series s JOIN review_rounds r ON r.series_id = s.id
    WHERE s.sprint_id = $1 AND r.closed_at IS NULL AND r.author_assignment_id IS NOT NULL
      AND ($2 = '' OR EXISTS (SELECT 1 FROM tasks t WHERE t.id = $2 AND t.series_id = s.id AND t.round = r.number))
)`, sprintID, taskID).Scan(&bound)
		if err != nil {
			return err
		}
		if !bound {
			return invalid("A review needs its exact saved subject or an open review round with a saved lead assignment.")
		}
	}
	if spec.ReadOnlyBoundary && (len(spec.Files) > 0 || spec.Kind != linkv1.TaskKind_TASK_KIND_BUILD || !slices.Contains(spec.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING) || slices.Contains(spec.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE)) {
		return invalid("A read-only boundary must forbid editable files and production code changes.")
	}
	if spec.WholeFlowReview && spec.Kind != linkv1.TaskKind_TASK_KIND_REVIEW {
		return invalid("Only a review task can gate the whole flow.")
	}
	role := webv1.AgentRole_AGENT_ROLE_BUILDER
	if spec.Kind == linkv1.TaskKind_TASK_KIND_TESTS {
		role = webv1.AgentRole_AGENT_ROLE_TEST_WRITER
	}
	if spec.Kind == linkv1.TaskKind_TASK_KIND_REVIEW {
		role = webv1.AgentRole_AGENT_ROLE_REVIEWER
	}
	if _, err := modelpolicy.WorkRequest(role, spec.WorkArea, spec.Complexity, spec.RequiredCapabilities); err != nil {
		return invalid("A task needs an approved work area and explicit complexity.")
	}
	if blank(spec.ComplexityReason) || !validText(spec.ComplexityReason, 1024) || len(spec.RequiredCapabilities) > 6 {
		return invalid("A task needs a classification reason and at most six capability requirements.")
	}
	seen := map[webv1.ModelCapability]bool{}
	for _, c := range spec.RequiredCapabilities {
		if c < 1 || c > 6 || seen[c] {
			return invalid("A task has invalid capability requirements.")
		}
		seen[c] = true
	}
	return nil
}

// ReplaceFailedClaim transfers the locked claim to a fresh process in the
// same seat. Keep the task wording and vendor, and record the new assignment
// so a reminder for the first process cannot count against its replacement.
func ReplaceFailedClaim(ctx context.Context, tx *store.Tx, task, agent, start string) (int, error) {
	worker, err := ReadAgent(ctx, tx, agent)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `UPDATE tasks SET state='queued',holder_agent_id=NULL
 WHERE id=$1 AND state='claimed' AND holder_agent_id=$2 AND EXISTS (
 SELECT 1 FROM agents WHERE id=$2 AND start_id=$3 AND state='failed'
 AND failure_before_start AND NOT holds_folder AND resume_mark IS NULL)`, task, agent, start)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() != 1 {
		return 0, modelpolicy.ErrAssignment
	}
	var revision int
	if err = tx.QueryRow(ctx, `UPDATE tasks SET state='claimed',holder_agent_id=$2
 WHERE id=$1 AND state='queued' RETURNING last_event_number`, task, agent).Scan(&revision); err != nil {
		return 0, err
	}
	return revision + 1, addEvent(ctx, tx, task, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED, agent: &worker, withSeat: true})
}
