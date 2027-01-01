package board

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The topics of the change feed for the stage of a project.
const (
	// topicProjectStages is scoped by the project.
	topicProjectStages = "project_stages"
	// topicEveryProjectStage has the empty scope, for the watch of every project's stage.
	topicEveryProjectStage = "every_project_stage"
)

// stageRow is a project's phase as the Board's rules read it.
type stageRow struct {
	ProjectID string
	PhaseID   string
	Workflow  []byte
	// Agreed is true while the owner's agreement of the end result holds.
	Agreed bool
	// A nil screen decision means the lead has yet to answer.
	ScreensChange                   *bool
	ScreenChangeAfterMockupRevision *int64
}

func (s stageRow) facts() workflow.Facts { return workflow.Facts{EndResultAgreed: s.Agreed} }

func readStage(ctx context.Context, q querier, projectID string) (stageRow, bool, error) {
	s := stageRow{ProjectID: projectID}
	err := q.QueryRow(ctx, `
SELECT phase_id, workflow_sha256, end_result_agreed, screens_change, screen_change_after_mockup_revision
FROM project_stages WHERE project_id = $1`, projectID).
		Scan(&s.PhaseID, &s.Workflow, &s.Agreed, &s.ScreensChange, &s.ScreenChangeAfterMockupRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

// BeginProject starts the run of a new project's workflow, gives the project's lead the workflow's
// first place, and puts the project into its first phase or step. It returns the message with the
// instructions of that phase or step.
func (b *Board) BeginProject(ctx context.Context, tx *store.Tx, projectID, leadID, workflowID string) (*webv1.PhaseSteps, error) {
	if err := b.workflows.OpenRun(ctx, tx, projectID, workflowID); err != nil {
		return nil, err
	}
	_, step, err := b.workflows.AssignFirst(ctx, tx, projectID, leadID)
	if err != nil {
		return nil, err
	}
	steps, err := b.EnterFirstPhase(ctx, tx, projectID)
	if err != nil || steps != nil {
		return steps, err
	}
	return step, nil
}

// restartStage puts a project whose owner chose another workflow into that workflow's first phase.
// An unfinished sprint keeps the workflow that planned it, so the choice waits for its end.
func (b *Board) restartStage(ctx context.Context, tx *store.Tx, projectID string) error {
	var unfinished bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM sprints WHERE project_id = $1 AND lane <> $2)", projectID, int32(webv1.SprintLane_SPRINT_LANE_DONE)).Scan(&unfinished); err != nil {
		return err
	}
	if unfinished {
		return publicError(codeFailedPrecondition, "The project has an unfinished sprint. Finish it before you choose another workflow.")
	}
	if _, err := tx.Exec(ctx, "DELETE FROM project_stages WHERE project_id = $1", projectID); err != nil {
		return err
	}
	if _, err := b.EnterFirstPhase(ctx, tx, projectID); err != nil {
		return err
	}
	return recordStage(tx, projectID)
}

// EnterFirstPhase puts a new project into the first project phase of its effective workflow and
// keeps a copy of that workflow. It returns the message with the steps of that phase, which a move
// into a phase sends too, so that the project's lead hears it after its goal in its first turn, with
// the phase's name. A workflow without a phase of the project leaves the project without a stage,
// and the steps are nil. It runs in the write that creates the project, after the project's row and before its
// lead. It records no change of the feed: FirstStartQueued does, after the lead's start passed
// every step that can refuse it, so a refused start publishes nothing.
func (b *Board) EnterFirstPhase(ctx context.Context, tx *store.Tx, projectID string) (*webv1.PhaseSteps, error) {
	p, found, err := readProject(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the new project was not found")
	}
	first, steps, err := b.insertFirstPhase(ctx, tx, p, "The project entered ")
	if err != nil || first == nil {
		return nil, err
	}
	if p.Import {
		steps = importPathBrief + steps
		if err := seedImport(ctx, tx, p.ID); err != nil {
			return nil, err
		}
	}
	return &webv1.PhaseSteps{PhaseName: phaseName(first, first.GetId()), Text: steps}, nil
}

