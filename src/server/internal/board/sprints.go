package board

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// rankStep is the distance between two cards of a lane after they are ordered again.
const rankStep = 1024

// callerLead returns a lead and its project. The caller's write holds the lock of its machine.
func (b *Board) callerLead(ctx context.Context, tx *store.Tx, callerID string) (Agent, project, error) {
	caller, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return Agent{}, project{}, err
	}
	p, found, err := b.lockProject(ctx, tx, caller.ProjectID, true)
	if err == nil && !found {
		err = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The lead's project was not found.")
	}
	return caller, p, err
}

// sprintRow is a sprint as the Board's rules read it.
type sprintRow struct {
	ID        string
	ProjectID string
	Number    int
	Name      string
	PhaseID   string
	Lane      webv1.SprintLane
	Workflow  []byte
	Fix       bool
}

func (s sprintRow) label() string       { return strconv.Itoa(s.Number) }
func (s sprintRow) deliverable() string { return s.label() + ". " + s.Name }

// readSprint reads a sprint of a project. It returns found false when the project has no such
// sprint.
func readSprint(ctx context.Context, q querier, projectID, sprintID string) (sprintRow, bool, error) {
	if !validID(sprintID) {
		return sprintRow{}, false, nil
	}
	var s sprintRow
	var lane int32
	err := q.QueryRow(ctx, `
SELECT id, project_id, number, name, phase_id, lane, workflow_sha256, fix FROM sprints
WHERE id = $1 AND ($2 = '' OR project_id = $2)`, sprintID, projectID).
		Scan(&s.ID, &s.ProjectID, &s.Number, &s.Name, &s.PhaseID, &lane, &s.Workflow, &s.Fix)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	s.Lane = webv1.SprintLane(lane)
	return s, err == nil, err
}

