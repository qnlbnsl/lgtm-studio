// Package reviews holds the Reviews part of stage 1, part 3, sprint C: the review series of a
// sprint, their rounds, the findings of each round's review tasks, the merge of repeated findings,
// the points of each statement, the stuck rule, the rules of rounds, and the owner's decisions and
// approvals.
//
// A series is the plan review or the product review of one sprint. The lead opens each round with
// start_review_round and closes it with close_review_round. The reviewers of a round are review
// tasks of the round's sprint, which the lead adds and starts as in sprint B, and which finish with
// findings. The tables live in the Board's migration 0007, so the Board reads them for the gate
// review_closed. The tools run inside Link's write, which holds the lock of the machine; the
// owner's calls take that lock through the Board.
package reviews

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// topicReviews is the topic of the change feed for the review series of a project. Its scope is
// the project, and its key the series.
const topicReviews = "reviews"

// The limits of the fields, as the contract states them.
const (
	maxIDBytes          = 128
	maxFindings         = 48
	maxStatementBytes   = 16
	maxFindingTextBytes = 384
	maxScopeChangeBytes = 1024
	maxNoteBytes        = 1024
	maxNewTextBytes     = 2048
)

// The points of each severity.
const (
	pointsMinor   = 1
	pointsMajor   = 3
	pointsBlocker = 9
)

// The stored values of the contract's enums.
const (
	kindPlan    = int32(linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN)
	kindProduct = int32(linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT)

	stateOpen     = int32(linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_OPEN)
	stateClean    = int32(linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN)
	stateStuck    = int32(linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK)
	stateWaiting  = int32(linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL)
	stateAccepted = int32(linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_ACCEPTED)

	modeFull         = int32(linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL)
	modeBlockers     = int32(linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_AND_MAJORS)
	modePlanBlockers = int32(linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY)
	severityMinor    = int32(linkv1.FindingSeverity_FINDING_SEVERITY_MINOR)
	severityMajor    = int32(linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR)
	severityBlockr   = int32(linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER)
)

// statementForm is a statement that a finding names: E, P or O and a number from 1.
var statementForm = regexp.MustCompile(`^[EPO][1-9][0-9]{0,5}$`)

// Reviews is the Reviews part.
type Reviews struct {
	OnReviewFinished func(context.Context, *store.Tx, string, string, int) error
	db               *store.Store
	work             *board.Board
	// roundClosed and roundLimit are the hooks of the Usage part. They are set before the server
	// serves, and nil leaves usage out.
	roundClosed func(ctx context.Context, tx *store.Tx, seriesID string) error
	roundLimit  func(ctx context.Context, tx *store.Tx, repositoryID string, kind linkv1.ReviewSeriesKind) (uint32, bool, error)
}

// SetRoundClosed sets the call that records a closed round's usage, in the write that closed the
// round. An error of the call fails the close.
func (r *Reviews) SetRoundClosed(closed func(ctx context.Context, tx *store.Tx, seriesID string) error) {
	r.roundClosed = closed
}

// SetRoundLimit sets the call that reads the usage guardrail of a repository's review step: the
// automated rounds that it allows, and whether a rule holds.
func (r *Reviews) SetRoundLimit(limit func(ctx context.Context, tx *store.Tx, repositoryID string, kind linkv1.ReviewSeriesKind) (uint32, bool, error)) {
	r.roundLimit = limit
}

// New returns the Reviews part over the store and the Board part, whose records it reads and
// through which it takes the lock of a project's machine and tells a sprint's lead.
func New(db *store.Store, work *board.Board) *Reviews {
	r := &Reviews{db: db, work: work}
	if work != nil {
		work.SetImportRounds(r)
	}
	return r
}

func refuse(kind linkv1.ToolRefusalKind, sentence string) error {
	return &board.Refusal{Kind: kind, Sentence: sentence}
}

func invalid(sentence string) error {
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, sentence)
}

var (
	errNotLead       = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD, "Only a lead can use this tool.")
	errSprintUnknown = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SPRINT_UNKNOWN, "No sprint of this project has that identifier.")
	errSeriesUnknown = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SERIES_UNKNOWN, "No review series of this project has that identifier.")
	errStuck         = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STATEMENT_STUCK,
		"A stuck statement of this review waits for the owner, so no round opens until the owner decides it.")
	errPlanReviewOff = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PLAN_REVIEW_OFF, "The sprint's workflow has plan review off.")
)

// series is a stored review series.
type series struct {
	ID        string
	ProjectID string
	SprintID  string
	Kind      int32
	State     int32
}

const seriesColumns = "id, project_id, sprint_id, kind, state"

