package reviews

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ownerError is a refusal of an owner's call, with its code and its one sentence.
type ownerError struct {
	code     connect.Code
	sentence string
}

func (e ownerError) Error() string { return e.sentence }

var errSeriesNotFound = ownerError{code: connect.CodeNotFound, sentence: "The review series was not found."}

// lockSeries reads a series and takes the lock of its project's machine.
func (r *Reviews) lockSeries(ctx context.Context, tx *store.Tx, seriesID string) (series, error) {
	s, found, err := readSeries(ctx, tx, seriesID)
	if err != nil {
		return s, err
	}
	if !found {
		return s, errSeriesNotFound
	}
	if _, found, err = r.work.LockSprint(ctx, tx, s.SprintID); err != nil {
		return s, err
	}
	if !found {
		return s, errSeriesNotFound
	}
	// Read again under the lock, so that the decision sees the newest state.
	if s, _, err = readSeries(ctx, tx, seriesID); err != nil {
		return s, err
	}
	return s, nil
}

// addAnswer stores an answer of the owner in a series. A finding names the n-th answer as On.
func addAnswer(ctx context.Context, tx *store.Tx, seriesID, text string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO review_answers (series_id, number, text)
SELECT $1, coalesce(max(number), 0) + 1, $2 FROM review_answers WHERE series_id = $1`, seriesID, text)
	return err
}

func withNote(text, note string) string {
	if strings.TrimSpace(note) == "" {
		return text
	}
	return text + " The owner's note: " + note
}

// decide applies the owner's decision about a stuck statement. A change of an end result statement
// changes the end result and keeps its earlier wording, and a drop makes it an exclusion. The
// statement's count starts again, the lead receives the decision, and the series goes on when no
// other stuck statement waits.
func (r *Reviews) decide(ctx context.Context, tx *store.Tx, req *webv1.DecideStatementRequest) (string, error) {
	s, err := r.lockSeries(ctx, tx, req.GetSeriesId())
	if err != nil {
		return "", err
	}
	statement := req.GetStatement()
	var round int
	err = tx.QueryRow(ctx, `
SELECT round FROM review_stuck WHERE series_id = $1 AND statement = $2 AND decision IS NULL ORDER BY round DESC LIMIT 1`,
		s.ID, statement).Scan(&round)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ownerError{code: connect.CodeFailedPrecondition, sentence: statement + " does not wait for a decision."}
	}
	if err != nil {
		return "", err
	}
	decision := req.GetDecision()
	if statement[0] == 'E' && decision != webv1.StatementDecision_STATEMENT_DECISION_KEEP {
		number, _ := strconv.Atoi(statement[1:])
		_, removed, found, err := board.Statement(ctx, tx, s.ProjectID, number)
		switch {
		case err != nil:
			return "", err
		case !found || removed:
			return "", ownerError{code: connect.CodeFailedPrecondition,
				sentence: "Statement " + strconv.Itoa(number) + " was removed from the end result, so only keep applies."}
		}
		drop := decision == webv1.StatementDecision_STATEMENT_DECISION_DROP
		if err := r.work.DecideStatement(ctx, tx, s.ProjectID, number, drop, req.GetText()); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE review_stuck SET decision = $4, new_text = $5, note = $6, decided_at = transaction_timestamp()
WHERE series_id = $1 AND statement = $2 AND round = $3`, s.ID, statement, round, int32(decision), req.Text, req.GetNote()); err != nil {
		return "", err
	}
	var did string
	switch decision {
	case webv1.StatementDecision_STATEMENT_DECISION_KEEP:
		did = "The owner kept " + statement + "."
	case webv1.StatementDecision_STATEMENT_DECISION_CHANGE:
		did = "The owner changed " + statement + " to: " + req.GetText()
	default:
		did = "The owner dropped " + statement + "."
		if statement[0] == 'E' {
			did = "The owner dropped " + statement + ", which is now an exclusion of the end result."
		}
	}
	if err := addAnswer(ctx, tx, s.ID, withNote(did, req.GetNote())); err != nil {
		return "", err
	}
	var waiting int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM review_stuck WHERE series_id = $1 AND decision IS NULL", s.ID).Scan(&waiting); err != nil {
		return "", err
	}
	words, err := kindWords(ctx, tx, s)
	if err != nil {
		return "", err
	}
	message := fmt.Sprintf("The owner decided %s, which got stuck in round %d of %s. %s", statement, round, words, did)
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	if strings.TrimSpace(req.GetNote()) != "" {
		message += "\n\nThe owner's note: " + req.GetNote()
	}
	message += "\n\nWrite the decision into the plan. The count of " + statement + " starts again."
	if waiting == 0 {
		settings, err := board.SprintSettings(ctx, tx, s.SprintID)
		if err != nil {
			return "", err
		}
		last, _, err := lastRound(ctx, tx, s.ID)
		if err != nil {
			return "", err
		}
		state, err := stateAfter(ctx, tx, s, last, settings)
		if err != nil {
			return "", err
		}
		if err := setState(ctx, tx, &s, state); err != nil {
			return "", err
		}
		message += " " + nextSentence(s.Kind, state, last+1)
	} else if waiting == 1 {
		message += " 1 more stuck statement of this review waits for the owner."
	} else {
		message += fmt.Sprintf(" %d more stuck statements of this review wait for the owner.", waiting)
	}
	if err := saved(ctx, tx, s); err != nil {
		return "", err
	}
	if err := r.work.TellSprintLead(ctx, tx, s.SprintID, message); err != nil {
		return "", err
	}
	return s.ID, nil
}

