package projects

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of a repository's plan.
const (
	maxPlanGoals      = 100
	maxPlanTitleBytes = 256
	maxPlanNoteBytes  = 512
	planStateOpen     = "open"
	planStateDone     = "done"
)

var (
	// ErrPlanFull refuses a new line of a plan that already holds 100 lines.
	ErrPlanFull = store.NewDomainError("The plan holds 100 lines.")
	// ErrUnknownPlanGoal refuses a line that is not in the repository's plan. A project is also
	// refused a line that is done.
	ErrUnknownPlanGoal = store.NewDomainError("The line is not an open line of the repository's plan.")
	// ErrPlanGoalInvalid refuses a title, state or note that breaks the limits of a line.
	ErrPlanGoalInvalid = store.NewDomainError("The title, state or note of the line is invalid.")
)

// planGoalColumns selects a line of the plan with the newest project that carries it.
const planGoalColumns = `
SELECT g.repository_id, g.id, g.title, g.state, g.note, g.updated_at,
       (SELECT p.id FROM projects p WHERE p.plan_goal_id = g.id ORDER BY p.id DESC LIMIT 1)
FROM plan_goals g`

// planGoals reads the plans of the given repositories, each in its order.
func planGoals(ctx context.Context, q machines.Querier, repositoryIDs []string) (map[string][]*webv1.PlanGoal, error) {
	rows, err := q.Query(ctx, planGoalColumns+`
WHERE g.repository_id = ANY($1)
ORDER BY g.repository_id, g.position`, repositoryIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plans := make(map[string][]*webv1.PlanGoal)
	for rows.Next() {
		var goal webv1.PlanGoal
		var repositoryID, state string
		var updated time.Time
		if err := rows.Scan(&repositoryID, &goal.Id, &goal.Title, &state, &goal.Note, &updated, &goal.ProjectId); err != nil {
			return nil, err
		}
		goal.State = webv1.PlanGoalState_PLAN_GOAL_STATE_OPEN
		if state == planStateDone {
			goal.State = webv1.PlanGoalState_PLAN_GOAL_STATE_DONE
		}
		goal.UpdatedAt = timestamppb.New(updated)
		plans[repositoryID] = append(plans[repositoryID], &goal)
	}
	return plans, rows.Err()
}

// attachPlans adds its plan to each repository of a projection, in one query.
func attachPlans(ctx context.Context, q machines.Querier, repositories []*webv1.Repository) error {
	if len(repositories) == 0 {
		return nil
	}
	ids := make([]string, len(repositories))
	for i, repository := range repositories {
		ids[i] = repository.GetId()
	}
	plans, err := planGoals(ctx, q, ids)
	if err != nil {
		return err
	}
	for _, repository := range repositories {
		repository.Plan = plans[repository.GetId()]
	}
	return nil
}

// ListPlan reads every line of the repository's plan, in its order, for the tool list_plan.
func (s *Service) ListPlan(ctx context.Context, q machines.Querier, repositoryID string) ([]*linkv1.PlanLine, error) {
	plans, err := planGoals(ctx, q, []string{repositoryID})
	if err != nil {
		return nil, err
	}
	lines := make([]*linkv1.PlanLine, 0, len(plans[repositoryID]))
	for _, goal := range plans[repositoryID] {
		lines = append(lines, &linkv1.PlanLine{
			GoalId: goal.GetId(), Title: goal.GetTitle(), State: linkv1.PlanGoalState(goal.GetState()),
			ProjectId: goal.ProjectId, Note: goal.Note,
		})
	}
	return lines, nil
}

// SetPlanGoal adds a line to the repository's plan, or replaces the title, state and note of one
// of its lines, for the tool set_plan_goal. An unspecified state is open, and an absent or empty
// note leaves the line without a note. It returns the line's identifier.
func (s *Service) SetPlanGoal(ctx context.Context, tx *store.Tx, repositoryID string, msg *linkv1.SetPlanGoalRequest) (string, error) {
	title, note := msg.GetTitle(), msg.Note
	if note != nil && *note == "" {
		note = nil
	}
	state := planStateOpen
	switch msg.GetState() {
	case linkv1.PlanGoalState_PLAN_GOAL_STATE_UNSPECIFIED, linkv1.PlanGoalState_PLAN_GOAL_STATE_OPEN:
	case linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE:
		state = planStateDone
	default:
		return "", ErrPlanGoalInvalid
	}
	if len(title) > maxPlanTitleBytes || !validFolderFactText(title) ||
		(note != nil && (len(*note) > maxPlanNoteBytes || !validFolderFactText(*note))) {
		return "", ErrPlanGoalInvalid
	}
	if msg.GoalId != nil && !projectID.MatchString(msg.GetGoalId()) {
		return "", ErrUnknownPlanGoal
	}
	// The repository's row orders the changes of one plan, so that two additions cannot pass the
	// limit together. It is taken after any machine lock of the caller.
	var count int
	err := tx.QueryRow(ctx, `
SELECT (SELECT count(*) FROM plan_goals g WHERE g.repository_id = r.id)
FROM repositories r WHERE r.id = $1
FOR NO KEY UPDATE OF r`, repositoryID).Scan(&count)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errTrackRepositoryMissing
	}
	if err != nil {
		return "", err
	}

	id := msg.GetGoalId()
	if msg.GoalId != nil {
		tag, err := tx.Exec(ctx, `
UPDATE plan_goals SET title = $3, state = $4, note = $5, updated_at = transaction_timestamp()
WHERE id = $1 AND repository_id = $2`, id, repositoryID, title, state, note)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() == 0 {
			return "", ErrUnknownPlanGoal
		}
	} else {
		if count >= maxPlanGoals {
			return "", ErrPlanFull
		}
		if id, err = store.NewID(); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO plan_goals (id, repository_id, title, state, note, updated_at)
VALUES ($1, $2, $3, $4, $5, transaction_timestamp())`, id, repositoryID, title, state, note); err != nil {
			return "", err
		}
	}
	return id, recordPlanChange(tx, repositoryID)
}

// RemovePlanGoal removes a line of the repository's plan, for the tool remove_plan_goal. A project
// that carried the line no longer carries one.
func (s *Service) RemovePlanGoal(ctx context.Context, tx *store.Tx, repositoryID, goalID string) error {
	if !projectID.MatchString(goalID) {
		return ErrUnknownPlanGoal
	}
	var found bool
	if err := tx.QueryRow(ctx, `
SELECT true FROM plan_goals WHERE id = $1 AND repository_id = $2 FOR UPDATE`, goalID, repositoryID).Scan(&found); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownPlanGoal
		}
		return err
	}
	rows, err := tx.Query(ctx, "UPDATE projects SET plan_goal_id = NULL WHERE plan_goal_id = $1 RETURNING id", goalID)
	if err != nil {
		return err
	}
	var unlinked []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		unlinked = append(unlinked, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range unlinked {
		if err := recordProjectChange(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM plan_goals WHERE id = $1", goalID); err != nil {
		return err
	}
	return recordPlanChange(tx, repositoryID)
}

// LinkPlanGoal checks that a new work project of the repository may carry the line, and publishes
// the repository, whose line then shows the project. The project's write calls it before it stores
// the project with the line. The line must be an open line of the repository's plan, and it stays
// until the project's write commits.
func (s *Service) LinkPlanGoal(ctx context.Context, tx *store.Tx, repositoryID, goalID string) error {
	if !projectID.MatchString(goalID) {
		return ErrUnknownPlanGoal
	}
	var state string
	err := tx.QueryRow(ctx, `
SELECT state FROM plan_goals WHERE id = $1 AND repository_id = $2 FOR SHARE`, goalID, repositoryID).Scan(&state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrUnknownPlanGoal
	case err != nil:
		return err
	case state != planStateOpen:
		return ErrUnknownPlanGoal
	}
	return recordPlanChange(tx, repositoryID)
}

// recordPlanChange publishes the repository, whose plan changed, on the repositories watch.
func recordPlanChange(tx *store.Tx, repositoryID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved})
}