func scanSeries(row pgx.Row) (series, bool, error) {
	var s series
	err := row.Scan(&s.ID, &s.ProjectID, &s.SprintID, &s.Kind, &s.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

func readSeries(ctx context.Context, q board.Querier, id string) (series, bool, error) {
	return scanSeries(q.QueryRow(ctx, "SELECT "+seriesColumns+" FROM review_series WHERE id = $1", id))
}

// kindWords names a series in a sentence, such as "the plan review of sprint 3".
func kindWords(ctx context.Context, q board.Querier, s series) (string, error) {
	var number int
	if err := q.QueryRow(ctx, "SELECT number FROM sprints WHERE id = $1", s.SprintID).Scan(&number); err != nil {
		return "", err
	}
	kind := "plan review"
	if s.Kind == kindProduct {
		kind = "product review"
	}
	return "the " + kind + " of sprint " + strconv.Itoa(number), nil
}

// lastRound returns the number of a series' newest round, 0 without one, and whether it is open.
func lastRound(ctx context.Context, q board.Querier, seriesID string) (int, bool, error) {
	var number int
	var open bool
	err := q.QueryRow(ctx, `
SELECT number, closed_at IS NULL FROM review_rounds WHERE series_id = $1 ORDER BY number DESC LIMIT 1`, seriesID).
		Scan(&number, &open)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return number, open, err
}

// needsFollowup checks the last round's counted findings. Deciding a stuck
// statement restarts its count but leaves the finding for verification.
func needsFollowup(ctx context.Context, q board.Querier, s series, round int) (bool, error) {
	minimum := severityMajor
	if s.Kind == kindPlan {
		minimum = severityBlockr
	}
	var open bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM review_findings f
    WHERE f.series_id = $1 AND f.round = $2 AND f.repeats_finding_id IS NULL AND f.settled >= $3)
 OR EXISTS (
    SELECT 1 FROM tasks t WHERE t.series_id=$1 AND t.round=$2
      AND (t.state<>'done' OR t.verdict IS DISTINCT FROM 1 OR t.completed_by_agent_id IS NULL))`,
		s.ID, round, minimum).Scan(&open)
	if err != nil || open || s.Kind != kindProduct {
		return open, err
	}
	// If work changed during the review, close this attempt and allow a
	// fresh round. A stale pass never moves the series to clean.
	var candidate []byte
	if err := q.QueryRow(ctx, "SELECT candidate_sha256 FROM review_rounds WHERE series_id=$1 AND number=$2", s.ID, round).Scan(&candidate); err != nil {
		return false, err
	}
	current, err := board.ProductCandidate(ctx, q, s.SprintID)
	return !bytes.Equal(current, candidate), err
}

// approved reports whether the owner approved a round of a series.
func approved(ctx context.Context, q board.Querier, seriesID string, round int) (bool, error) {
	var found bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM review_approvals WHERE series_id = $1 AND round = $2)",
		seriesID, round).Scan(&found)
	return found, err
}

// stateAfter returns the series state once no stuck statement waits for a decision.
func stateAfter(ctx context.Context, q board.Querier, s series, round int, settings *webv1.WorkflowSettings) (int32, error) {
	open, err := needsFollowup(ctx, q, s, round)
	switch {
	case err != nil:
		return 0, err
	case !open:
		return stateClean, nil
	case needsApproval(settings, s.Kind, round+1):
		return stateWaiting, nil
	}
	return stateOpen, nil
}

// A workflow can require approval earlier than the third plan round.
func needsApproval(settings *webv1.WorkflowSettings, kind int32, round int) bool {
	from := int(settings.GetApprovalFromRound())
	return (kind == kindPlan && round >= 3) || (from > 0 && round >= from)
}

// A file path gives no reliable measurement. An empty inline plan has a
// known size but cannot serve as the denominator of a growth ratio.
func planSize(ctx context.Context, q board.Querier, s series) (*uint32, bool, error) {
	var size *uint32
	var first uint32
	err := q.QueryRow(ctx, `
SELECT CASE WHEN plan_path IS NULL THEN octet_length(plan) END,
    coalesce((SELECT plan_bytes FROM review_rounds WHERE series_id = $1 AND plan_bytes > 0 ORDER BY number LIMIT 1), 0)
FROM sprints WHERE id = $2`, s.ID, s.SprintID).Scan(&size, &first)
	return size, planGrew(size, first), err
}

func planGrew(size *uint32, first uint32) bool {
	return size != nil && first > 0 && *size > 2*first
}

// saved records the change of a series for the watch of reviews, and of its sprint, whose gate
// review_closed reads the series.
func saved(ctx context.Context, tx *store.Tx, s series) error {
	if err := tx.RecordOnce(store.ChangeRef{Topic: topicReviews, Scope: s.ProjectID, Key: s.ID, Change: store.Saved}); err != nil {
		return err
	}
	return board.SprintChanged(ctx, tx, s.SprintID)
}

func setState(ctx context.Context, tx *store.Tx, s *series, state int32) error {
	if _, err := tx.Exec(ctx, "UPDATE review_series SET state = $2 WHERE id = $1", s.ID, state); err != nil {
		return err
	}
	s.State = state
	return nil
}

// callerLead reads the calling lead. A team lead acts only on its team's sprints.
func callerLead(ctx context.Context, tx *store.Tx, callerID, sprintID string) (board.Agent, error) {
	caller, err := board.ReadAgent(ctx, tx, callerID)
	if err != nil {
		return caller, err
	}
	return caller, board.CheckTeamSprint(ctx, tx, callerID, sprintID)
}

// checkSeriesPhase returns the refusal of a round in a phase that is not its series' phase. A plan
// review belongs to the sprint's first phase, 3 Plan in the build loop. A product review belongs to
// a phase that a move with the gate review_closed leaves, 6 Review in the build loop, because that
// gate is what the product review answers. Both are read from the sprint's kept workflow, so a
// workflow file with other phase names keeps the rule.
func checkSeriesPhase(ctx context.Context, q board.Querier, sprintID string, kind int32) error {
	var phaseID string
	var sum []byte
	if err := q.QueryRow(ctx, "SELECT phase_id, workflow_sha256 FROM sprints WHERE id = $1", sprintID).Scan(&phaseID, &sum); err != nil {
		return err
	}
	w, err := workflow.Kept(ctx, q, sum)
	if err != nil {
		return err
	}
	if workflow.Phase(w, "import") != nil {
		return invalid("Studio records import rounds automatically. Submit the deliverable to Verify for independent review.")
	}
	name := phaseID
	if phase := workflow.Phase(w, phaseID); phase != nil {
		name = phase.GetName()
	}
	if kind == kindPlan {
		first := workflow.FirstPhase(w, webv1.PhaseScope_PHASE_SCOPE_SPRINT)
		if first == nil || first.GetId() != phaseID {
			return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
				"A plan review runs in the sprint's first phase, and the sprint is in "+name+".")
		}
		return nil
	}
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() == phaseID && move.GetGate() == workflow.GateReviewClosed {
			return nil
		}
	}
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
		"A product review runs in the phase whose move needs the review closed, and the sprint is in "+name+".")
}

// The owner's harness default starts the project lead without a model
// assignment. That lead may open a round, but a null author cannot authorize
// a reviewer. A missing or blocked governed assignment still stops the call.
func (r *Reviews) roundAuthorID(ctx context.Context, tx *store.Tx, caller board.Agent) (string, error) {
	author, err := r.work.AssignmentBinding(ctx, tx, caller.ID)
	if err == nil {
		if author != nil && author.GetAssignmentId() == "" {
			return "", modelpolicy.ErrAssignment
		}
		return author.GetAssignmentId(), nil
	}
	if !errors.Is(err, modelpolicy.ErrAssignment) || caller.Role != "lead" {
		return "", err
	}
	var manual bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM agents a JOIN projects p ON p.id = a.project_id AND p.lead_agent_id = a.id
    WHERE a.id = $1 AND a.owner_harness_default
      AND NOT EXISTS (SELECT 1 FROM model_policy_assignments WHERE agent_id = a.id)
)`, caller.ID).Scan(&manual); err != nil {
		return "", err
	}
	if manual {
		return "", invalid("Start a team lead with an assigned model for this sprint. Have that lead open the review round.")
	}
	return "", err
}