// PlanSprint is the lead's tool plan_sprint. The new sprint keeps a copy of the project's
// effective workflow and starts in its first phase of a sprint, last in that phase's lane. A fix
// sprint names its reason. The lead receives the steps of the sprint's first phase.
func (b *Board) PlanSprint(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.PlanSprintRequest) (*linkv1.PlanSprintResult, error) {
	_, p, err := b.callerLead(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if p.Import {
		return nil, invalid("Import assignments come from approved requirements. Do not create an implementation plan.")
	}
	fields := sprintFields{
		name: &req.Name, goal: &req.Goal, epic: req.Epic, plan: &req.Plan, planPath: req.PlanPath,
		priority: req.Priority, setPriority: true,
		dependsOn: req.GetDependsOnSprintIds(), setDepends: true,
	}
	if err := fields.check(ctx, tx, p.ID, ""); err != nil {
		return nil, err
	}
	fixReason, err := checkFix(req.GetFix(), req.FixReason)
	if err != nil {
		return nil, err
	}
	effective, err := b.workflows.ForProject(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	if err := b.checkPlanning(ctx, tx, p, effective.Workflow.GetSettings().GetMockupApprovalBeforePlanning()); err != nil {
		return nil, err
	}
	if err := checkSprintStatements(ctx, tx, p.ID, req.GetStatements()); err != nil {
		return nil, err
	}
	first := workflow.FirstPhase(effective.Workflow, webv1.PhaseScope_PHASE_SCOPE_SPRINT)
	if first == nil {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The project's workflow has no first phase of a sprint.")
	}
	// The sprint's copy carries the project's values of its settings. Stage 2, part 9, sprint B.
	if effective, err = b.withProjectValues(ctx, tx, p.ID, effective); err != nil {
		return nil, err
	}
	sum, err := workflow.Keep(ctx, tx, effective)
	if err != nil {
		return nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	var number int
	err = tx.QueryRow(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, epic, priority, phase_id, lane, rank,
    depends_on, plan, plan_path, workflow_sha256, fix, fix_reason, statements)
SELECT $1, $2, $3, coalesce((SELECT max(number) FROM sprints WHERE project_id = $2), 0) + 1,
    $4, $5, $6, $7, $8, $9,
    coalesce((SELECT max(rank) FROM sprints WHERE project_id = $2 AND lane = $9), 0) + $10,
    $11, $12, $13, $14, $15, $16, $17
RETURNING number`,
		id, p.ID, p.RepositoryID, req.GetName(), req.GetGoal(), emptyNil(req.Epic), int32(priority(req.GetPriority())),
		first.GetId(), int32(first.GetLane()), rankStep, nonNil(req.GetDependsOnSprintIds()), req.GetPlan(),
		emptyNil(req.PlanPath), sum, fixReason != nil, fixReason, statementNumbers(req.GetStatements())).Scan(&number)
	if err != nil {
		return nil, err
	}
	if err := recordSprint(tx, p, id); err != nil {
		return nil, err
	}
	heading := "Sprint " + strconv.Itoa(number) + ", " + req.GetName() + ", was planned in " + first.GetName() + "."
	if err := b.tellProjectLead(ctx, tx, p, workflow.StepsMessage(effective.Workflow, first.GetId(), heading)); err != nil {
		return nil, err
	}
	return &linkv1.PlanSprintResult{SprintId: id, Label: strconv.Itoa(number), PhaseId: first.GetId()}, nil
}

// UpdateSprint is the lead's tool update_sprint. A field that is present replaces the stored one.
func (b *Board) UpdateSprint(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.UpdateSprintRequest) (*linkv1.UpdateSprintResult, error) {
	_, p, err := b.callerLead(ctx, tx, callerID)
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
	if p.Import && req.DependsOn != nil {
		if sprint.PhaseID != "queued" {
			return nil, invalid("Set import dependencies before starting the team.")
		}
		for _, id := range req.DependsOn.GetIds() {
			d, found, err := readSprint(ctx, tx, p.ID, id)
			if err != nil {
				return nil, err
			}
			if !found || d.Number >= sprint.Number {
				return nil, invalid("Import dependencies must name earlier deliverables.")
			}
		}
	}
	if p.Import && (req.Goal != nil || req.Statements != nil) {
		return nil, invalid("Import deliverables come from the agreed requirements. Change the draft in Define before starting work.")
	}
	fields := sprintFields{
		name: req.Name, goal: req.Goal, epic: req.Epic, plan: req.Plan, planPath: req.PlanPath,
		setDepends: req.DependsOn != nil, dependsOn: req.GetDependsOn().GetIds(),
	}
	if req.Priority != nil {
		fields.priority, fields.setPriority = req.GetPriority(), true
	}
	if err := fields.check(ctx, tx, p.ID, sprint.ID); err != nil {
		return nil, err
	}
	// A present fix or reason replaces the stored one, and the pair must stay a valid fix sprint.
	fixReason, err := sprintFixReason(ctx, tx, sprint.ID)
	if err != nil {
		return nil, err
	}
	fix := fixReason != nil
	if req.Fix != nil {
		fix = req.GetFix()
	}
	if req.FixReason != nil {
		fixReason = req.FixReason
	}
	if !fix {
		fixReason = nil
	}
	if fixReason, err = checkFix(fix, fixReason); err != nil {
		return nil, err
	}
	if err := checkSprintStatements(ctx, tx, p.ID, req.GetStatements().GetNumbers()); err != nil {
		return nil, err
	}
	// Adding newly approved scope to an existing sprint needs the same
	// screen decision as planning a new sprint for it.
	if numbers := req.GetStatements().GetNumbers(); len(numbers) > 0 {
		var addsProposal bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM sprints s JOIN end_result_statements e ON e.project_id = s.project_id
    WHERE s.id = $1 AND e.proposed AND e.number = ANY($2) AND NOT (e.number = ANY(s.statements)))`,
			sprint.ID, statementNumbers(numbers)).Scan(&addsProposal); err != nil {
			return nil, err
		}
		if addsProposal {
			effective, err := b.workflows.ForProject(ctx, tx, p.ID)
			if err != nil {
				return nil, err
			}
			if err := b.checkPlanning(ctx, tx, p, effective.Workflow.GetSettings().GetMockupApprovalBeforePlanning()); err != nil {
				return nil, err
			}
		}
	}
	_, err = tx.Exec(ctx, `
UPDATE sprints SET
    name = coalesce($2, name), goal = coalesce($3, goal),
    epic = CASE WHEN $4 THEN $5 ELSE epic END,
    priority = CASE WHEN $6 THEN $7 ELSE priority END,
    plan = coalesce($8, plan),
    plan_path = CASE WHEN $9 THEN $10 ELSE plan_path END,
    depends_on = CASE WHEN $11 THEN $12 ELSE depends_on END,
    fix = $13, fix_reason = $14,
    statements = CASE WHEN $15 THEN $16 ELSE statements END
WHERE id = $1`,
		sprint.ID, req.Name, req.Goal, req.Epic != nil, emptyNil(req.Epic), fields.setPriority, int32(priority(fields.priority)),
		req.Plan, req.PlanPath != nil, emptyNil(req.PlanPath), fields.setDepends, nonNil(fields.dependsOn),
		fixReason != nil, fixReason, req.Statements != nil, statementNumbers(req.GetStatements().GetNumbers()))
	if err != nil {
		return nil, err
	}
	if err := recordSprint(tx, p, sprint.ID); err != nil {
		return nil, err
	}
	summary, err := sprintSummary(ctx, tx, sprint.ID)
	if err != nil {
		return nil, err
	}
	return &linkv1.UpdateSprintResult{Sprint: summary}, nil
}

// sprintFields are the fields of a sprint that a lead sets. A nil pointer leaves a field as it is.
type sprintFields struct {
	name, goal, epic, plan, planPath *string
	priority                         linkv1.SprintPriority
	setPriority                      bool
	dependsOn                        []string
	setDepends                       bool
}

// check returns a refusal when a field breaks its rule. A sprint depends only on other sprints of
// its project.
func (f sprintFields) check(ctx context.Context, tx *store.Tx, projectID, sprintID string) error {
	switch {
	case f.name != nil && !validLine(*f.name, maxSprintNameBytes):
		return invalid("A sprint's name must be one nonblank line of at most 256 bytes.")
	case f.goal != nil && (!validText(*f.goal, maxSprintGoalBytes) || blank(*f.goal)):
		return invalid("A sprint's goal must be nonblank text of at most 4,096 bytes.")
	case f.epic != nil && *f.epic != "" && !validLine(*f.epic, maxEpicBytes):
		return invalid("A sprint's epic must be one line of at most 128 bytes.")
	case f.plan != nil && !validText(*f.plan, maxPlanBytes):
		return invalid("A sprint's plan must be text of at most 32,768 bytes. Keep a longer plan in the repository and give its path.")
	case f.planPath != nil && *f.planPath != "" && !validLine(*f.planPath, maxPlanPathBytes):
		return invalid("A plan's path must be one line of at most 1,024 bytes.")
	case f.setPriority && f.priority != linkv1.SprintPriority_SPRINT_PRIORITY_UNSPECIFIED &&
		linkv1.SprintPriority_name[int32(f.priority)] == "":
		return invalid("The sprint's priority is not known.")
	case f.setDepends && len(f.dependsOn) > maxSprintDepends:
		return invalid("A sprint depends on at most 32 sprints.")
	}
	if !f.setDepends {
		return nil
	}
	seen := make(map[string]bool, len(f.dependsOn))
	for _, id := range f.dependsOn {
		if id == sprintID {
			return invalid("A sprint cannot depend on itself.")
		}
		if seen[id] {
			return invalid("A sprint names the same dependency twice.")
		}
		seen[id] = true
		if _, found, err := readSprint(ctx, tx, projectID, id); err != nil {
			return err
		} else if !found {
			return errSprintUnkown
		}
	}
	return nil
}

func blank(s string) bool {
	for _, r := range s {
		if r != ' ' && r != '\n' && r != '\t' && r != '\r' {
			return false
		}
	}
	return true
}

// priority returns the stored priority: an unspecified priority is normal.
func priority(p linkv1.SprintPriority) linkv1.SprintPriority {
	if p == linkv1.SprintPriority_SPRINT_PRIORITY_UNSPECIFIED {
		return linkv1.SprintPriority_SPRINT_PRIORITY_NORMAL
	}
	return p
}

// emptyNil stores an absent or empty optional text as NULL.
func emptyNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// maxFixReasonBytes bounds the reason of a fix sprint.
const maxFixReasonBytes = 1024

// checkFix returns the stored reason of a fix sprint, or nil for another sprint. A fix sprint
// needs a reason, and another sprint takes none.
func checkFix(fix bool, reason *string) (*string, error) {
	switch {
	case !fix && reason != nil && *reason != "":
		return nil, invalid("Only a fix sprint has a reason of a fix.")
	case !fix:
		return nil, nil
	case reason == nil || !validText(*reason, maxFixReasonBytes) || blank(*reason):
		return nil, invalid("A fix sprint needs a nonblank reason of at most 1,024 bytes.")
	}
	return reason, nil
}

// sprintFixReason reads the stored reason of a fix sprint, or nil for another sprint.
func sprintFixReason(ctx context.Context, q querier, sprintID string) (*string, error) {
	var reason *string
	err := q.QueryRow(ctx, "SELECT fix_reason FROM sprints WHERE id = $1", sprintID).Scan(&reason)
	return reason, err
}

// sprintFacts reads what the gates of a sprint's moves need: the counts of its open tasks and of
// its tasks in review, and whether it is a fix sprint.
func sprintFacts(ctx context.Context, q querier, sprint sprintRow, w *webv1.Workflow, usersCannotSee bool) (workflow.Facts, error) {
	facts := workflow.Facts{Fix: sprint.Fix, UsersCannotSee: usersCannotSee}
	err := q.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE state NOT IN ('done', 'dropped')), count(*) FILTER (WHERE state = 'review')
FROM tasks WHERE sprint_id = $1`, sprint.ID).Scan(&facts.OpenTasks, &facts.TasksInReview)
	if err != nil {
		return facts, err
	}
	holds, err := reviewHolds(ctx, q, []string{sprint.ID})
	hold := holds[sprint.ID]
	facts.ProductReviewMissing = hold.needsReview(w)
	facts.ProductReviewStale = hold.stale
	facts.PlanReviewOpen = hold.planOpen
	facts.ProductReviewOpen, facts.StuckWaiting = hold.productOpen, hold.stuck
	return facts, err
}

// reviewHold is what the review series of a sprint add to the gate review_closed from sprint C.
type reviewHold struct{ productMissing, productOpen, stuck, planOpen, stale, workDone bool }

// Review can be disabled for a sprint that delivered work. An empty
// sprint needs a real verdict even when the outcome already existed.
func (h reviewHold) needsReview(w *webv1.Workflow) bool {
	return h.productMissing && workflow.Phase(w, "import") == nil && (w.GetSettings().GetAgentReview() || !h.workDone)
}

// reviewHolds serves both the move and its preview. A sprint delivers the active statements
// it names in its project's end result. Exclusions describe work outside that result.
func reviewHolds(ctx context.Context, q querier, sprintIDs []string) (map[string]reviewHold, error) {
	rows, err := q.Query(ctx, `
SELECT s.id, s.goal, product.id IS NULL,
       product.id IS NULL AND EXISTS (
           SELECT FROM end_result_statements e
           WHERE e.project_id = s.project_id AND e.number = ANY(s.statements)
             AND NOT e.removed AND NOT e.exclusion
       ),
       product.id IS NOT NULL AND product.state NOT IN (2, 5),
       EXISTS (SELECT FROM review_series r WHERE r.sprint_id = s.id AND r.state = 3),
       EXISTS (SELECT 1 FROM review_series r WHERE r.sprint_id=s.id AND r.kind=1 AND r.state NOT IN (2,5)),
       EXISTS (SELECT 1 FROM tasks t WHERE t.sprint_id=s.id AND t.kind<>3 AND t.state='done'),
       product.id IS NOT NULL AND product.state IN (2,5),
       (SELECT r.candidate_sha256 FROM review_rounds r
         WHERE r.series_id=product.id AND r.closed_at IS NOT NULL
           AND r.number=(SELECT max(latest.number) FROM review_rounds latest WHERE latest.series_id=product.id)
           AND (product.state=5 OR (EXISTS (
                SELECT 1 FROM tasks t WHERE t.series_id=r.series_id AND t.round=r.number
                  AND t.state='done' AND t.verdict=1 AND t.completed_by_agent_id IS NOT NULL)
             AND NOT EXISTS (
                SELECT 1 FROM tasks t WHERE t.series_id=r.series_id AND t.round=r.number
                  AND (t.state<>'done' OR t.verdict IS DISTINCT FROM 1 OR t.completed_by_agent_id IS NULL)))))
FROM sprints s LEFT JOIN review_series product ON product.sprint_id = s.id AND product.kind = 2
WHERE s.id = ANY($1)`, sprintIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	holds := map[string]reviewHold{}
	candidates := map[string][]byte{}
	for rows.Next() {
		var id string
		var hold reviewHold
		var closed, missing bool
		var goal string
		var candidate []byte
		if err := rows.Scan(&id, &goal, &missing, &hold.productMissing, &hold.productOpen, &hold.stuck, &hold.planOpen, &hold.workDone, &closed, &candidate); err != nil {
			return nil, err
		}
		// Explicit checklists in an unlinked sprint are also acceptance work.
		if missing && len(acceptance.Checks("sprint/"+id, goal, "")) > 1 {
			hold.productMissing = true
		}
		if closed {
			candidates[id] = candidate
		}
		holds[id] = hold
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, candidate := range candidates {
		current, err := ProductCandidate(ctx, q, id)
		if err != nil {
			return nil, err
		}
		h := holds[id]
		h.stale = !bytes.Equal(current, candidate)
		holds[id] = h
	}
	return holds, nil
}

// MoveSprint is the lead's tool move_sprint. The lead makes the moves that the sprint's workflow
// gives the lead, when their gates are met. A move of the owner is refused as "move by owner", and
// an unmet gate as "gate not met" with the server's sentence. The lead then receives the steps of
// the phase that the sprint entered.
func (b *Board) MoveSprint(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.MoveSprintRequest) (*linkv1.MoveSprintResult, error) {
	_, p, err := b.callerLead(ctx, tx, callerID)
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
	limit := maxOutputBytes
	if p.Import && sprint.PhaseID == "inventory" && req.GetToPhaseId() == "decompose" {
		limit = maxInventoryBytes
	}
	if err := checkOutput(req.GetOutput(), req.OutputUrl, limit); err != nil {
		return nil, err
	}
	w, err := workflow.Kept(ctx, tx, sprint.Workflow)
	if err != nil {
		return nil, err
	}
	if p.Import && sprint.PhaseID == "paused" {
		return nil, invalid(importPaused + "Wait for the owner to allow one more repair round.")
	}
	move, err := leadMove(w, sprint.PhaseID, req.GetToPhaseId(), "sprint")
	if err != nil {
		return nil, err
	}
	facts, err := sprintFacts(ctx, tx, sprint, w, req.GetUsersCannotSee())
	if err != nil {
		return nil, err
	}
	if err := checkLeadGate(move, facts); err != nil {
		return nil, err
	}
	if reason := completionHold(w, sprint.PhaseID, move.GetToPhaseId(), facts); reason != "" {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, reason)
	}
	if reason, err := evidenceHold(ctx, tx, w, sprint.ID, sprint.PhaseID, move.GetToPhaseId()); err != nil {
		return nil, err
	} else if reason != "" {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, reason)
	}
	phase := workflow.Phase(w, move.GetToPhaseId())
	if b.mergeFixSprint != nil && move.GetGate() == workflow.GateFixUsersCannotSee &&
		phase.GetLane() == webv1.SprintLane_SPRINT_LANE_DONE {
		sentence, err := b.mergeFixSprint(ctx, tx, p.ID, sprint.ID)
		if err != nil {
			return nil, err
		}
		if sentence != "" {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, sentence)
		}
	}
	// Only a tool call can ask the runner. A turn ending can reopen an existing submission.
	if p.Import && phase.GetId() == "verify" {
		if err := b.checkImportPaths(ctx, tx, p.ID, callerID, ""); err != nil {
			return nil, err
		}
	}
	heading := "Sprint " + sprint.label() + ", " + sprint.Name + ", entered " + phase.GetName() + "."
	if err := b.moveSprint(ctx, tx, p, sprint, w, phase, output{actor: callerID, text: req.GetOutput(), url: req.OutputUrl}, heading); err != nil {
		return nil, err
	}
	return &linkv1.MoveSprintResult{PhaseId: phase.GetId(), Lane: linkv1.SprintLane(phase.GetLane())}, nil
}

func validOutputURL(link string) bool {
	if len(link) == 0 || len(link) > maxOutputURLBytes || !validLine(link, maxOutputURLBytes) {
		return false
	}
	parsed, err := url.Parse(link)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}

// moveSprint puts a sprint into a phase, records the move's output when it carries one, and sends
// the lead the steps of the phase from the sprint's copy of its workflow. A sprint that changes its
// lane goes last in the new lane.
func (b *Board) moveSprint(ctx context.Context, tx *store.Tx, p project, sprint sprintRow, w *webv1.Workflow,
	phase *webv1.WorkflowPhase, out output, heading string,
) error {
	if p.Import {
		if phase.GetId() != "paused" && !out.byOwner {
			if err := checkInterfacePreview(ctx, tx, sprint); err != nil {
				return err
			}
		}
		staged := importStartPhase(w) == "inventory"
		if staged {
			if out.byOwner && sprint.PhaseID != "paused" {
				return importProblem("The assigned import team records this step with its evidence.")
			}
			if sprint.PhaseID == "paused" && phase.GetId() == "execute" && out.byOwner {
				out.text = retryAuthorized
			} else if err := checkImportStage(ctx, tx, sprint, phase.GetId(), out); err != nil {
				return err
			}
		}
		if phase.GetId() == "verify" {
			if paused, err := importReviewPause(ctx, tx, sprint.ID, w, ""); err != nil {
				return err
			} else if paused {
				return invalid(importPaused + "Wait for the owner to approve an amendment to this requirement. Continue independent deliverables.")
			}
		}
		if phase.GetId() == "verify" || phase.GetId() == "done" {
			var open bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE sprint_id=$1 AND state NOT IN ('done','dropped'))", sprint.ID).Scan(&open); err != nil {
				return err
			}
			if open {
				return invalid("Finish the outstanding tasks before submitting this deliverable.")
			}
		}
		if workflow.Phase(w, "verify") != nil {
			if phase.GetId() == "verify" && (sprint.PhaseID != "collect" || strings.TrimSpace(out.text) == "" || out.byOwner) {
				return invalid("Submit the team’s evidence before requesting independent review.")
			}
			if (phase.GetId() == "done" || phase.GetId() == "paused" || (!staged && phase.GetId() == "collect")) && (!out.reviewed || sprint.PhaseID != "verify") {
				return invalid("Only an assigned independent review can decide this deliverable.")
			}
		} else if phase.GetId() == "collect" {
			return invalid("Start a team lead for the approved import deliverable.")
		}
		if err := checkImportOrder(ctx, tx, sprint); err != nil {
			return err
		}
		if phase.GetId() == "done" && out.text == "" && out.url == nil {
			return invalid("Provide the verified result of this import deliverable.")
		}
	}
	var accepted []byte
	if !p.Import && phase.GetLane() == webv1.SprintLane_SPRINT_LANE_DONE {
		var err error
		if accepted, err = ProductCandidate(ctx, tx, sprint.ID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
UPDATE sprints SET phase_id = $2, lane = $3, phase_entered_at = transaction_timestamp(), accepted_sha256 = $6,
    rank = CASE WHEN lane = $3 THEN rank
        ELSE coalesce((SELECT max(rank) FROM sprints WHERE project_id = $4 AND lane = $3), 0) + $5 END
WHERE id = $1`, sprint.ID, phase.GetId(), int32(phase.GetLane()), p.ID, rankStep, accepted)
	if err != nil {
		return err
	}
	if out.text != "" || out.url != nil || out.overridden {
		if _, err := tx.Exec(ctx, `
INSERT INTO sprint_outputs (sprint_id, number, phase_id, text, url, by_owner, gate_overridden)
SELECT $1, coalesce(max(number), 0) + 1, $2, $3, $4, $5, $6 FROM sprint_outputs WHERE sprint_id = $1`,
			sprint.ID, sprint.PhaseID, out.text, out.url, out.byOwner, out.overridden); err != nil {
			return err
		}
	}
	if err := recordSprint(tx, p, sprint.ID); err != nil {
		return err
	}
	if phase.GetId() != "done" {
		if err := reopenSprintTeam(ctx, tx, sprint.ID); err != nil {
			return err
		}
	}
	handoff := func(to, text string) error {
		return b.importHandoff(ctx, tx, p, sprint.ID, phase.GetId(), out.actor, to, text)
	}
	if p.Import {
		sprint.Name, err = importTitle(ctx, tx, p.ID, sprint.Number)
		if err != nil {
			return err
		}
	}
	// The lead of the sprint's team receives the steps: its team lead, or the project lead.
	if p.Import && phase.GetId() == "verify" {
		team, err := sprintTeam(ctx, tx, sprint.ID)
		if err != nil {
			return err
		}
		return handoff(p.LeadID, "Deliverable "+sprint.deliverable()+" is awaiting independent review. Integrate its commits into your local import branch first. "+importReviewerStart(team)+" Studio applies the verdict. Keep the team available for fixes. Team evidence:\n"+out.text)
	}
	if p.Import && phase.GetId() == "paused" {
		return handoff(p.LeadID, "Deliverable "+sprint.deliverable()+": "+out.text+" Continue independent work. The owner can allow one more fix and review in Deliverables. Do not ask again, retry or amend requirements to authorize a repair.")
	}
	if p.Import && out.byOwner && out.text == retryAuthorized {
		if _, err := tx.Exec(ctx, "UPDATE sprints SET acceptance_result=NULL WHERE id=$1", sprint.ID); err != nil {
			return err
		}
		team, err := repairTeam(ctx, tx, p, sprint.ID)
		if err != nil {
			return err
		}
		message := "Deliverable " + sprint.deliverable() + ": " + retryAuthorized + " Reuse verified tasks and address the last findings only."
		if team != "" {
			return b.tellSprintLead(ctx, tx, p, sprint.ID, message+" Resubmit for independent review.")
		}
		return b.tellProjectLead(ctx, tx, p, message+" Start a replacement team for sprint_id "+sprint.ID+".")
	}
	if p.Import && out.reviewed && (phase.GetId() == "collect" || phase.GetId() == "execute") {
		if strings.HasPrefix(out.text, importPaused) {
			return handoff(p.LeadID, "Deliverable "+sprint.deliverable()+": "+out.text+" Do not retry or replace the team. Continue independent deliverables. Explain the blocker and use write_end_result with one proposal beginning Amend statement "+sprint.label()+": followed by the complete revised requirement. Keep all agreed checks for a retry. Fix failing states instead of redefining them. After the amendment prefix start with Change: and one short, neutral sentence naming what changes. Put the complete requirements on the next lines. Keep the blocker in failure_prevented and mention the retry separately. The owner decides in End result. Do not ask again in chat.")
		}
		team, err := repairTeam(ctx, tx, p, sprint.ID)
		if err != nil {
			return err
		}
		if team != "" {
			message := "Fix the findings and resubmit with move_sprint to verify. "
			if phase.GetId() == "execute" {
				message = "For previously verified tasks use add_tasks to assign a new repair for the affected checks only. Complete its independent task review. Keep unrelated passes. Move to collect for integration, then verify. "
			}
			return handoff(team, message+out.text)
		}
		return handoff(p.LeadID, "Restart the team for sprint_id "+sprint.ID+" to fix and resubmit. "+out.text)
	}
	if p.Import && phase.GetId() == "done" {
		next, queued, err := pendingImportAction(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if queued != "" {
			return b.importHandoff(ctx, tx, p, queued, "queued", out.actor, p.LeadID, "Import deliverable "+sprint.deliverable()+" passed independent review. "+next)
		}
		if next != "" {
			// The pass is already visible on the sprint. Another team owns the next move.
			return nil
		}
		return handoff(p.LeadID, "All import deliverables passed independent review. Integrate the verified work and move the project to delivery.")
	}
	steps := workflow.StepsMessage(w, phase.GetId(), heading)
	if out.actor != "" {
		to, err := sprintTeam(ctx, tx, sprint.ID)
		if err != nil {
			return err
		}
		if to != "" && to != out.actor {
			return b.WorkerEvent(ctx, tx, out.actor, to, "", "", steps, linkv1.PostKind_POST_KIND_HANDOFF)
		}
	}
	return b.tellSprintLead(ctx, tx, p, sprint.ID, steps)
}

