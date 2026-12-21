package actions

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRepositoryFullRunTrendCountsFinishedProjectRunsByWeek(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	monday := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id,
    checkout_path, role, starter, state, created_at, ended_at)
SELECT '0190a000-0000-7000-8000-' || lpad(n::text, 12, '0'), project, repo, $1, 'Full run',
    $2, 'work', $3, '/work/tree', role, 'owner', state, $4::timestamptz - interval '10 days', ended
FROM (VALUES
    (1, 'p1', 'r1', 2, 3, $4::timestamptz),
    (2, 'p2', 'r1', 2, 4, $4 - interval '1 second'),
    (3, 'p2', 'r1', 2, 6, $4 - interval '1 day'),
    (4, 'p2', 'r1', 2, 5, $4),
    (5, 'p1', 'r1', 1, 3, $4),
    (6, 'p3', 'r2', 2, 3, $4),
    (7, 'p1', 'r1', 2, 3, $4 - interval '78 days'),
    (8, 'p1', 'r1', 2, 1, NULL),
    (9, NULL, 'r1', 0, 3, $4)
) as fixture(n, project, repo, role, state, ended)`, fullPath, headOne, desk, monday)
		return err
	})
	f.step(err)
	reply, err := f.part.GetRepositoryFullRunTrend(t.Context(), connect.NewRequest(&lgtmv1.GetRepositoryFullRunTrendRequest{RepositoryId: "r1"}))
	f.step(err)
	weeks := reply.Msg.GetWeeks()
	if len(weeks) != 12 {
		t.Fatalf("Got %d weeks, want 12.", len(weeks))
	}
	for i, week := range weeks {
		var finished, passed uint32
		if i == 10 {
			finished = 2
		} else if i == 11 {
			finished, passed = 1, 1
		}
		if !week.GetStart().AsTime().Equal(monday.AddDate(0, 0, (i-11)*7)) || week.GetFinished() != finished || week.GetPassed() != passed {
			t.Errorf("Week %d is %v, want %d finished and %d passed.", i, week, finished, passed)
		}
	}
	_, err = f.part.GetRepositoryFullRunTrend(t.Context(), connect.NewRequest(&lgtmv1.GetRepositoryFullRunTrendRequest{RepositoryId: "unknown"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("The missing repository returned %v.", err)
	}
}