// StartRound opens one full plan review, then checks only outstanding
// blockers. Product reviews keep the workflow's full rounds and scope resets.
func (r *Reviews) StartRound(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.StartReviewRoundRequest) (*linkv1.StartReviewRoundResult, error) {
	sprintID := req.GetSprintId()
	if !validID(sprintID) {
		return nil, errSprintUnknown
	}
	caller, err := callerLead(ctx, tx, callerID, sprintID)
	if err != nil {
		return nil, err
	}
	var projectID string
	err = tx.QueryRow(ctx, "SELECT project_id FROM sprints WHERE id = $1", sprintID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && projectID != caller.ProjectID {
		return nil, errSprintUnknown
	}
	if err != nil {
		return nil, err
	}
	kind := int32(req.GetKind())
	if kind != kindPlan && kind != kindProduct {
		return nil, invalid("The kind of a review must be plan or product.")
	}
	settings, err := board.SprintSettings(ctx, tx, sprintID)
	if err != nil {
		return nil, err
	}
	if kind == kindPlan && !settings.GetPlanReview() {
		return nil, errPlanReviewOff
	}
	if err := checkSeriesPhase(ctx, tx, sprintID, kind); err != nil {
		return nil, err
	}
	if kind == kindProduct {
		if err := board.CheckProductCapacity(ctx, tx, sprintID); err != nil {
			return nil, err
		}
	}
	authorID, err := r.roundAuthorID(ctx, tx, caller)
	if err != nil {
		return nil, err
	}
	scoped := req.ScopeChange != nil
	if scoped && (!validText(req.GetScopeChange(), maxScopeChangeBytes) || strings.TrimSpace(req.GetScopeChange()) == "") {
		return nil, invalid("The change of scope must be nonblank text of at most 1,024 bytes.")
	}

	s, found, err := scanSeries(tx.QueryRow(ctx, "SELECT "+seriesColumns+" FROM review_series WHERE sprint_id = $1 AND kind = $2",
		sprintID, kind))
	if err != nil {
		return nil, err
	}
	last := 0
	if found {
		if s.State == stateStuck {
			return nil, errStuck
		}
		var open bool
		if last, open, err = lastRound(ctx, tx, s.ID); err != nil {
			return nil, err
		}
		if open {
			// A previous version let a manual lead open a round that could
			// never receive review tasks. An assigned lead may adopt it only
			// while it has no work or verdicts. Keep the original limits.
			if authorID != "" {
				var mode int32
				var candidate []byte
				if kind == kindProduct {
					candidate, err = board.ProductCandidate(ctx, tx, sprintID)
					if err != nil {
						return nil, err
					}
				}
				err = tx.QueryRow(ctx, `UPDATE review_rounds SET author_assignment_id=$3,candidate_sha256=$4
WHERE series_id=$1 AND number=$2 AND author_assignment_id IS NULL AND closed_at IS NULL
AND NOT EXISTS (SELECT 1 FROM tasks WHERE series_id=$1 AND round=$2)
AND NOT EXISTS (SELECT 1 FROM review_findings WHERE series_id=$1 AND round=$2)
RETURNING mode`, s.ID, last, authorID, candidate).Scan(&mode)
				if err == nil {
					return &linkv1.StartReviewRoundResult{SeriesId: s.ID, Round: uint32(last), Mode: linkv1.ReviewRoundMode(mode)}, nil
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
			}
			return nil, invalid(fmt.Sprintf("Round %d of this review is open. Close it with close_review_round first.", last))
		}
	}
	round := last + 1
	// The owner's approval of the round, read before the rules that it answers.
	ownerApproved := false
	if found {
		if ownerApproved, err = approved(ctx, tx, s.ID, round); err != nil {
			return nil, err
		}
	}
	full := round == 1
	if kind == kindProduct {
		full = scoped || round <= int(settings.GetFullRounds())
	}
	if found && (kind == kindPlan || !scoped) {
		if s.State == stateAccepted {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN,
				"The owner ended this review as accepted, so no further round opens.")
		}
		if !full {
			open, err := needsFollowup(ctx, tx, s, last)
			if err != nil {
				return nil, err
			}
			switch {
			case !open && kind == kindPlan:
				return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, fmt.Sprintf(
					"Round %d left no blocker open, so the plan review is done.", last))
			case !open && ownerApproved:
				// With nothing open, the round waited only because of a change of scope, which
				// the owner approved, so it is a full review.
				full = true
			case !open:
				return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, fmt.Sprintf(
					"Round %d left no blocker or major open, and rounds after round %d look only for those, so the review is done.",
					last, settings.GetFullRounds()))
			}
		}
	}
	// The usage guardrail of the sprint's repository holds the series at its limit of automated
	// rounds and asks the lead to decide: the lead opens the next round with over_usage_guardrail,
	// or stops reviewing. The owner's approval of the round also opens it. The guardrail approves
	// nothing and ends no series (finding m4 of review s1-conform-account-usage). The flag answers
	// the guardrail's refusal of this round, which left the series waiting; set before that refusal,
	// it opens nothing, so the lead always hears the guardrail's reason first (finding m1 of review
	// s1-conform2-account-usage).
	var guardLimit uint32
	guarded := false
	if r.roundLimit != nil {
		var repositoryID string
		if err := tx.QueryRow(ctx, "SELECT repository_id FROM sprints WHERE id = $1", sprintID).Scan(&repositoryID); err != nil {
			return nil, err
		}
		limit, holds, err := r.roundLimit(ctx, tx, repositoryID, linkv1.ReviewSeriesKind(kind))
		if err != nil {
			return nil, err
		}
		guardLimit, guarded = limit, holds && round > int(limit)
	}
	if !found {
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		s = series{ID: id, ProjectID: projectID, SprintID: sprintID, Kind: kind, State: stateOpen}
		if _, err := tx.Exec(ctx, "INSERT INTO review_series (id, project_id, sprint_id, kind, state) VALUES ($1, $2, $3, $4, $5)",
			s.ID, s.ProjectID, s.SprintID, s.Kind, s.State); err != nil {
			return nil, err
		}
	}
	asked := found && s.State == stateWaiting
	held := guarded && !(asked && req.GetOverUsageGuardrail())
	requiresOwner := needsApproval(settings, kind, round)
	if (held || requiresOwner) && !ownerApproved {
		// A refused tool call commits its write, so the owner now sees the round waiting.
		if s.State != stateWaiting {
			if err := setState(ctx, tx, &s, stateWaiting); err != nil {
				return nil, err
			}
			if err := saved(ctx, tx, s); err != nil {
				return nil, err
			}
		}
		sentence := fmt.Sprintf("Round %d waits for the owner's approval. The owner approves it, or tells you to stop reviewing and go on.", round)
		if held && !requiresOwner {
			review := "plan review"
			if kind == kindProduct {
				review = "product review"
			}
			rounds := "rounds"
			if guardLimit == 1 {
				rounds = "round"
			}
			sentence = fmt.Sprintf("The usage guardrail of this repository allows %d automated %s of a %s, so round %d waits for your "+
				"decision. Open it with over_usage_guardrail set when the round is needed, or stop reviewing and go on. "+
				"The owner can also approve it.", guardLimit, rounds, review, round)
		}
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, sentence)
	}
	mode := modeBlockers
	if full {
		mode = modeFull
	} else if kind == kindPlan {
		mode = modePlanBlockers
	}
	result := &linkv1.StartReviewRoundResult{SeriesId: s.ID, Round: uint32(round), Mode: linkv1.ReviewRoundMode(mode)}
	if kind == kindPlan {
		size, grew, err := planSize(ctx, tx, s)
		if err != nil {
			return nil, err
		}
		if size != nil {
			result.PlanBytes, result.PlanGrowthWarning = size, &grew
		}
	}
	var candidate []byte
	if kind == kindProduct {
		candidate, err = board.ProductCandidate(ctx, tx, sprintID)
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO review_rounds (series_id, number, mode, approved_by_owner, scope_change, plan_bytes, author_assignment_id, candidate_sha256)
VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''), $8)`,
		s.ID, round, mode, ownerApproved, req.ScopeChange, result.PlanBytes, authorID, candidate); err != nil {
		return nil, err
	}
	if err := setState(ctx, tx, &s, stateOpen); err != nil {
		return nil, err
	}
	// Review tasks of the sprint that the lead added before the round opened, and that no round
	// holds yet, belong to it.
	rows, err := tx.Query(ctx, `
