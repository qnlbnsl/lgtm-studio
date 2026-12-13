package testruns

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var errNoFullRunDue = store.NewDomainError("This project has no pending base merge that needs a full run.")

// The schedule survives restarts. All replicas read the same database clock,
// approval, waiting merge and run history. Check the due time again after
// acquiring the checkout machine lock before creating a run.
func (p *Part) scheduleFullRuns(ctx context.Context) error {
	type candidate struct{ repository, project string }
	var due []candidate
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT d.repository_id, d.definition, d.sha256, r.main_branch,
       ARRAY(SELECT p.id FROM projects p JOIN project_merges m ON m.project_id = p.id
             WHERE p.repository_id = r.id AND NOT p.archived AND NOT p.deleted
               AND m.state = 'waiting' AND m.target = r.main_branch AND NOT m.approved)
FROM test_definitions d JOIN repositories r ON r.id = d.repository_id
ORDER BY d.repository_id`)
		if err != nil {
			return err
		}
		type repo struct {
			ID, Text string
			Hash     []byte
			Base     string
			Projects []string
		}
		repos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[repo])
		if err != nil {
			return err
		}
		for _, r := range repos {
			approved := approvedDefinition{Text: r.Text, SHA256: r.Hash}
			for _, project := range append(r.Projects, "") {
				_, err := dueBranch(ctx, tx, r.ID, project, r.Base, approved, true)
				if errors.Is(err, errNoFullRunDue) {
					continue
				}
				if err != nil {
					return err
				}
				due = append(due, candidate{r.ID, project})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var firstErr error
	for _, c := range due {
		err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := p.queueOwnerRun(ctx, tx, c.repository, nil, c.project, true)
			return err
		})
		if err != nil && !errors.Is(err, errMainCheckoutOffline) && !errors.Is(err, errNoFullRunDue) &&
			!errors.Is(err, errNoRepository) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func dueBranch(ctx context.Context, q machines.Querier, repositoryID, projectID, base string, approved approvedDefinition, automatic bool) (string, error) {
	definition, err := ParseDefinition(approved.Text)
	if err != nil || base == "" {
		return "", errNoFullRunDue
	}
	switch {
	case projectID == "" && definition.FullRun == "scheduled":
		var due bool
		err := q.QueryRow(ctx, `
SELECT d.approved_at <= clock_timestamp() - make_interval(hours => $4)
   AND NOT EXISTS (SELECT FROM test_runs t WHERE t.repository_id = d.repository_id
     AND t.full_branch = $2 AND t.project_id IS NULL AND t.class = 'full' AND t.scope = 2
     AND cardinality(t.requested_suites) = 0
     AND (t.finished_at IS NULL OR t.created_at > clock_timestamp() - make_interval(hours => $4)))
FROM test_definitions d WHERE d.repository_id = $1 AND d.sha256 = $3`,
			repositoryID, base, approved.SHA256, definition.IntervalHours).Scan(&due)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if due {
			return base, nil
		}
	case projectID != "" && definition.FullRun == "before_merge":
		var branch string
		err := q.QueryRow(ctx, `
SELECT p.branch FROM projects p JOIN project_merges m ON m.project_id = p.id
WHERE p.id = $1 AND p.repository_id = $2 AND NOT p.deleted AND NOT p.archived
  AND p.branch IS NOT NULL AND p.merge_target = $3 AND m.target = $3
  AND m.state = 'waiting' AND NOT m.approved
  AND NOT EXISTS (SELECT FROM test_runs t WHERE t.project_id = p.id AND t.repository_id = p.repository_id
      AND t.full_branch = p.branch AND t.class = 'full' AND t.scope = 2
      AND t.created_at >= m.requested_at AND t.definition_sha256 = $4
      AND (t.finished_at IS NULL OR $5))`,
			projectID, repositoryID, base, approved.SHA256, automatic).Scan(&branch)
		if err == nil {
			return branch, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	return "", errNoFullRunDue
}
