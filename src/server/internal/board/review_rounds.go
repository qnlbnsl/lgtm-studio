package board

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The functions of this file serve the Reviews part of sprint C, which keeps the review rounds of
// a sprint in the tables of migration 0007 and needs the Board's records and its lead's messages.

// Querier reads rows. Both a write and a read transaction of the store are one.
type Querier = querier

// SprintChanged records a change of a sprint for both watches of sprints. A change of a sprint's
// review series changes the gates of its next moves.
func SprintChanged(ctx context.Context, tx *store.Tx, sprintID string) error {
	var p project
	err := tx.QueryRow(ctx, "SELECT project_id, repository_id FROM sprints WHERE id = $1", sprintID).Scan(&p.ID, &p.RepositoryID)
	if err != nil {
		return err
	}
	return recordSprint(tx, p, sprintID)
}

// JoinRound makes a review task a review task of a round, and records the change of the task.
func JoinRound(ctx context.Context, tx *store.Tx, taskID, seriesID string, round int) error {
	if _, err := tx.Exec(ctx, "UPDATE tasks SET series_id = $2, round = $3 WHERE id = $1", taskID, seriesID, round); err != nil {
		return err
	}
	return recordTask(ctx, tx, taskID)
}

// SprintSettings returns the settings of the copy of the workflow that a sprint keeps.
func SprintSettings(ctx context.Context, q Querier, sprintID string) (*webv1.WorkflowSettings, error) {
	return sprintSettings(ctx, q, sprintID)
}

// LockSprint takes the lock of the machine that runs a sprint's project, for an owner's write, and
// returns the sprint's project. It returns found false when no sprint has the identifier.
func (b *Board) LockSprint(ctx context.Context, tx *store.Tx, sprintID string) (string, bool, error) {
	var projectID string
	err := tx.QueryRow(ctx, "SELECT project_id FROM sprints WHERE id = $1", sprintID).Scan(&projectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	_, found, err := b.lockProject(ctx, tx, projectID, false)
	return projectID, found, err
}

// TellSprintLead sends the lead of a sprint's team a message from LGTM Studio: the sprint's team
// lead, or the project lead. The write holds the lock of the project's machine.
func (b *Board) TellSprintLead(ctx context.Context, tx *store.Tx, sprintID, text string) error {
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id FROM sprints WHERE id = $1", sprintID).Scan(&projectID); err != nil {
		return err
	}
	p, found, err := readProject(ctx, tx, projectID)
	if err != nil || !found {
		return err
	}
	return b.tellSprintLead(ctx, tx, p, sprintID, text)
}