SELECT id FROM tasks WHERE sprint_id = $1 AND kind = 3 AND subject_task_id IS NULL AND series_id IS NULL
    AND state IN ('queued', 'claimed')`, sprintID)
	if err != nil {
		return nil, err
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, taskID := range waiting {
		if err := board.JoinRound(ctx, tx, taskID, s.ID, round); err != nil {
			return nil, err
		}
	}
	if err := saved(ctx, tx, s); err != nil {
		return nil, err
	}
	return result, nil
}

// JoinOpenRound makes review tasks that a lead added review tasks of the round of their sprint that
// is open, if one is. A review task that the server added for a subject belongs to no round.
func JoinOpenRound(ctx context.Context, tx *store.Tx, taskIDs []string) error {
	for _, taskID := range taskIDs {
		var seriesID *string
		var round *int
		err := tx.QueryRow(ctx, `
SELECT r.series_id, r.number FROM tasks t
JOIN review_series s ON s.sprint_id = t.sprint_id
JOIN review_rounds r ON r.series_id = s.id AND r.closed_at IS NULL
WHERE t.id = $1 AND t.kind = 3 AND t.subject_task_id IS NULL AND t.series_id IS NULL
ORDER BY r.opened_at DESC LIMIT 1`, taskID).Scan(&seriesID, &round)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := board.JoinRound(ctx, tx, taskID, *seriesID, *round); err != nil {
			return err
		}
	}
	return nil
}

// finding is a stored finding as the close of a round reads it.
type finding struct {
	ID        string
	Statement string
	Settled   int32
	Repeats   *string
}

func points(settled int32) int {
	switch settled {
	case severityBlockr:
		return pointsBlocker
	case severityMajor:
		return pointsMajor
	default:
		return pointsMinor
	}
}

// CloseRound is the lead's tool close_review_round. The lead names the groups of findings that
// repeat each other; the first of a group is kept and the others count no points. The server adds
// up the points of each statement. A statement is stuck when it has at least stuck_points and
// stuck_share_percent of the round's points, or when it drew a major or a blocker in stuck_rounds
// rounds since its count last started. Every stuck statement of the round waits for the owner at
// once, and the series stops.
func (r *Reviews) CloseRound(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.CloseReviewRoundRequest) (*linkv1.CloseReviewRoundResult, error) {
	if !validID(req.GetSeriesId()) {
		return nil, errSeriesUnknown
	}
	s, found, err := readSeries(ctx, tx, req.GetSeriesId())
	if err != nil {
		return nil, err
	}
	caller, err := board.ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if !found || s.ProjectID != caller.ProjectID {
		return nil, errSeriesUnknown
	}
	if err := board.CheckTeamSprint(ctx, tx, callerID, s.SprintID); err != nil {
		return nil, err
	}
	round := int(req.GetRound())
	var closed bool
	err = tx.QueryRow(ctx, "SELECT closed_at IS NOT NULL FROM review_rounds WHERE series_id = $1 AND number = $2", s.ID, round).Scan(&closed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SERIES_UNKNOWN, fmt.Sprintf("The review has no round %d.", round))
	}
	if err != nil {
		return nil, err
	}
	if closed {
		return nil, invalid(fmt.Sprintf("Round %d is closed already.", round))
	}
	var unfinished []string
	rows, err := tx.Query(ctx, `