// insertFirstPhase stores a project's stage in the first project phase of its effective workflow
// and returns that phase with the message of its steps under the heading's start and the phase's
// name. It returns no phase when the workflow has none of the project.
func (b *Board) insertFirstPhase(ctx context.Context, tx *store.Tx, p project, heading string) (*webv1.WorkflowPhase, string, error) {
	effective, err := b.workflows.ForProject(ctx, tx, p.ID)
	if err != nil {
		return nil, "", err
	}
	first := workflow.FirstPhase(effective.Workflow, webv1.PhaseScope_PHASE_SCOPE_PROJECT)
	if first == nil {
		return nil, "", nil
	}
	sum, err := workflow.Keep(ctx, tx, effective)
	if err != nil {
		return nil, "", err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256) VALUES ($1, $2, $3, $4)`,
		p.ID, p.RepositoryID, first.GetId(), sum); err != nil {
		return nil, "", err
	}
	return first, workflow.StepsMessage(effective.Workflow, first.GetId(), heading+first.GetName()+"."), nil
}

// FirstStartQueued runs in the write that creates a project, after its lead's first start was
// queued and bound. It records the change of the project's stage for both watches of stages, and
// the phase in which the start's opening turn counts, so the usage of that turn is booked to the
// phase whose steps the lead read, also when the project moves before the start reports. A project
// without a stage records nothing.
func (b *Board) FirstStartQueued(ctx context.Context, tx *store.Tx, projectID, agentID, startID string, turn int64) error {
	stage, found, err := readStage(ctx, tx, projectID)
	if err != nil || !found {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO opening_stages (start_id, agent_id, turn, phase_id) VALUES ($1, $2, $3, $4)`,
		startID, agentID, turn, stage.PhaseID); err != nil {
		return err
	}
	return recordStage(tx, projectID)
}

// EndProject ends the runs of a project that the owner deletes.
func (b *Board) EndProject(ctx context.Context, tx *store.Tx, projectID string) error {
	return b.workflows.EndProject(ctx, tx, projectID)
}

// CancelWaiting ends every start of a project that waits for a place, because the owner archives it.
func (b *Board) CancelWaiting(ctx context.Context, tx *store.Tx, projectID string) error {
	return b.workflows.CancelWaiting(ctx, tx, projectID)
}

// FirstStartWaits runs in the write that creates a project on a full machine. Its lead keeps the first
// place of the run, and the start waits in the run's queue.
func (b *Board) FirstStartWaits(ctx context.Context, tx *store.Tx, projectID, agentID, machineID string, start []byte, reason string) error {
	if err := b.workflows.EnqueueFirst(ctx, tx, projectID, agentID, machineID, start, reason); err != nil {
		return err
	}
	if _, found, err := readStage(ctx, tx, projectID); err != nil || !found {
		return err
	}
	return recordStage(tx, projectID)
}

// stageOrLateEntry returns a project's stage. A project has its stage from the write that created
// it, unless its workflow then had no phase of the project. This is the one case of a late entry:
// when such a project's workflow has a project phase now, because its file changed, the project
// enters that workflow's first project phase at its next Board write or owner's action, and its
// lead hears the phase's steps, which it never heard. It returns found false while the workflow
// still has no project phase. The write holds the lock of the project's machine.
func (b *Board) stageOrLateEntry(ctx context.Context, tx *store.Tx, p project) (stageRow, bool, error) {
	s, found, err := readStage(ctx, tx, p.ID)
	if err != nil || found {
		return s, found, err
	}
	first, steps, err := b.insertFirstPhase(ctx, tx, p, "The project entered ")
	if err != nil || first == nil {
		return s, false, err
	}
	if err := recordStage(tx, p.ID); err != nil {
		return s, false, err
	}
	if err := b.tellProjectLead(ctx, tx, p, steps); err != nil {
		return s, false, err
	}
	return readStage(ctx, tx, p.ID)
}