// sprintSummary returns the link's summary of a sprint, with the counts of its tasks.
func sprintSummary(ctx context.Context, q querier, sprintID string) (*linkv1.SprintSummary, error) {
	var s linkv1.SprintSummary
	var number int
	var lane int32
	err := q.QueryRow(ctx, `
SELECT s.id, s.number, s.name, s.phase_id, s.lane,
    count(t.id) FILTER (WHERE t.state = 'queued'), count(t.id) FILTER (WHERE t.state = 'claimed'),
    count(t.id) FILTER (WHERE t.state = 'review'), count(t.id) FILTER (WHERE t.state = 'blocked'),
    count(t.id) FILTER (WHERE t.state = 'done'), count(t.id) FILTER (WHERE t.state = 'dropped')
FROM sprints s LEFT JOIN tasks t ON t.sprint_id = s.id WHERE s.id = $1 GROUP BY s.id`, sprintID).
		Scan(&s.SprintId, &number, &s.Name, &s.PhaseId, &lane, &s.Queued, &s.Claimed, &s.Review, &s.Blocked, &s.Done, &s.Dropped)
	if err != nil {
		return nil, err
	}
	s.Label, s.Lane = strconv.Itoa(number), linkv1.SprintLane(lane)
	return &s, nil
}

// The owner's actions on sprints, which WorkService calls in its keyed write.