SELECT s.number || '.' || t.number FROM tasks t JOIN sprints s ON s.id = t.sprint_id
WHERE t.series_id = $1 AND t.round = $2 AND t.state NOT IN ('done','dropped') ORDER BY t.number`, s.ID, round)
	if err != nil {
		return nil, err
	}
	if unfinished, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return nil, err
	}
	if len(unfinished) > 0 {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, fmt.Sprintf(
			"The review %s of round %d is not finished. Finish all review assignments before closing the round.",
			taskWords(unfinished), round))
	}
	// An empty round, or one in which every assignment was dropped,
	// supplies no evidence even when no reviewer reported a finding.
	var reviewed bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM tasks t JOIN agents a ON a.id=t.completed_by_agent_id
    WHERE t.series_id=$1 AND t.round=$2 AND t.kind=3 AND t.subject_task_id IS NULL
      AND t.state='done' AND t.verdict IN (1,2) AND a.role='reviewer')`, s.ID, round).Scan(&reviewed); err != nil {
		return nil, err
	}
	if !reviewed {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, fmt.Sprintf(
			"Round %d needs a completed independent review. Assign a review task and record a pass or changes verdict.", round))
	}
	rows, err = tx.Query(ctx, `
SELECT id, statement, settled, repeats_finding_id FROM review_findings WHERE series_id = $1 AND round = $2 ORDER BY number`,
		s.ID, round)
	if err != nil {
		return nil, err
	}
	findings, err := pgx.CollectRows(rows, pgx.RowToStructByPos[finding])
	if err != nil {
		return nil, err
	}
	repeats, err := checkRepeats(findings, req.GetRepeats(), round)
	if err != nil {
		return nil, err
	}
	settings, err := board.SprintSettings(ctx, tx, s.SprintID)
	if err != nil {
		return nil, err
	}

	// Every check is done, so the writes begin.
	for repeat, kept := range repeats {
		if _, err := tx.Exec(ctx, "UPDATE review_findings SET repeats_finding_id = $2 WHERE id = $1", repeat, kept); err != nil {
			return nil, err
		}
	}
	scores, err := r.score(ctx, tx, s, round, findings, repeats, settings, false)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "UPDATE review_rounds SET closed_at = transaction_timestamp() WHERE series_id = $1 AND number = $2",
		s.ID, round); err != nil {
		return nil, err
	}
	state := stateStuck
	if !anyStuck(scores) {
		if state, err = stateAfter(ctx, tx, s, round, settings); err != nil {
			return nil, err
		}
	}
	if err := setState(ctx, tx, &s, state); err != nil {
		return nil, err
	}
	if r.OnReviewFinished != nil {
		if err := r.OnReviewFinished(ctx, tx, s.ProjectID, s.ID, round); err != nil {
			return nil, err
		}
	}
	if r.roundClosed != nil {
		if err := r.roundClosed(ctx, tx, s.ID); err != nil {
			return nil, err
		}
	}
	if err := saved(ctx, tx, s); err != nil {
		return nil, err
	}
	return &linkv1.CloseReviewRoundResult{State: linkv1.ReviewSeriesState(state), Scores: scores}, nil
}

func anyStuck(scores []*linkv1.StatementScore) bool {
	for _, score := range scores {
		if score.GetStuck() {
			return true
		}
	}
	return false
}

func taskWords(labels []string) string {
	if len(labels) == 1 {
		return "task " + labels[0]
	}
	return "tasks " + strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1]
}