// OpeningSteps returns the message with the steps of the phase that the agent's project is in now,
// from the project's kept workflow, with the phase's name, when the agent is the lead of the project
// and the project has a stage. A lead that opens a fresh session hears it after its goal in its first
// input. It is nil for any other agent and for a project without a stage.
func (b *Board) OpeningSteps(ctx context.Context, tx *store.Tx, agentID string) (*webv1.PhaseSteps, error) {
	var stage stageRow
	var importing bool
	var goal string
	err := tx.QueryRow(ctx, `
SELECT s.phase_id, s.workflow_sha256, p.id, p.import_request_id IS NOT NULL, p.goal
FROM projects p JOIN project_stages s ON s.project_id = p.id
WHERE p.lead_agent_id = $1`, agentID).Scan(&stage.PhaseID, &stage.Workflow, &stage.ProjectID, &importing, &goal)
	if errors.Is(err, pgx.ErrNoRows) {
		return workflow.OpeningStep(ctx, tx, agentID)
	}
	if err != nil {
		return nil, err
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return nil, err
	}
	name := phaseName(workflow.Phase(w, stage.PhaseID), stage.PhaseID)
	text := workflow.StepsMessage(w, stage.PhaseID, "The project is in "+name+".")
	if importing {
		current, err := importOpening(ctx, tx, stage, goal)
		if err != nil {
			return nil, err
		}
		text = current + "\n" + text
	}
	return &webv1.PhaseSteps{PhaseName: name, Text: text}, nil
}

// recordStage records a change of a project's stage for both watches of stages.
func recordStage(tx *store.Tx, projectID string) error {
	if err := tx.RecordOnce(store.ChangeRef{Topic: topicProjectStages, Scope: projectID, Key: projectID, Change: store.Saved}); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topicEveryProjectStage, Key: projectID, Change: store.Saved})
}

// leadMove returns the lead's move between two phases, or the refusal "move by owner" or "move
// unknown". The subject names the record that moves, such as "sprint" or "project".
func leadMove(w *webv1.Workflow, from, to, subject string) (*webv1.WorkflowMove, error) {
	var byLead *webv1.WorkflowMove
	byOwner := false
	for _, move := range workflow.Moves(w, from, to) {
		switch move.GetBy() {
		case webv1.MoveActor_MOVE_ACTOR_LEAD:
			byLead = move
		case webv1.MoveActor_MOVE_ACTOR_OWNER:
			byOwner = true
		}
	}
	switch {
	case byLead == nil && byOwner:
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_BY_OWNER, "Only the owner makes this move.")
	case byLead == nil:
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_UNKNOWN,
			"The "+subject+"'s workflow has no move from its phase to that phase.")
	}
	return byLead, nil
}

// checkLeadGate returns the refusal "gate not met" with the server's sentence when the lead's move
// has a gate that is not met.
func checkLeadGate(move *webv1.WorkflowMove, facts workflow.Facts) error {
	if met, sentence := workflow.Evaluate(move.GetGate(), facts); !met {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, sentence)
	}
	return nil
}

// ownerMove checks the owner's move between two phases. The owner makes any move of the
// workflow, by its own move or by the lead's. The move is allowed when one of them has its gate
// met. Otherwise it returns the sentence of the unmet gate, of the owner's own move first, and
// found true. It returns found false when the workflow has no such move.
func ownerMove(w *webv1.Workflow, from, to string, facts workflow.Facts) (met bool, sentence string, found bool) {
	moves := workflow.Moves(w, from, to)
	for _, move := range moves {
		found = true
		ok, said := workflow.Evaluate(move.GetGate(), facts)
		if ok {
			return true, "", true
		}
		if sentence == "" || move.GetBy() == webv1.MoveActor_MOVE_ACTOR_OWNER {
			sentence = said
		}
	}
	return false, sentence, found
}