var (
	errOwnerSprintUnknown = ownerError{code: codeNotFound, sentence: "The sprint was not found."}
	errOwnerNoMove        = ownerError{code: codeFailedPrecondition, sentence: "The sprint's workflow has no move from its phase to that phase."}
)

// ownerMoveSprint moves a sprint by any move of its workflow whose gate is met, and sends the lead
// the steps of the phase. With override, the owner moves past an unmet gate, and the sprint's
// output records it. Without override, an unmet gate is refused with the server's sentence.
func (b *Board) ownerMoveSprint(ctx context.Context, tx *store.Tx, sprintID, toPhaseID string, override bool) (string, error) {
	sprint, p, err := b.ownerSprint(ctx, tx, sprintID)
	if err != nil {
		return "", err
	}
	w, err := workflow.Kept(ctx, tx, sprint.Workflow)
	if err != nil {
		return "", err
	}
	facts, err := sprintFacts(ctx, tx, sprint, w, false)
	if err != nil {
		return "", err
	}
	met, sentence, found := ownerMove(w, sprint.PhaseID, toPhaseID, facts)
	switch {
	case !found:
		return "", errOwnerNoMove
	case !met && !override:
		return "", ownerError{code: codeFailedPrecondition, sentence: sentence}
	}
	if reason := completionHold(w, sprint.PhaseID, toPhaseID, facts); reason != "" {
		return "", ownerError{code: codeFailedPrecondition, sentence: reason}
	}
	if reason, err := evidenceHold(ctx, tx, w, sprint.ID, sprint.PhaseID, toPhaseID); err != nil {
		return "", err
	} else if reason != "" {
		return "", ownerError{code: codeFailedPrecondition, sentence: reason}
	}
	from, to := workflow.Phase(w, sprint.PhaseID), workflow.Phase(w, toPhaseID)
	heading := "The owner moved sprint " + sprint.label() + ", " + sprint.Name + ", from " + phaseName(from, sprint.PhaseID) +
		" to " + to.GetName() + "."
	out := output{byOwner: true}
	if !met {
		heading += " The owner moved past a gate that was not met: " + sentence
		out.text, out.overridden = "The owner moved past a gate that was not met: "+sentence, true
	}
	if err := b.moveSprint(ctx, tx, p, sprint, w, to, out, heading); err != nil {
		return "", err
	}
	return sprint.ID, nil
}