// checkRepeats returns, for each finding that repeats another, the finding that is kept. A group
// names at least two findings of the round, and a finding is named at most once.
// A group must identify one statement and keep its strongest finding.
func checkRepeats(findings []finding, groups []*linkv1.FindingGroup, round int) (map[string]string, error) {
	ofRound := make(map[string]finding, len(findings))
	for _, f := range findings {
		ofRound[f.ID] = f
	}
	named := map[string]bool{}
	repeats := map[string]string{}
	for _, group := range groups {
		ids := group.GetFindingIds()
		if len(ids) < 2 {
			return nil, invalid("A group of repeats names at least two findings, the kept one first.")
		}
		kept := ofRound[ids[0]]
		for i, id := range ids {
			f, found := ofRound[id]
			switch {
			case !found:
				return nil, invalid(fmt.Sprintf("%q is not a finding of round %d.", cutText(id, maxIDBytes), round))
			case named[id]:
				return nil, invalid(fmt.Sprintf("The finding %q is named in more than one place of the repeats.", id))
			case f.Statement == "" || f.Statement != kept.Statement:
				return nil, invalid("Repeated findings must name the same statement.")
			case f.Settled > kept.Settled:
				return nil, invalid("Put the most severe finding first so the group keeps its severity.")
			}
			named[id] = true
			if i > 0 {
				repeats[id] = ids[0]
			}
		}
	}
	return repeats, nil
}