// output is what a move of a sprint or a project records.
type output struct {
	reviewPending bool
	actor         string
	localMerged   bool
	githubQueued  bool
	githubBlocked bool
	githubProblem string
	text          string
	url           *string
	byOwner       bool
	overridden    bool
	reviewed      bool
	confirmed     bool
}

// checkOutput returns a refusal when an agent's output of a move breaks its rule.
func checkOutput(text string, link *string, limit int) error {
	if !validText(text, limit) {
		if limit == maxInventoryBytes {
			return invalid("The import inventory allows 8,192 bytes. Use #1,#2 for screen positions or * for all screens on a Screen path: line.")
		}
		return invalid("A move's output must be text of at most 4,096 bytes.")
	}
	if link != nil && !validOutputURL(*link) {
		return invalid("A move's link must be an https link of at most 2,048 bytes.")
	}
	return nil
}

// MoveProject is the project lead's tool move_project. The project lead moves the project between
// the project's phases by the moves that the project's workflow gives the lead, when their gates
// are met. The lead then receives the steps of the phase that the project entered.
func (b *Board) MoveProject(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.MoveProjectRequest) (*linkv1.MoveProjectResult, error) {
	caller, p, err := b.callerLead(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if caller.ID != p.LeadID {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, "Only the project lead moves the project.")
	}
	if err := checkOutput(req.GetOutput(), req.OutputUrl, maxOutputBytes); err != nil {
		return nil, err
	}
	stage, found, err := b.stageOrLateEntry(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_UNKNOWN, "The project's workflow has no phases of the project.")
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return nil, err
	}
	move, err := leadMove(w, stage.PhaseID, req.GetToPhaseId(), "project")
	if err != nil {
		return nil, err
	}
	if err := checkLeadGate(move, stage.facts()); err != nil {
		return nil, err
	}
	to := workflow.Phase(w, move.GetToPhaseId())
	heading := "The project entered " + to.GetName() + "."
	if err := b.moveProject(ctx, tx, p, stage, w, to, output{actor: caller.ID, text: req.GetOutput(), url: req.OutputUrl}, heading); err != nil {
		return nil, err
	}
	if p.Import && to.GetId() == "delivery" {
		// A pending candidate review leaves the project in its current phase.
		current, found, err := readStage(ctx, tx, p.ID)
		if err != nil || !found {
			return nil, err
		}
		return &linkv1.MoveProjectResult{PhaseId: current.PhaseID}, nil
	}
	return &linkv1.MoveProjectResult{PhaseId: to.GetId()}, nil
}

