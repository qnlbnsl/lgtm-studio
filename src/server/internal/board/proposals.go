package board

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// New additions can wait alongside an agreement. They cannot change any
// part of it, including the screen decision, until the owner acts.
func additionsOnly(req *linkv1.WriteEndResultRequest) bool {
	if req.NextSteps != nil || len(req.RemoveNumbers) != 0 || len(req.Statements) == 0 {
		return false
	}
	for _, spec := range req.Statements {
		if spec.Number != nil || !spec.Proposed {
			return false
		}
	}
	return true
}

func checkRationale(spec *linkv1.StatementSpec) error {
	if !validText(spec.GetFailurePrevented(), 512) || !validText(spec.GetOwnerWork(), 512) {
		return invalid("The failure and the owner's work may each use at most 512 bytes.")
	}
	if spec.GetProposed() && (spec.Exclusion || blank(spec.FailurePrevented) || blank(spec.OwnerWork) || spec.CanDefer == nil) {
		return invalid("An addition needs the failure it prevents, the work for the owner and whether it can wait. Only the owner can exclude it.")
	}
	return nil
}

// A refusal commits the tool transaction. Validate the whole batch before
// changing any statement or incrementing the revision.
func checkScopeEdits(ctx context.Context, q querier, projectID string, statements map[int]statementRow, req *linkv1.WriteEndResultRequest) error {
	excluded := make(map[string]bool)
	proposed := make(map[string]bool)
	key := func(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }
	for _, old := range statements {
		if old.Dropped {
			excluded[key(old.Text)] = true
		}
		if old.Proposed {
			proposed[key(old.Text)] = true
		}
	}
	var edits []uint32
	for _, spec := range req.Statements {
		if spec.Proposed {
			proposed[key(spec.Text)] = true
			if spec.Number != nil {
				edits = append(edits, *spec.Number)
			}
		}
	}
	for _, number := range req.RemoveNumbers {
		if statements[int(number)].Dropped {
			return invalid("A lead cannot remove an owner's exclusion.")
		}
	}
	for _, spec := range req.Statements {
		old := statements[int(spec.GetNumber())]
		if old.Dropped || excluded[key(spec.Text)] {
			return invalid("The owner excluded this work. Keep the exclusion.")
		}
		if !spec.Proposed && (old.Proposed || proposed[key(spec.Text)]) {
			return invalid("A proposal cannot be rewritten as an owner request.")
		}
	}
	if len(edits) != 0 {
		var linked bool
		if err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM sprints s JOIN end_result_statements e ON e.project_id = s.project_id
    WHERE s.project_id = $1 AND e.number = ANY($2) AND e.number = ANY(s.statements))`,
			projectID, statementNumbers(edits)).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return invalid("A sprint already delivers this statement. Write the new proposal separately.")
		}
	}
	return nil
}

// Each decision applies only to the proposal the owner read at this revision.
// A missing list on an older website cannot approve a pending proposal.
func decideAdditions(ctx context.Context, tx *store.Tx, req *webv1.AgreeEndResultRequest, agreed bool) error {
	statements, err := readStatements(ctx, tx, req.ProjectId)
	if err != nil {
		return err
	}
	pending := make(map[uint32]bool)
	for _, s := range statements {
		if s.Pending {
			pending[uint32(s.Number)] = true
		}
	}
	if agreed && len(pending) == 0 {
		return ownerError{codeFailedPrecondition, "The end result is agreed already."}
	}
	for _, numbers := range [][]uint32{req.AcceptNumbers, req.DropNumbers} {
		for _, n := range numbers {
			if !pending[n] {
				return ownerError{codeInvalidArgument, "Decide each pending proposal exactly once."}
			}
			delete(pending, n)
		}
	}
	if len(pending) != 0 {
		return ownerError{codeFailedPrecondition, "Accept or drop every pending proposal before agreeing."}
	}
	for i, numbers := range [][]uint32{req.AcceptNumbers, req.DropNumbers} {
		if len(numbers) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO proposal_decisions (project_id, number, revision, dropped, text, failure_prevented, owner_work, can_defer)
SELECT project_id, number, $3, $4, text, failure_prevented, owner_work, can_defer
FROM end_result_statements WHERE project_id = $1 AND number = ANY($2)`,
			req.ProjectId, statementNumbers(numbers), int(req.Revision), i == 1); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE end_result_statements SET pending = false, dropped_by_owner = $3, exclusion = $3
WHERE project_id = $1 AND number = ANY($2)`, req.ProjectId, statementNumbers(numbers), i == 1); err != nil {
			return err
		}
	}
	return nil
}

func decisionWords(req *webv1.AgreeEndResultRequest) string {
	var b strings.Builder
	for i, numbers := range [][]uint32{req.AcceptNumbers, req.DropNumbers} {
		if len(numbers) == 0 {
			continue
		}
		if i == 0 {
			b.WriteString(". The owner accepted")
		} else {
			b.WriteString(". The owner excluded")
		}
		for _, n := range numbers {
			if b.Len() > 2048 {
				return b.String() + " and more. Read the full decisions with read_task and scope_after set to zero"
			}
			fmt.Fprintf(&b, " E%d", n)
		}
	}
	return b.String()
}

// Read current scope from the task's project on every request. A scope-only
// page keeps even the longest task reply below the link's message limit.
func scopePage(ctx context.Context, q querier, projectID string, after uint32) (*linkv1.ReadTaskResult, error) {
	rows, err := q.Query(ctx, `
SELECT number, text, proposed, pending, exclusion, dropped_by_owner, failure_prevented, owner_work, can_defer
FROM end_result_statements WHERE project_id = $1 AND NOT removed AND number > $2::bigint
ORDER BY number LIMIT 33`, projectID, int64(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var b strings.Builder
	var last uint32
	page := &linkv1.ReadTaskResult{}
	for i := 0; rows.Next(); i++ {
		var s webv1.Statement
		if err := rows.Scan(&s.Number, &s.Text, &s.Proposed, &s.Pending, &s.Exclusion, &s.DroppedByOwner, &s.FailurePrevented, &s.OwnerWork, &s.CanDefer); err != nil {
			return nil, err
		}
		label := "requested"
		switch {
		case s.DroppedByOwner:
			label = "excluded by owner"
		case s.Exclusion:
			label = "excluded"
		case s.Pending:
			label = "proposed, awaiting approval"
		case s.Proposed:
			label = "approved proposal"
		}
		line := fmt.Sprintf("E%d (%s) %q", s.Number, label, s.Text)
		if s.FailurePrevented != "" {
			line += fmt.Sprintf(" Prevents %q.", s.FailurePrevented)
		}
		if s.OwnerWork != "" {
			line += fmt.Sprintf(" Owner work %q.", s.OwnerWork)
		}
		if s.CanDefer != nil {
			line += " Can defer " + strconv.FormatBool(*s.CanDefer) + "."
		}
		if i == 32 || (last != 0 && b.Len()+len(line) > 8192) {
			page.NextScopeAfter = &last
			break
		}
		b.WriteString(line + "\n")
		last = s.Number
	}
	page.Scope = new(b.String())
	return page, rows.Err()
}