// score adds up the points of each statement of a round, applies the stuck rule, and stores the
// scores and the stuck statements. A finding without a statement, and a finding that repeats
// another, count no points.
func (r *Reviews) score(ctx context.Context, tx *store.Tx, s series, round int, findings []finding, repeats map[string]string,
	settings *webv1.WorkflowSettings, importing bool,
) ([]*linkv1.StatementScore, error) {
	byStatement := map[string]int{}
	majors := map[string]bool{}
	var order []string
	total := 0
	for _, f := range findings {
		if f.Statement == "" || repeats[f.ID] != "" || f.Repeats != nil {
			continue
		}
		if _, seen := byStatement[f.Statement]; !seen {
			order = append(order, f.Statement)
		}
		byStatement[f.Statement] += points(f.Settled)
		total += points(f.Settled)
		if f.Settled >= severityMajor {
			majors[f.Statement] = true
		}
	}
	// Only product reviews restart the stuck count on a change of scope.
	var scopeRound int
	if s.Kind == kindProduct {
		if err := tx.QueryRow(ctx, `
SELECT coalesce(max(number), 0) FROM review_rounds WHERE series_id = $1 AND number <= $2 AND scope_change IS NOT NULL`,
			s.ID, round).Scan(&scopeRound); err != nil {
			return nil, err
		}
	}
	stuckPoints, stuckShare, stuckRounds := int(settings.GetStuckPoints()), int(settings.GetStuckSharePercent()), int(settings.GetStuckRounds())
	scores := make([]*linkv1.StatementScore, 0, len(order))
	for _, statement := range order {
		got := byStatement[statement]
		share := got * 100 / total
		var reasons []string
		if (!importing || majors[statement]) && (stuckPoints > 0 || stuckShare > 0) && got >= stuckPoints && got*100 >= stuckShare*total {
			reasons = append(reasons, fmt.Sprintf("%d points, %d%% of round %d.", got, share, round))
		}
		if majors[statement] && stuckRounds > 0 {
			rounds, err := majorRounds(ctx, tx, s.ID, statement, round, scopeRound)
			if err != nil {
				return nil, err
			}
			stalled := len(rounds) >= stuckRounds
			if importing && stalled {
				stalled, err = repeatedImportCheck(ctx, tx, s.ID, statement, round, stuckRounds)
				if err != nil {
					return nil, err
				}
			}
			if stalled {
				reasons = append(reasons, "A major or a blocker in rounds "+numberWords(rounds)+".")
			}
		}
		score := &linkv1.StatementScore{Statement: statement, Points: uint32(got), SharePercent: uint32(share), Stuck: len(reasons) > 0}
		scores = append(scores, score)
		if _, err := tx.Exec(ctx, `
INSERT INTO review_scores (series_id, round, statement, points, share_percent, stuck) VALUES ($1, $2, $3, $4, $5, $6)`,
			s.ID, round, statement, got, share, score.Stuck); err != nil {
			return nil, err
		}
		// The import deliverable already has its own amendment/retry action.
		// Do not create a second, unrelated owner decision in Reviews.
		if !score.Stuck || importing {
			continue
		}
		text, err := statementText(ctx, tx, s, statement)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO review_stuck (series_id, round, statement, text, reason) VALUES ($1, $2, $3, $4, $5)`,
			s.ID, round, statement, text, strings.Join(reasons, " ")); err != nil {
			return nil, err
		}
	}
	return scores, nil
}

// majorRounds lists the rounds of a series, up to a round, in which a statement drew a counted major
// or blocker since its count last started: after the owner's newest decision about it, and from the
// newest change of scope on.
func majorRounds(ctx context.Context, tx *store.Tx, seriesID, statement string, round, scopeRound int) ([]int, error) {
	rows, err := tx.Query(ctx, `
SELECT DISTINCT f.round FROM review_findings f
WHERE f.series_id = $1 AND f.statement = $2 AND f.round <= $3 AND f.round >= $4 AND f.settled >= 2
  AND f.repeats_finding_id IS NULL
  AND f.round > coalesce((SELECT max(k.round) FROM review_stuck k
      WHERE k.series_id = $1 AND k.statement = $2 AND k.decision IS NOT NULL), 0)
ORDER BY f.round`, seriesID, statement, round, scopeRound)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

func numberWords(numbers []int) string {
	words := make([]string, len(numbers))
	for i, n := range numbers {
		words[i] = strconv.Itoa(n)
	}
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// statementText returns the text of a statement: an end result statement's text, a line of the
// sprint's plan, or the owner's answer in the series. It is empty when the server holds no text.
func statementText(ctx context.Context, q board.Querier, s series, statement string) (string, error) {
	if !statementForm.MatchString(statement) {
		return "", nil
	}
	number, _ := strconv.Atoi(statement[1:])
	switch statement[0] {
	case 'E':
		text, _, _, err := board.Statement(ctx, q, s.ProjectID, number)
		return text, err
	case 'P':
		var plan string
		if err := q.QueryRow(ctx, "SELECT plan FROM sprints WHERE id = $1", s.SprintID).Scan(&plan); err != nil {
			return "", err
		}
		lines := planLines(plan)
		if number > len(lines) {
			return "", nil
		}
		return cutText(strings.TrimSpace(lines[number-1]), maxNewTextBytes), nil
	default:
		var text string
		err := q.QueryRow(ctx, "SELECT text FROM review_answers WHERE series_id = $1 AND number = $2", s.ID, number).Scan(&text)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return cutText(text, maxNewTextBytes), err
	}
}

// planLines returns the lines of a sprint's plan, which P1, P2 and on name. A line break at the end
// adds no line.
func planLines(plan string) []string {
	plan = strings.TrimRight(plan, "\r\n")
	if plan == "" {
		return nil
	}
	return strings.Split(plan, "\n")
}

// Finish is what a review task of a round brings to its finish: its round, and the findings to
// store after the Board finished the task.
type Finish struct {
	taskID   string
	series   series
	round    int
	join     bool
	findings []*linkv1.Finding
	// checks are the checks of a product review with what backs the verdict.
	checks []*webv1.AcceptanceCheck
}

// CheckFinish checks the findings of a finish_task before the Board finishes the task. It returns
// nil when the task is not a review task of a round and has no findings, or when the Board will
// refuse the call because the caller does not hold the task. A review task that the lead added
// belongs to the round of its sprint that is open, if it does not belong to a round yet.
func CheckFinish(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.FinishTaskRequest) (*Finish, error) {
	found := req.GetFindings()
	caller, err := board.ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, nil
	}
	var sprintID, state string
	var kind int32
	var subject, holder, seriesID *string
	var round *int
	err = tx.QueryRow(ctx, `
SELECT sprint_id, kind, subject_task_id, holder_agent_id, state, series_id, round FROM tasks WHERE id = $1 AND project_id = $2`,
		req.GetTaskId(), caller.ProjectID).Scan(&sprintID, &kind, &subject, &holder, &state, &seriesID, &round)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if holder == nil || *holder != callerID || state != "claimed" && state != "blocked" {
		return nil, nil
	}
	if kind != int32(linkv1.TaskKind_TASK_KIND_REVIEW) {
		if len(found) > 0 {
			return nil, invalid("Only a review task has findings. Put them in the summary.")
		}
		return nil, nil
	}
	if len(found) > 0 && req.GetOutcome() != linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE {
		return nil, invalid("A review gives its findings only when it finishes as complete. " +
			"When the work needs repair, finish with the outcome complete and the verdict changes. When you cannot finish the review, put them in the summary.")
	}
	// The Board keeps the findings of the review of a single task with its summary.
	if subject != nil {
		return nil, nil
	}
	finish := &Finish{taskID: req.GetTaskId(), findings: found}
	if seriesID == nil {
		var number int
		var id string
		err := tx.QueryRow(ctx, `
SELECT r.series_id, r.number FROM review_series s JOIN review_rounds r ON r.series_id = s.id AND r.closed_at IS NULL
WHERE s.sprint_id = $1 ORDER BY r.opened_at DESC LIMIT 1`, sprintID).Scan(&id, &number)
		if errors.Is(err, pgx.ErrNoRows) {
			if len(found) > 0 {
				return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SERIES_UNKNOWN,
					"No review round of the task's sprint is open, so the findings belong to no round.")
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		seriesID, round, finish.join = &id, &number, true
	}
	s, _, err := readSeries(ctx, tx, *seriesID)
	if err != nil {
		return nil, err
	}
	finish.series, finish.round = s, *round
	var closed bool
	var mode int32
	if err := tx.QueryRow(ctx, "SELECT closed_at IS NOT NULL, mode FROM review_rounds WHERE series_id = $1 AND number = $2",
		s.ID, *round).Scan(&closed, &mode); err != nil {
		return nil, err
	}
	if closed {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE,
			fmt.Sprintf("Round %d of the review is closed, so it takes no more findings.", *round))
	}
	if req.GetOutcome() == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE {
		if req.GetVerdict() != linkv1.ReviewVerdict_REVIEW_VERDICT_PASS && req.GetVerdict() != linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES {
			return nil, invalid("A review round task needs an explicit pass or changes verdict.")
		}
		var author bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM tasks WHERE sprint_id=$1 AND kind<>3 AND completed_by_agent_id=$2)`, sprintID, callerID).Scan(&author); err != nil {
			return nil, err
		}
		if author || caller.Role != "reviewer" {
			return nil, invalid("A round verdict must come from an independent reviewer of this sprint.")
		}
		if s.Kind == kindProduct && req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS {
			var atStart []byte
			if err := tx.QueryRow(ctx, "SELECT candidate_sha256 FROM review_rounds WHERE series_id=$1 AND number=$2", s.ID, *round).Scan(&atStart); err != nil {
				return nil, err
			}
			current, err := board.ProductCandidate(ctx, tx, sprintID)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(atStart, current) {
				return nil, invalid("The candidate changed after this review started. Request changes and review the current candidate in a new round.")
			}
		}
		if s.Kind == kindProduct {
			if finish.checks, err = board.RecordProductEvidence(ctx, tx, caller, sprintID, req); err != nil {
				return nil, err
			}
		}
	}
	if err := checkFindings(ctx, tx, s, found); err != nil {
		return nil, err
	}
	if mode == modePlanBlockers && len(found) > 0 {
		if err := checkBlockers(ctx, tx, s.ID, *round, found); err != nil {
			return nil, err
		}
	}
	return finish, nil
}