// moveProject puts a project into a phase, records the move's output when it carries one, and
// sends the project lead the steps of the phase. The write holds the lock of the project's
// machine.
func (b *Board) moveProject(ctx context.Context, tx *store.Tx, p project, stage stageRow, w *webv1.Workflow,
	to *webv1.WorkflowPhase, out output, heading string,
) error {
	var problem string // Why the delivery of an import was refused.
	if !p.Import && to.GetLane() == webv1.SprintLane_SPRINT_LANE_DONE {
		reason, err := projectCompletionHold(ctx, tx, stage)
		if err != nil {
			return err
		}
		if reason != "" {
			if out.byOwner {
				return ownerError{code: codeFailedPrecondition, sentence: reason}
			}
			return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, reason)
		}
	}
	if p.Import && (to.GetId() == "delivery" || to.GetId() == "publishing" || to.GetId() == "handover") {
		if !stage.Agreed {
			return invalid("Agree the import requirements before handover.")
		}
		if step, err := pendingImportStep(ctx, tx, p.ID); err != nil {
			return err
		} else if step != "" {
			return invalid(step)
		}
		var pending bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE project_id=$1 AND state NOT IN ('done','dropped'))`, p.ID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return invalid("Finish the remaining open import tasks before handover.")
		}
		if workflow.Phase(w, "delivery") != nil {
			if err := b.checkDelivery(ctx, tx, p, stage, to.GetId(), &out); err != nil {
				return err
			}
			if out.reviewPending {
				return nil
			}
			if out.githubQueued {
				to = workflow.Phase(w, "publishing")
				if to == nil {
					return invalid("This workflow has no publishing phase.")
				}
				heading = "Studio queued the verified import for GitHub. Wait for merge confirmation. Do not push or ask for another approval."
			} else if out.githubBlocked {
				heading = "The import is verified locally. Check the GitHub account and base branch before retrying delivery."
				problem = "Studio could not queue a pull request. The verified import is still on its branch."
				if out.githubProblem != "" {
					problem = out.githubProblem
					heading = "The import is verified locally. Studio did not queue a pull request. " + out.githubProblem
				}
			} else if out.localMerged {
				to = workflow.Phase(w, "handover")
				heading = "Studio verified the import and fast-forwarded the selected local base."
			} else if to.GetId() == "delivery" {
				local, err := localImport(ctx, tx, p.ID)
				if err != nil {
					return err
				}
				if local {
					problem = "The local merge could not finish. The verified import is still on its branch."
					heading = "The setup is verified on its branch. The local merge could not finish. Do not retry in a loop or claim the base was updated. The owner can retry in Deliverables."
				}
			}
			// Delivery verifies the assets. The lead ends the session with finish_import.
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_stages SET phase_id = $2, phase_entered_at = transaction_timestamp(), delivery_problem = $3 WHERE project_id = $1`,
		p.ID, to.GetId(), problem); err != nil {
		return err
	}
	if p.Import {
		// The bell reads the owner's next step from the project.
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: p.ID, Change: store.Saved}); err != nil {
			return err
		}
	}
	if out.text != "" || out.url != nil || out.overridden {
		if _, err := tx.Exec(ctx, `
INSERT INTO project_outputs (project_id, number, phase_id, text, url, by_owner, gate_overridden)
SELECT $1, coalesce(max(number), 0) + 1, $2, $3, $4, $5, $6 FROM project_outputs WHERE project_id = $1`,
			p.ID, stage.PhaseID, out.text, out.url, out.byOwner, out.overridden); err != nil {
			return err
		}
	}
	if err := recordStage(tx, p.ID); err != nil {
		return err
	}
	return b.tellProjectLead(ctx, tx, p, workflow.StepsMessage(w, to.GetId(), heading))
}

// ownerMoveProject moves a project by any move of its workflow whose gate is met, and sends the
// lead the steps of the phase. MoveProject has no override of a gate, so an unmet gate is refused.
func (b *Board) ownerMoveProject(ctx context.Context, tx *store.Tx, projectID, toPhaseID string) (string, error) {
	notFound := ownerError{code: codeNotFound, sentence: "The project was not found."}
	if !validID(projectID) {
		return "", notFound
	}
	p, found, err := b.lockProject(ctx, tx, projectID, false)
	if err != nil {
		return "", err
	}
	if !found {
		return "", notFound
	}
	if err := checkImportActive(ctx, tx, p); err != nil {
		return "", err
	}
	stage, found, err := b.stageOrLateEntry(ctx, tx, p)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{code: codeFailedPrecondition, sentence: "The project's workflow has no phases of the project."}
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return "", err
	}
	met, sentence, found := ownerMove(w, stage.PhaseID, toPhaseID, stage.facts())
	if !found && p.Import && stage.PhaseID == "delivery" && toPhaseID == "handover" && workflow.Phase(w, "handover") != nil {
		// A local destination retries its exact merge. A branch-only
		// destination can keep the verified tip. GitHub must confirm its merge.
		var github bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_github_delivery WHERE project_id=$1)", p.ID).Scan(&github); err != nil {
			return "", err
		}
		met, found = !github, !github
	}
	switch {
	case !found:
		return "", ownerError{code: codeFailedPrecondition, sentence: "The project's workflow has no move from its phase to that phase."}
	case !met:
		return "", ownerError{code: codeFailedPrecondition, sentence: sentence}
	}
	from, to := workflow.Phase(w, stage.PhaseID), workflow.Phase(w, toPhaseID)
	heading := "The owner moved the project from " + phaseName(from, stage.PhaseID) + " to " + to.GetName() + "."
	if err := b.moveProject(ctx, tx, p, stage, w, to, output{byOwner: true}, heading); err != nil {
		return "", err
	}
	return p.ID, nil
}

