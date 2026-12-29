package board

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// An amendment is an explicit replacement, never an inference from arbitrary
// chat, evidence, or text that happens to mention another statement.
var amendment = regexp.MustCompile(`(?i)^amend statement ([1-9][0-9]*):[[:space:]]*\S`)

func amendmentTarget(text string) int {
	match := amendment.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0
	}
	n, _ := strconv.Atoi(match[1])
	return n
}

func checkImportAmendment(text string, proposed, agreed bool, items map[int]statementRow) error {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "amend statement") {
		return nil
	}
	target := items[amendmentTarget(text)]
	if !agreed || !proposed || target.Number == 0 || target.Removed || target.Pending || target.Exclusion || amendmentTarget(target.Text) != 0 {
		return invalid("Use a new proposal beginning Amend statement N: with the existing deliverable number and the complete revised requirement.")
	}
	return nil
}

// Called after decideAdditions. Only proposals the owner actually accepted
// replace a goal. The original text and every decision stay in the end result.
func importItems(items map[int]statementRow) (map[int][]int32, error) {
	links := map[int][]int32{}
	var amendments []int
	for n, item := range items {
		if !item.Proposed || item.Pending || item.Removed || item.Dropped || item.Exclusion || amendmentTarget(item.Text) == 0 {
			continue
		}
		amendments = append(amendments, n)
	}
	sort.Ints(amendments)
	for _, n := range amendments {
		item := items[n]
		target := amendmentTarget(item.Text)
		original, ok := items[target]
		if !ok || original.Removed || original.Pending || original.Exclusion || original.Dropped || target >= n || amendmentTarget(original.Text) != 0 {
			return nil, importProblem("Restore the original deliverable before applying an amendment.")
		}
		if len(links[target]) == 0 {
			links[target] = []int32{int32(target)}
		}
		links[target] = append(links[target], int32(n))
		if len(links[target]) > maxSprintStatements {
			return nil, importProblem("This deliverable has too many amendments.")
		}
		_, replacement, _ := strings.Cut(item.Text, ":")
		original.Text = fmt.Sprintf("Owner-approved revision (statement %d replaces statement %d).\n%s", n, target, strings.TrimSpace(replacement))
		items[target] = original
		delete(items, n)
	}
	return links, nil
}

const retryAuthorized = "The owner allowed one more fix and review with the existing requirements."

func ImportRetry(text string) bool { return text == retryAuthorized }

// A missing checklist or observation is a verification retry, never a scored repair.
const IncompleteReview = "Incomplete verification. "

const importPaused = "Independent review paused. "

// This is a verification hold, not an owner decision or a product verdict.
// Keep the incomplete prefix so it never consumes an authorized repair.
const verificationHold = IncompleteReview + "Verification stalled. "

// Only parse the server's own browser checklist heading. A reviewer cannot
// extend the retry budget by changing the wording of a malformed answer.
func remainingChecks(text string) (int, int, bool) {
	var revision, count int
	n, err := fmt.Sscanf(text, IncompleteReview+"Missing browser observations for revision %d (%d remaining).", &revision, &count)
	return revision, count, n == 2 && err == nil
}

// Stop a loop without discarding a submission. Progress resets the bound.
// The caller only supplies outputs from this submission, newest first.
func verificationStalled(current string, previous []string) bool {
	attempts := 1
	rev, remaining, checklist := remainingChecks(current)
	for _, old := range previous {
		if !strings.HasPrefix(old, IncompleteReview) || strings.HasPrefix(old, verificationHold) {
			break
		}
		if prev, n, ok := remainingChecks(old); ok && checklist && prev == rev && n > remaining {
			return false
		}
		if old == current {
			return true
		}
		attempts++
		if attempts >= 3 {
			return true
		}
	}
	return false
}

func verificationHistory(ctx context.Context, q querier, id string, submission int) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT text FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='verify' AND number>$2 ORDER BY number DESC LIMIT 2`, id, submission)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Only the server records verify outputs. An approved change to this specific
// requirement restarts the escalation count. A replacement worker inherits the history.
func importReviewPause(ctx context.Context, q querier, id string, w *webv1.Workflow, finding string) (bool, error) {
	rows, err := q.Query(ctx, `SELECT text FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='verify'
 AND number>coalesce((SELECT max(number) FROM sprint_outputs WHERE sprint_id=$1 AND by_owner),0) ORDER BY number DESC`, id)
	if err != nil {
		return false, err
	}
	previous, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, err
	}
	if finding == "" && len(previous) > 0 {
		if strings.HasPrefix(previous[0], importPaused) {
			return true, nil
		}
		// Once scoring is active, only its explicit pause blocks the next round.
		var scored bool
		if err := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM review_series WHERE sprint_id=$1 AND kind=2)", id).Scan(&scored); err != nil {
			return false, err
		}
		if scored {
			return false, nil
		}
	}
	limit := int(w.GetSettings().GetStuckRounds())
	if limit < 1 {
		limit = 3
	}
	var single bool
	if workflow.Phase(w, "paused") != nil {
		if err := q.QueryRow(ctx, `SELECT coalesce((SELECT phase_id='paused' AND text=$2 FROM sprint_outputs WHERE sprint_id=$1 AND by_owner ORDER BY number DESC LIMIT 1),false)`, id, retryAuthorized).Scan(&single); err != nil {
			return false, err
		}
		if single {
			limit = 1
		}
	}
	rounds := 0
	if finding != "" {
		rounds++
	}
	for _, old := range previous {
		if strings.HasPrefix(old, IncompleteReview) {
			continue
		}
		if strings.HasPrefix(old, "Independent review passed") {
			break
		}
		if strings.HasPrefix(old, importPaused) || (finding != "" && strings.Join(strings.Fields(old), " ") == strings.Join(strings.Fields(finding), " ")) {
			return true, nil
		}
		rounds++
	}
	return rounds >= limit, nil
}

const resolveVerification = " Keep this submission. Resolve the verification issue before retrying."

// StalledVerification tells the lead of a sprint which failure stopped its verification
// and who resolves it. It is empty when the newest verification did not stall.
func StalledVerification(ctx context.Context, q querier, sprint string) (string, error) {
	var text string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='verify' ORDER BY number DESC LIMIT 1),'')`, sprint).Scan(&text)
	if err != nil || !strings.HasPrefix(text, verificationHold) {
		return "", err
	}
	return " " + cut(text, 1024) + resolveVerification, nil
}

// ReviewOnHold reports a review that waits for a person. A sweep cannot override
// that decision. A stalled verification is not one, because the lead resolves it.
func ReviewOnHold(ctx context.Context, q querier, sprint string) (bool, error) {
	var held bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sprint_outputs o WHERE o.sprint_id=$1 AND o.phase_id='verify'
 AND o.number=(SELECT max(x.number) FROM sprint_outputs x WHERE x.sprint_id=$1)
 AND o.text LIKE $2)`, sprint, importPaused+"%").Scan(&held)
	return held, err
}