// A follow-up may report only blockers that persisted on the same statement.
// Unscoped blockers can recur only if the previous round had one as well.
func checkBlockers(ctx context.Context, q board.Querier, seriesID string, round int, findings []*linkv1.Finding) error {
	rows, err := q.Query(ctx, `
SELECT DISTINCT statement FROM review_findings
WHERE series_id = $1 AND round = $2 AND settled = $3 AND repeats_finding_id IS NULL`,
		seriesID, round-1, severityBlockr)
	if err != nil {
		return err
	}
	statements, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for i, f := range findings {
		if int32(f.GetSeverity()) != severityBlockr || !slices.Contains(statements, f.GetStatement()) {
			return invalid(fmt.Sprintf("Finding %d must be a blocker on a statement that had an open blocker in round %d.", i+1, round-1))
		}
	}
	return nil
}

// checkFindings checks each finding: its statement, its severity or risk score by the kind of the
// series, and its text. A statement E names a statement of the end result that was not removed, a
// statement P a line of the sprint's plan, and a statement O an answer of the owner in the series.
func checkFindings(ctx context.Context, q board.Querier, s series, findings []*linkv1.Finding) error {
	if len(findings) > maxFindings {
		return invalid("A review gives at most 48 findings.")
	}
	planCount := -1
	for i, f := range findings {
		place := fmt.Sprintf("Finding %d", i+1)
		statement := f.GetStatement()
		switch {
		case !validLine(f.GetText(), maxFindingTextBytes):
			return invalid(place + " needs a nonblank text of at most 384 bytes on one line.")
		case statement != "" && (len(statement) > maxStatementBytes || !statementForm.MatchString(statement)):
			return invalid(place + " names a statement as E, P or O and a number, such as E3, P12 or O1, or none.")
		case s.Kind == kindPlan && f.RiskScore != nil:
			return invalid(place + " has a risk score, which only a product review gives.")
		case s.Kind == kindPlan && (f.GetSeverity() < linkv1.FindingSeverity_FINDING_SEVERITY_MINOR ||
			f.GetSeverity() > linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER):
			return invalid(place + " of a plan review needs the severity minor, major or blocker.")
		case s.Kind == kindProduct && f.RiskScore == nil:
			return invalid(place + " of a product review needs a risk score.")
		}
		if statement == "" {
			continue
		}
		number, _ := strconv.Atoi(statement[1:])
		if statement[0] == 'P' {
			if planCount < 0 {
				var plan string
				if err := q.QueryRow(ctx, "SELECT plan FROM sprints WHERE id = $1", s.SprintID).Scan(&plan); err != nil {
					return err
				}
				planCount = len(planLines(plan))
			}
			if number > planCount {
				lines := "lines"
				if planCount == 1 {
					lines = "line"
				}
				return invalid(fmt.Sprintf("%s names %s, but the sprint's plan has %d %s.", place, statement, planCount, lines))
			}
			continue
		}
		if statement[0] == 'E' {
			_, removed, found, err := board.Statement(ctx, q, s.ProjectID, number)
			if err != nil {
				return err
			}
			if !found || removed {
				return invalid(place + " names " + statement + ", which is no statement of the end result.")
			}
			continue
		}
		var answered bool
		if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM review_answers WHERE series_id = $1 AND number = $2)",
			s.ID, number).Scan(&answered); err != nil {
			return err
		}
		if !answered {
			return invalid(place + " names " + statement + ", which is no answer of the owner in this review.")
		}
	}
	return nil
}

// settle returns the severity that counts: a plan review's severity, or the severity of a product
// review's risk score.
func settle(kind int32, f *linkv1.Finding) int32 {
	if kind == kindPlan {
		return int32(f.GetSeverity())
	}
	return int32(board.RiskSeverity(f.GetRiskScore()))
}

// Save joins the task to its round and stores its findings, after the Board finished the task.
func (f *Finish) Save(ctx context.Context, tx *store.Tx) error {
	if f == nil {
		return nil
	}
	if f.join {
		if err := board.JoinRound(ctx, tx, f.taskID, f.series.ID, f.round); err != nil {
			return err
		}
	}
	if len(f.checks) > 0 {
		if err := board.SaveProductEvidence(ctx, tx, f.taskID, f.checks); err != nil {
			return err
		}
	}
	if len(f.findings) == 0 {
		return nil
	}
	var next int
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(number), 0) + 1 FROM review_findings WHERE series_id = $1 AND round = $2",
		f.series.ID, f.round).Scan(&next); err != nil {
		return err
	}
	for _, finding := range f.findings {
		id, err := store.NewID()
		if err != nil {
			return err
		}
		severity := int32(0)
		if f.series.Kind == kindPlan {
			severity = int32(finding.GetSeverity())
		}
		var risk *int32
		if finding.RiskScore != nil {
			value := int32(min(finding.GetRiskScore(), 1<<31-1))
			risk = &value
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO review_findings (id, series_id, round, number, review_task_id, statement, severity, risk_score, text, settled)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, id, f.series.ID, f.round, next, f.taskID, finding.GetStatement(), severity,
			risk, finding.GetText(), settle(f.series.Kind, finding)); err != nil {
			return err
		}
		next++
	}
	return saved(ctx, tx, f.series)
}

// SeriesSprint returns the sprint of a review series, or found false.
func SeriesSprint(ctx context.Context, q board.Querier, seriesID string) (string, bool, error) {
	s, found, err := readSeries(ctx, q, seriesID)
	return s.SprintID, found, err
}

// validID reports whether an identifier from a request can name a record.
func validID(id string) bool {
	return id != "" && len(id) <= maxIDBytes && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r == 0x7f })
}

// validLine reports whether text is nonblank, short enough, and free of control characters.
func validLine(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// validText reports whether text is short enough and holds no control character other than a line
// break or a tab.
func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t' && r != '\r') || r == 0x7f
	})
}

// cutText cuts text to at most limit bytes at a complete character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}