// loadStage reads a project's stage with its outputs and its end result.
func loadStage(ctx context.Context, q querier, projectID string) (*webv1.ProjectStage, bool, error) {
	stage := &webv1.ProjectStage{Id: projectID}
	var entered time.Time
	err := q.QueryRow(ctx, `
SELECT s.phase_id, s.phase_entered_at FROM project_stages s
JOIN projects p ON p.id = s.project_id AND NOT p.deleted WHERE s.project_id = $1`, projectID).
		Scan(&stage.PhaseId, &entered)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	stage.PhaseEnteredAt = timestamppb.New(entered)
	rows, err := q.Query(ctx, `
SELECT phase_id, text, url, at, by_owner, gate_overridden FROM project_outputs WHERE project_id = $1 ORDER BY number`, projectID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var out webv1.PhaseOutput
		var at time.Time
		if err := rows.Scan(&out.PhaseId, &out.Text, &out.Url, &at, &out.ByOwner, &out.GateOverridden); err != nil {
			return nil, false, err
		}
		out.At = timestamppb.New(at)
		stage.Outputs = append(stage.Outputs, &out)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	if stage.EndResult, err = loadEndResult(ctx, q, projectID); err != nil {
		return nil, false, err
	}
	return stage, true, nil
}

// listStages reads the stage of one project, or of every project when the identifier is empty.
func listStages(ctx context.Context, q querier, projectID string) ([]*webv1.ProjectStage, error) {
	rows, err := q.Query(ctx, `
SELECT s.project_id FROM project_stages s JOIN projects p ON p.id = s.project_id AND NOT p.deleted
WHERE $1 = '' OR s.project_id = $1 ORDER BY s.project_id`, projectID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	stages := make([]*webv1.ProjectStage, 0, len(ids))
	for _, id := range ids {
		stage, found, err := loadStage(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if found {
			stages = append(stages, stage)
		}
	}
	return stages, nil
}

// WatchProjectStages sends the phase and end result of one project, or of every project, then
// each change. A project has its stage from the write that created it.
func (s *Service) WatchProjectStages(ctx context.Context, req *connect.Request[webv1.WatchProjectStagesRequest], stream *connect.ServerStream[webv1.WatchProjectStagesResponse]) error {
	projectID := req.Msg.GetProjectId()
	source := watch.Source[*webv1.ProjectStage]{
		Topic: topicEveryProjectStage,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.ProjectStage, error) {
			return listStages(ctx, tx, projectID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.ProjectStage, bool, error) {
			return loadStage(ctx, tx, id)
		},
	}
	if req.Msg.ProjectId != nil {
		if !validID(projectID) {
			return errInvalidID
		}
		source.Topic, source.Scope = topicProjectStages, projectID
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.ProjectStage]) error {
		response := &webv1.WatchProjectStagesResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchProjectStagesResponse_All{All: &webv1.ProjectStageList{Stages: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchProjectStagesResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchProjectStagesResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// MoveProject moves a project between the project's phases by a move of its workflow.
func (s *Service) MoveProject(ctx context.Context, req *connect.Request[webv1.MoveProjectRequest]) (*connect.Response[webv1.MoveProjectResponse], error) {
	if !validID(req.Msg.GetProjectId()) {
		return nil, errInvalidID
	}
	if to := req.Msg.GetToPhaseId(); to == "" || len(to) > workflow.MaxIDBytes {
		return nil, publicError(connect.CodeInvalidArgument, "The phase is not valid.")
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceMoveProjectProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerMoveProject(ctx, tx, req.Msg.GetProjectId(), req.Msg.GetToPhaseId())
		})
	if err != nil {
		return nil, err
	}
	stage, err := readRecord(ctx, s, id, loadStage)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.MoveProjectResponse{Stage: stage}), nil
}
