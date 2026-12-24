package reviews

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RecordImportRound adapts the assigned reviewer’s terminal verdict to a
// product review. The board already checked identity, submission, evidence
// and snapshot in this transaction. No agent can open or close it by hand.
func (r *Reviews) RecordImportRound(ctx context.Context, tx *store.Tx, in board.ImportRound) (string, error) {
	settings, err := board.SprintSettings(ctx, tx, in.Sprint)
	if err != nil {
		return "", err
	}
	s, found, err := scanSeries(tx.QueryRow(ctx, "SELECT "+seriesColumns+" FROM review_series WHERE sprint_id=$1 AND kind=$2", in.Sprint, kindProduct))
	if err != nil {
		return "", err
	}
	if !found {
		id, err := store.NewID()
		if err != nil {
			return "", err
		}
		s = series{ID: id, ProjectID: in.Project, SprintID: in.Sprint, Kind: kindProduct, State: stateOpen}
		if _, err = tx.Exec(ctx, "INSERT INTO review_series(id,project_id,sprint_id,kind,state) VALUES($1,$2,$3,$4,$5)", id, in.Project, in.Sprint, kindProduct, stateOpen); err != nil {
			return "", err
		}
	}
	last, open, err := lastRound(ctx, tx, s.ID)
	if err != nil {
		return "", err
	}
	if open || s.ProjectID != in.Project {
		return "", invalid("An incompatible review is already open.")
	}
	round := last + 1
	var owner bool
	var decision string
	// An explicit retry or scope amendment is bound to this sprint. A worker
	// replacement or a different commit never resets the round counter.
	err = tx.QueryRow(ctx, `SELECT coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=$1 AND by_owner
 AND number>coalesce((SELECT max(number) FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='verify' AND NOT by_owner AND text NOT LIKE $2),0)
 ORDER BY number DESC LIMIT 1),'')`, in.Sprint, board.IncompleteReview+"%").Scan(&decision)
	if err != nil {
		return "", err
	}
	owner = decision != ""
	mode := modeFull
	var scopeChange *string
	if owner && !board.ImportRetry(decision) {
		description := fmt.Sprintf("The owner amended deliverable %d.", in.Statement)
		scopeChange = &description
	} else if round > int(settings.GetFullRounds()) && round > 1 {
		mode = modeBlockers
	}
	// Use the same candidate as the board's freshness check. The board
	// separately pins import records to the verified scope on the sprint.
	candidate, err := board.ProductCandidate(ctx, tx, in.Sprint)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO review_rounds(series_id,number,mode,approved_by_owner,scope_change,candidate_sha256,opened_at,closed_at)
 SELECT $1,$2,$3,$4,$5,$6,at,transaction_timestamp() FROM sprint_outputs WHERE sprint_id=$7 AND number=$8`,
		s.ID, round, mode, owner, scopeChange, candidate, in.Sprint, in.Submission)
	if err != nil {
		return "", err
	}
	task, err := in.RecordTask(ctx, tx, s.ID, round)
	if err != nil {
		return "", err
	}
	if r.work != nil && r.work.OnTaskCompleted != nil {
		if err := r.work.OnTaskCompleted(ctx, tx, task, ""); err != nil {
			return "", err
		}
	}
	for _, f := range in.Findings {
		f.Statement = "E" + strconv.Itoa(in.Statement)
	}
	finish := Finish{taskID: task, series: s, round: round, findings: in.Findings}
	if err := finish.Save(ctx, tx); err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, `SELECT id,statement,settled,repeats_finding_id FROM review_findings WHERE series_id=$1 AND round=$2 ORDER BY number`, s.ID, round)
	if err != nil {
		return "", err
	}
	findings, err := pgx.CollectRows(rows, pgx.RowToStructByPos[finding])
	if err != nil {
		return "", err
	}
	scores, err := r.score(ctx, tx, s, round, findings, nil, settings, true)
	if err != nil {
		return "", err
	}
	state := stateClean
	pause := ""
	if !in.Pass {
		state = stateOpen
		switch {
		case anyStuck(scores):
			pause = fmt.Sprintf("Statement E%d reached the workflow escalation threshold.", in.Statement)
		case owner && board.ImportRetry(decision):
			pause = "The authorized additional review found a material problem."
		case needsApproval(settings, kindProduct, round+1):
			pause = fmt.Sprintf("The workflow requires approval for round %d.", round+1)
		case r.roundLimit != nil:
			var repo string
			if err := tx.QueryRow(ctx, "SELECT repository_id FROM sprints WHERE id=$1", s.SprintID).Scan(&repo); err != nil {
				return "", err
			}
			limit, holds, err := r.roundLimit(ctx, tx, repo, linkv1.ReviewSeriesKind(kindProduct))
			if err != nil {
				return "", err
			}
			if holds && round >= int(limit) {
				pause = fmt.Sprintf("The repository limits automatic reviews to %d rounds.", limit)
			}
		}
		if pause != "" {
			state = stateStuck
		}
	}
	if err := setState(ctx, tx, &s, state); err != nil {
		return "", err
	}
	if r.OnReviewFinished != nil {
		if err := r.OnReviewFinished(ctx, tx, s.ProjectID, s.ID, round); err != nil {
			return "", err
		}
	}
	if r.roundClosed != nil {
		if err := r.roundClosed(ctx, tx, s.ID); err != nil {
			return "", err
		}
	}
	return pause, saved(ctx, tx, s)
}

// Scored import findings start with the assigned check ID. Treat older
// findings without a check ID as a single statement-level issue, so changing
// free-form wording cannot defeat the workflow's escalation limit.
var importCheckID = regexp.MustCompile(`^[0-9a-f]{16}-[1-9][0-9]* `)

// The same check must remain material through the entire window. Fixing
// one check and discovering another is progress. Explicit round limits,
// point thresholds, and owner-authorized single retries still apply.
func repeatedImportCheck(ctx context.Context, tx *store.Tx, series, statement string, round, limit int) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT round,text FROM review_findings
 WHERE series_id=$1 AND statement=$2 AND round BETWEEN $3 AND $4
 AND settled>=2 AND repeats_finding_id IS NULL ORDER BY round`, series, statement, round-limit+1, round)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	last := map[string]int{}
	for rows.Next() {
		var at int
		var text string
		if err := rows.Scan(&at, &text); err != nil {
			return false, err
		}
		key := importCheckID.FindString(text)
		if at == round-limit+1 || last[key] == at-1 {
			last[key] = at
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, n := range last {
		if n == round {
			return true, nil
		}
	}
	return false, nil
}
