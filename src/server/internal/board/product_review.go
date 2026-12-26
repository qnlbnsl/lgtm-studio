package board

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// ProductCandidate binds the review to this sprint's work and constraints.
// Review assignments are evidence about the work. Adding another reviewer
// must not change the candidate that the reviewers are checking.
func ProductCandidate(ctx context.Context, q Querier, sprintID string) ([]byte, error) {
	h := sha256.New()
	encode := json.NewEncoder(h)
	var goal, plan, path string
	if err := q.QueryRow(ctx, "SELECT goal, plan, coalesce(plan_path,'') FROM sprints WHERE id=$1", sprintID).Scan(&goal, &plan, &path); err != nil {
		return nil, err
	}
	if err := encode.Encode([]string{sprintID, goal, plan, path}); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
SELECT e.number, e.revision, e.exclusion, e.text
FROM sprints s JOIN end_result_statements e ON e.project_id = s.project_id
WHERE s.id = $1 AND NOT e.removed AND (e.exclusion OR e.number = ANY(s.statements))
ORDER BY e.number`, sprintID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var number, revision int
		var exclusion bool
		var text string
		if err := rows.Scan(&number, &revision, &exclusion, &text); err != nil {
			return nil, err
		}
		if err := encode.Encode([]any{number, revision, exclusion, text}); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.Query(ctx, `
SELECT id, last_event_number, state, done_when, coalesce(commit,''), files_changed
FROM tasks WHERE sprint_id=$1 AND kind<>3 ORDER BY number`, sprintID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state, doneWhen, commit string
		var event int
		var files []string
		if err := rows.Scan(&id, &event, &state, &doneWhen, &commit, &files); err != nil {
			return nil, err
		}
		if err := encode.Encode([]any{id, event, state, doneWhen, commit, files}); err != nil {
			return nil, err
		}
	}
	return h.Sum(nil), rows.Err()
}

// ProductReviewCurrent reports a verified result. A separate owner decision
// to stop reviewing permits handover but does not supply a passing verdict.
func ProductReviewCurrent(ctx context.Context, q Querier, sprintID string) (bool, error) {
	holds, err := reviewHolds(ctx, q, []string{sprintID})
	if err != nil || holds[sprintID].stale {
		return false, err
	}
	var clean bool
	err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM review_series WHERE sprint_id=$1 AND kind=2 AND state=2)", sprintID).Scan(&clean)
	return clean, err
}

// A new agreement can supersede completed work. Keep that history, but
// credit only sprints that still match their work and the agreed statements.
func projectCompletionHold(ctx context.Context, q querier, stage stageRow) (string, error) {
	if !stage.Agreed {
		return "Agree the end result before completing the project.", nil
	}
	statements, err := readStatements(ctx, q, stage.ProjectID)
	if err != nil {
		return "", err
	}
	required := map[int]bool{}
	for _, s := range statements {
		if !s.Removed && !s.Exclusion && !s.Dropped {
			if s.Pending {
				return "Agree the end result and resolve pending proposals before completing the project.", nil
			}
			required[s.Number] = true
		}
	}
	rows, err := q.Query(ctx, `
SELECT s.id, s.number, s.lane, s.statements, s.accepted_sha256, s.workflow_sha256,
       EXISTS (SELECT 1 FROM tasks t WHERE t.sprint_id=s.id AND t.state NOT IN ('done','dropped'))
FROM sprints s WHERE s.project_id=$1 ORDER BY s.number`, stage.ProjectID)
	if err != nil {
		return "", err
	}
	type delivery struct {
		ID                 string
		Number, Lane       int
		Statements         []int32
		Accepted, Workflow []byte
		Unfinished         bool
	}
	sprints, err := pgx.CollectRows(rows, pgx.RowToStructByPos[delivery])
	if err != nil {
		return "", err
	}
	for _, s := range sprints {
		if s.Lane != int(webv1.SprintLane_SPRINT_LANE_DONE) || s.Unfinished {
			return fmt.Sprintf("Finish sprint %d and its tasks before completing the project.", s.Number), nil
		}
		if s.Accepted == nil {
			continue
		}
		w, err := workflow.Kept(ctx, q, s.Workflow)
		if err != nil {
			return "", err
		}
		if reason, err := testEvidence(ctx, q, w, s.ID); err != nil || reason != "" {
			return reason, err
		}
		// A later agreement takes credit only from the statements that it changed.
		unanswered, err := unansweredStatements(ctx, q, s.ID)
		if err != nil {
			return "", err
		}
		for _, n := range s.Statements {
			if !slices.Contains(unanswered, int(n)) {
				delete(required, int(n))
			}
		}
	}
	first := 0
	for number := range required {
		if first == 0 || number < first {
			first = number
		}
	}
	if first != 0 {
		return fmt.Sprintf("Statement E%d needs a completed sprint that covers its current wording.", first), nil
	}
	return "", nil
}

// The brief, verdict and sprint watch derive the same checks. The keys of
// shared requirements do not change when a second sprint delivers them.
func productChecks(s *webv1.Sprint, scope map[int]statementRow, index *strings.Builder) []*acceptance.Check {
	var checks []*acceptance.Check
	for _, n := range s.Statements {
		st, ok := scope[int(n)]
		if !ok || st.Removed || st.Dropped || st.Pending || st.Exclusion {
			continue
		}
		key := fmt.Sprintf("%s/E%d/%d", s.ProjectId, n, st.Revision)
		group := acceptance.Checks(key, st.Text, "")
		if index != nil {
			fmt.Fprintf(index, "E%d", n)
			for _, c := range group {
				index.WriteString(" " + c.Id)
			}
			index.WriteByte('\n')
		}
		checks = append(checks, group...)
	}
	if len(checks) == 0 {
		return acceptance.Checks("sprint/"+s.Id, s.Goal, s.Name)
	}
	return checks
}

func productAssignments(ctx context.Context, q querier, sprintID string, index *strings.Builder) ([]*acceptance.Check, error) {
	s := &webv1.Sprint{Id: sprintID}
	var numbers []int32
	if err := q.QueryRow(ctx, "SELECT project_id,goal,statements FROM sprints WHERE id=$1", sprintID).Scan(&s.ProjectId, &s.Goal, &numbers); err != nil {
		return nil, err
	}
	for _, number := range numbers {
		s.Statements = append(s.Statements, uint32(number))
	}
	scope, err := readStatements(ctx, q, s.ProjectId)
	if err != nil {
		return nil, err
	}
	return productChecks(s, scope, index), nil
}

func productReviewInstructions(ctx context.Context, q querier, taskID string) (string, error) {
	var sprintID string
	err := q.QueryRow(ctx, `
SELECT t.sprint_id FROM tasks t JOIN review_series r ON r.id=t.series_id WHERE t.id=$1 AND r.kind=2`, taskID).Scan(&sprintID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var index strings.Builder
	checks, err := productAssignments(ctx, q, sprintID, &index)
	if err != nil {
		return "", err
	}
	// Keep the identifiers available even if the full wording exceeds
	// the opening message. The reviewer can read all pages of the scope.
	text := acceptance.Instructions(checks)
	if len(text) > 8192 && index.Len() > 0 {
		text = "\nRead the complete statements with read_task, starting at scope_after 0 and following each next page. Verify each statement's checks in order. On a pass, give one summary line per check as " + acceptance.Format + ", with a specific observed result in place of the placeholder.\n" + index.String()
	}
	return text, nil
}

// CheckProductCapacity prevents opening a round when even the shortest
// valid evidence for all its checks cannot fit into a single task summary.
func CheckProductCapacity(ctx context.Context, q Querier, sprintID string) error {
	checks, err := productAssignments(ctx, q, sprintID, nil)
	if err != nil {
		return err
	}
	minimum := 0
	for _, c := range checks {
		minimum += len(c.Id) + len(":12345678\n")
	}
	if minimum-1 > maxSummaryBytes {
		return invalid("Split the statements across sprints before starting product review. Their required evidence exceeds the summary limit.")
	}
	return nil
}

// CheckProductPass validates the evidence before a reviewer receives completion credit.
func CheckProductPass(ctx context.Context, q Querier, sprintID, summary string) error {
	checks, err := productAssignments(ctx, q, sprintID, nil)
	if err != nil {
		return err
	}
	if err := productEvidence(checks, summary); err != nil {
		return invalid(evidenceRefusal(err))
	}
	return nil
}

// evidenceRefusal tells a reviewer how to complete the evidence of a pass at the next try.
func evidenceRefusal(err error) string {
	return "A pass needs one line per assigned check in the summary, in the format " + acceptance.Format +
		" with a specific result on the same line. Other lines are allowed. " + err.Error() + "."
}

// productEvidence takes the evidence of a product review. A sprint with a single check may have a
// verdict in plain prose from before the checks had identifiers. The review of a single task has no
// such exception. A stale keyed result is no prose, and neither is a text that only names the
// verdict, the grade or the flags.
func productEvidence(checks []*acceptance.Check, summary string) error {
	if len(checks) != 1 || acceptance.Keyed(summary) {
		return acceptance.Evidence(checks, summary)
	}
	summary = strings.TrimSpace(summary)
	var said []string
	for line := range strings.Lines(summary) {
		if !onlyVerdict(line) {
			said = append(said, strings.TrimSpace(line))
		}
	}
	if acceptance.Vague(cut(strings.Join(said, "\n"), 2048)) {
		return errors.New("Give the observed result of check " + checks[0].Id)
	}
	checks[0].Evidence = cut(summary, 2048)
	return nil
}

var verdictWord = regexp.MustCompile(`^(?i:verdict|grade|score|flags?|review|result|outcome|pass(?:ed)?|changes|complete|none|no|out|of|the|is|[0-9]+)$`)

// onlyVerdict reports whether a line names nothing but a verdict, a grade or flags.
func onlyVerdict(line string) bool {
	return !slices.ContainsFunc(strings.FieldsFunc(line, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }),
		func(word string) bool { return !verdictWord.MatchString(word) })
}

// Display the first dissenting verdict ahead of any passes. All assignments
// and their full summaries remain available on the review tasks.
func displayProductReview(ctx context.Context, q querier, sprint *webv1.Sprint) error {
	var state, round, verdict int
	var digest []byte
	var summary, reviewer string
	err := q.QueryRow(ctx, `
SELECT s.state, r.number, r.candidate_sha256, coalesce(t.verdict,0),
       coalesce(t.summary,''), coalesce(t.completed_by_agent_id,'')
FROM review_series s JOIN review_rounds r ON r.series_id=s.id
LEFT JOIN tasks t ON t.series_id=s.id AND t.round=r.number AND t.state='done'
WHERE s.sprint_id=$1 AND s.kind=2
ORDER BY r.number DESC, t.verdict DESC, t.number LIMIT 1`, sprint.Id).Scan(&state, &round, &digest, &verdict, &summary, &reviewer)
	checks := sprint.Acceptance
	if errors.Is(err, pgx.ErrNoRows) {
		if sprint.PhaseId == "done" {
			acceptance.Set(checks, "legacy", "", "")
			settings, err := sprintSettings(ctx, q, sprint.Id)
			if err != nil {
				return err
			}
			if !settings.GetAgentReview() {
				for _, c := range checks {
					c.Evidence = "Agent review was disabled for this sprint."
				}
			}
		} else if sprint.PhaseId == "review" {
			acceptance.Set(checks, "verifying", "", "")
		}
		return nil
	}
	if err != nil {
		return err
	}
	candidate := fmt.Sprintf("%x", digest)
	current, err := ProductCandidate(ctx, q, sprint.Id)
	if err != nil {
		return err
	}
	status, reason := "verifying", fmt.Sprintf("Product review round %d is in progress.", round)
	switch {
	case !bytes.Equal(current, digest):
		status, reason = "pending", "The sprint changed. Repeat the product review on the current work."
	case state == int(webv1.ReviewSeriesState_REVIEW_SERIES_STATE_ACCEPTED):
		status, reason = "legacy", "The owner ended the review without a passing verdict."
	case state == int(webv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN) && verdict == 1 && reviewer != "" && productEvidence(checks, summary) == nil:
		acceptance.Set(checks, "verified", reviewer, candidate)
		return nil
	case state == int(webv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK) || state == int(webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL):
		status, reason = "blocked", "Product review is waiting for a decision."
	case verdict == 2:
		status, reason = "repairing", cut(summary, 2048)
	}
	acceptance.Set(checks, status, reviewer, candidate)
	for _, c := range checks {
		c.Evidence = reason
	}
	return nil
}