func phaseName(phase *webv1.WorkflowPhase, id string) string {
	if phase == nil {
		return id
	}
	return phase.GetName()
}

// ownerSprint reads a sprint and takes the lock of its project's machine.
func (b *Board) ownerSprint(ctx context.Context, tx *store.Tx, sprintID string) (sprintRow, project, error) {
	sprint, found, err := readSprint(ctx, tx, "", sprintID)
	if err != nil {
		return sprintRow{}, project{}, err
	}
	if !found {
		return sprintRow{}, project{}, errOwnerSprintUnknown
	}
	p, found, err := b.lockProject(ctx, tx, sprint.ProjectID, false)
	if err != nil {
		return sprintRow{}, project{}, err
	}
	if !found {
		return sprintRow{}, project{}, errOwnerSprintUnknown
	}
	// The sprint is read again under the lock.
	sprint, found, err = readSprint(ctx, tx, p.ID, sprintID)
	if err == nil && !found {
		err = errOwnerSprintUnknown
	}
	return sprint, p, err
}

// ownerRankSprint orders a sprint's card within its lane: before another card of the same lane
// and project, or last.
func (b *Board) ownerRankSprint(ctx context.Context, tx *store.Tx, sprintID string, beforeID *string) (string, error) {
	sprint, p, err := b.ownerSprint(ctx, tx, sprintID)
	if err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM sprints WHERE project_id = $1 AND lane = $2 ORDER BY rank, number`,
		p.ID, int32(sprint.Lane))
	if err != nil {
		return "", err
	}
	lane, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	order := make([]string, 0, len(lane))
	placed := false
	for _, id := range lane {
		if id == sprint.ID {
			continue
		}
		if beforeID != nil && id == *beforeID {
			order = append(order, sprint.ID)
			placed = true
		}
		order = append(order, id)
	}
	if beforeID != nil && !placed {
		return "", ownerError{code: codeFailedPrecondition, sentence: "The other sprint is not in the same lane of the same project."}
	}
	if !placed {
		order = append(order, sprint.ID)
	}
	for i, id := range order {
		tag, err := tx.Exec(ctx, "UPDATE sprints SET rank = $2 WHERE id = $1 AND rank <> $2", id, int64(i+1)*rankStep)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() > 0 {
			if err := recordSprint(tx, p, id); err != nil {
				return "", err
			}
		}
	}
	return sprint.ID, nil
}

// The records of WorkService.

const sprintSelect = `
SELECT s.id, s.project_id, s.number, s.name, s.goal, s.epic, s.priority, s.phase_id, s.lane, s.rank,
    s.depends_on, s.plan, s.plan_path, s.workflow_sha256, s.created_at, s.phase_entered_at, s.fix, s.fix_reason,
    s.statements, p.code, r.letters, coalesce(s.acceptance_result,''),
    count(t.id) FILTER (WHERE t.state = 'queued'), count(t.id) FILTER (WHERE t.state = 'claimed'),
    count(t.id) FILTER (WHERE t.state = 'review'), count(t.id) FILTER (WHERE t.state = 'blocked'),
    count(t.id) FILTER (WHERE t.state = 'done'), count(t.id) FILTER (WHERE t.state = 'dropped')
FROM sprints s JOIN projects p ON p.id = s.project_id AND NOT p.deleted
JOIN repositories r ON r.id = p.repository_id
LEFT JOIN tasks t ON t.sprint_id = s.id`

// listSprints reads the sprints that match a condition on s, with their outputs and next moves.
func listSprints(ctx context.Context, q querier, where string, args ...any) ([]*webv1.Sprint, error) {
	rows, err := q.Query(ctx, sprintSelect+" WHERE "+where+" GROUP BY s.id, p.code, r.letters ORDER BY s.lane, s.rank, s.number", args...)
	if err != nil {
		return nil, err
	}
	results := map[string]string{}
	imports := map[string]bool{}
	sprints, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Sprint, error) {
		var savedChecks string
		var s webv1.Sprint
		var counts webv1.TaskCounts
		var number, priority, lane int32
		var created, entered time.Time
		var statements []int32
		err := row.Scan(&s.Id, &s.ProjectId, &number, &s.Name, &s.Goal, &s.Epic, &priority, &s.PhaseId, &lane, &s.Rank,
			&s.DependsOnSprintIds, &s.Plan, &s.PlanPath, &s.WorkflowSha256, &created, &entered, &s.Fix, &s.FixReason,
			&statements, &s.ProjectCode, &s.RepositoryLetters, &savedChecks, &counts.Queued, &counts.Claimed, &counts.Review, &counts.Blocked, &counts.Done, &counts.Dropped)
		results[s.Id] = savedChecks
		s.Number, s.Label = uint32(number), strconv.Itoa(int(number))
		s.Priority, s.Lane = webv1.SprintPriority(priority), webv1.SprintLane(lane)
		s.TaskCounts, s.CreatedAt, s.PhaseEnteredAt = &counts, timestamppb.New(created), timestamppb.New(entered)
		for _, number := range statements {
			s.Statements = append(s.Statements, uint32(number))
		}
		return &s, err
	})
	if err != nil || len(sprints) == 0 {
		return sprints, err
	}
	if err := fillSprintTeams(ctx, q, sprints); err != nil {
		return nil, err
	}
	ids := make([]string, len(sprints))
	byID := make(map[string]*webv1.Sprint, len(sprints))
	for i, s := range sprints {
		ids[i], byID[s.Id] = s.Id, s
	}
	holds, err := reviewHolds(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	kept := map[string]*webv1.Workflow{}
	for _, s := range sprints {
		key := string(s.WorkflowSha256)
		w, ok := kept[key]
		if !ok {
			if w, err = workflow.Kept(ctx, q, s.WorkflowSha256); err != nil && !errors.Is(err, workflow.ErrNoCopy) {
				return nil, err
			}
			kept[key] = w
		}
		imports[s.Id] = w != nil && workflow.Phase(w, "import") != nil
		counts := s.GetTaskCounts()
		s.NextMoves = nextMoves(w, s.PhaseId, workflow.Facts{
			OpenTasks:     int(counts.GetQueued() + counts.GetClaimed() + counts.GetReview() + counts.GetBlocked()),
			TasksInReview: int(counts.GetReview()),
			Fix:           s.GetFix(),
			// The lead states it with the move, so a fix sprint shows the move as open.
			UsersCannotSee:       true,
			ProductReviewMissing: holds[s.Id].needsReview(w),
			ProductReviewStale:   holds[s.Id].stale,
			PlanReviewOpen:       holds[s.Id].planOpen,
			ProductReviewOpen:    holds[s.Id].productOpen,
			StuckWaiting:         holds[s.Id].stuck,
		})
		if s.GetLane() != webv1.SprintLane_SPRINT_LANE_DONE {
			for _, move := range s.NextMoves {
				if !move.Met {
					continue
				}
				reason, err := evidenceHold(ctx, q, w, s.Id, s.PhaseId, move.GetToPhaseId())
				if err != nil {
					return nil, err
				}
				if reason != "" {
					move.Met, move.Sentence = false, reason
				}
			}
		}
	}
	rows, err = q.Query(ctx, `
SELECT sprint_id, phase_id, text, url, at, by_owner, gate_overridden FROM sprint_outputs WHERE sprint_id = ANY($1)
ORDER BY sprint_id, number`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sprintID string
		var output webv1.PhaseOutput
		var at time.Time
		if err := rows.Scan(&sprintID, &output.PhaseId, &output.Text, &output.Url, &at, &output.ByOwner, &output.GateOverridden); err != nil {
			return nil, err
		}
		output.At = timestamppb.New(at)
		byID[sprintID].Outputs = append(byID[sprintID].Outputs, &output)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sprints, sprintChecks(ctx, q, sprints, results, imports)
}

// finalMove reports whether a move closes the review of a sprint or completes it.
func finalMove(w *webv1.Workflow, from, to string) bool {
	return workflow.Phase(w, to).GetLane() == webv1.SprintLane_SPRINT_LANE_DONE ||
		slices.ContainsFunc(workflow.Moves(w, from, to), func(move *webv1.WorkflowMove) bool {
			return move.GetGate() == workflow.GateReviewClosed
		})
}

// The completion checks apply to the owner's moves too, even when the
// workflow permits overriding an earlier scheduling gate.
func completionHold(w *webv1.Workflow, from, to string, facts workflow.Facts) string {
	if finalMove(w, from, to) {
		if met, sentence := workflow.Evaluate(workflow.GateReviewClosed, facts); !met {
			return sentence
		}
	}
	return ""
}

func nextMoves(w *webv1.Workflow, phaseID string, facts workflow.Facts) []*webv1.GateState {
	var moves []*webv1.GateState
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() == phaseID {
			met, sentence := workflow.Evaluate(move.GetGate(), facts)
			if reason := completionHold(w, phaseID, move.GetToPhaseId(), facts); met && reason != "" {
				met, sentence = false, reason
			}
			moves = append(moves, &webv1.GateState{
				ToPhaseId: move.GetToPhaseId(), By: move.GetBy(), Gate: move.GetGate(), Met: met, Sentence: sentence,
			})
		}
	}
	return moves
}

// loadSprint reads one sprint for a watch.
func loadSprint(ctx context.Context, q querier, id string) (*webv1.Sprint, bool, error) {
	sprints, err := listSprints(ctx, q, "s.id = $1", id)
	if err != nil || len(sprints) == 0 {
		return nil, false, err
	}
	return sprints[0], true, nil
}

// ProjectValues reads a project's own values of its workflow settings: a review by agents, the
// rounds of a full review, the points of the stuck rule and a lead's cap. Nil fields keep the
// file's values. The Projects part implements it, and the app installs it.
type ProjectValues func(ctx context.Context, tx *store.Tx, projectID string) (*webv1.ProjectSettings, error)

// projectValues holds the reader of each Board, beside the Board type of the part's shared file.
var projectValues sync.Map

// SetProjectValues installs the reader of a project's own values of its workflow settings. Call
// it once, before the server serves. Without it every sprint keeps the workflow file as it is.
// Stage 2, part 9, sprint B.
func (b *Board) SetProjectValues(read ProjectValues) { projectValues.Store(b, read) }

// withProjectValues returns the effective workflow with the project's own values of its settings.
// A sprint keeps that copy, so a change of the settings reaches only the sprints that are planned
// after it. A project without values keeps the file. Stage 2, part 9, sprint B.
func (b *Board) withProjectValues(ctx context.Context, tx *store.Tx, projectID string, effective workflow.Effective) (workflow.Effective, error) {
	read, ok := projectValues.Load(b)
	if !ok {
		return effective, nil
	}
	values, err := read.(ProjectValues)(ctx, tx, projectID)
	if err != nil {
		return workflow.Effective{}, err
	}
	if values.AgentReview == nil && values.FullRounds == nil && values.StuckPoints == nil {
		return effective, nil
	}
	copied := proto.CloneOf(effective.Workflow)
	if copied.Settings == nil {
		copied.Settings = &webv1.WorkflowSettings{}
	}
	if values.AgentReview != nil {
		copied.Settings.AgentReview = values.GetAgentReview()
	}
	if values.FullRounds != nil {
		copied.Settings.FullRounds = values.GetFullRounds()
	}
	if values.StuckPoints != nil {
		copied.Settings.StuckPoints = values.GetStuckPoints()
	}
	body, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(copied)
	if err != nil {
		return workflow.Effective{}, err
	}
	parsed, err := workflow.Parse(body)
	if err != nil {
		return workflow.Effective{}, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
			"The project's settings do not fit its workflow: "+err.Error())
	}
	effective.Workflow, effective.Body, effective.SHA256 = parsed, body, sha256.Sum256(body)
	return effective, nil
}