// nextSentence tells the lead what comes after a series reached a state.
func nextSentence(kind, state int32, next int) string {
	switch state {
	case stateOpen:
		return fmt.Sprintf("The review goes on with round %d.", next)
	case stateWaiting:
		return fmt.Sprintf("Round %d waits for the owner's approval.", next)
	default:
		if kind == kindPlan {
			return "The plan review has no blocker open."
		}
		return "The review has no blocker or major open."
	}
}

// approve is the owner's answer to a round that waits for approval: the owner approves it, or
// ends the series as accepted, and the lead hears of it.
func (r *Reviews) approve(ctx context.Context, tx *store.Tx, req *webv1.ApproveReviewRoundRequest) (string, error) {
	s, err := r.lockSeries(ctx, tx, req.GetSeriesId())
	if err != nil {
		return "", err
	}
	if s.State != stateWaiting {
		return "", ownerError{code: connect.CodeFailedPrecondition, sentence: "No round of this review waits for your approval."}
	}
	last, _, err := lastRound(ctx, tx, s.ID)
	if err != nil {
		return "", err
	}
	if int(req.GetRound()) != last+1 {
		return "", ownerError{code: connect.CodeFailedPrecondition, sentence: fmt.Sprintf("Round %d waits for your approval.", last+1)}
	}
	words, err := kindWords(ctx, tx, s)
	if err != nil {
		return "", err
	}
	var did, message string
	if req.GetApprove() {
		if _, err := tx.Exec(ctx, "INSERT INTO review_approvals (series_id, round, note) VALUES ($1, $2, $3)",
			s.ID, last+1, req.GetNote()); err != nil {
			return "", err
		}
		if err := setState(ctx, tx, &s, stateOpen); err != nil {
			return "", err
		}
		did = fmt.Sprintf("The owner approved round %d.", last+1)
		message = fmt.Sprintf("The owner approved round %d of %s. Open it with start_review_round.", last+1, words)
	} else {
		if err := setState(ctx, tx, &s, stateAccepted); err != nil {
			return "", err
		}
		did = "The owner ended the review as accepted."
		message = fmt.Sprintf("The owner ended %s as accepted. Stop reviewing it and go on with the work.", words)
	}
	if err := addAnswer(ctx, tx, s.ID, withNote(did, req.GetNote())); err != nil {
		return "", err
	}
	if strings.TrimSpace(req.GetNote()) != "" {
		message += "\n\nThe owner's note: " + req.GetNote()
	}
	if err := saved(ctx, tx, s); err != nil {
		return "", err
	}
	if err := r.work.TellSprintLead(ctx, tx, s.SprintID, message); err != nil {
		return "", err
	}
	return s.ID, nil
}

// checkDecision checks the fields of an owner's decision before the write.
func checkDecision(req *webv1.DecideStatementRequest) error {
	statement := req.GetStatement()
	switch req.GetDecision() {
	case webv1.StatementDecision_STATEMENT_DECISION_KEEP, webv1.StatementDecision_STATEMENT_DECISION_DROP:
		if req.Text != nil {
			return errors.New("Only a change carries a new text.")
		}
	case webv1.StatementDecision_STATEMENT_DECISION_CHANGE:
		if !validText(req.GetText(), maxNewTextBytes) || strings.TrimSpace(req.GetText()) == "" {
			return errors.New("A change needs a nonblank new text of at most 2,048 bytes.")
		}
	default:
		return errors.New("The decision must be keep, change or drop.")
	}
	switch {
	case !statementForm.MatchString(statement):
		return errors.New("The statement is not valid.")
	case !validText(req.GetNote(), maxNoteBytes):
		return errors.New("The note must be text of at most 1,024 bytes.")
	}
	return nil
}
