package actions

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const fullRunTrendWeeks = 12

// GetRepositoryFullRunTrend counts the retained full runs recorded by projects in a repository.
func (p *Part) GetRepositoryFullRunTrend(ctx context.Context, req *connect.Request[lgtmv1.GetRepositoryFullRunTrendRequest]) (*connect.Response[lgtmv1.GetRepositoryFullRunTrendResponse], error) {
	id := req.Msg.GetRepositoryId()
	if !validIdentifier(id) {
		return nil, publicError(errInvalid)
	}
	now := p.limits.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	monday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	first := monday.AddDate(0, 0, -7*(fullRunTrendWeeks-1))
	weeks := make([]*lgtmv1.FullRunWeek, fullRunTrendWeeks)
	for i := range weeks {
		weeks[i] = &lgtmv1.FullRunWeek{Start: timestamppb.New(first.AddDate(0, 0, 7*i))}
	}
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM repositories WHERE id = $1)", id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errNoPlace
		}
		rows, err := tx.Query(ctx, `
SELECT date_trunc('week', ended_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS week,
       count(*), count(*) FILTER (WHERE state = $5)
FROM action_runs
WHERE repository_id = $1 AND ended_at >= $2 AND ended_at <= $3
  AND role = $4 AND state IN ($5, $6, $7)
GROUP BY week`, id, first, now, int16(lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN),
			int16(lgtmv1.RunState_RUN_STATE_PASSED), int16(lgtmv1.RunState_RUN_STATE_FAILED), int16(lgtmv1.RunState_RUN_STATE_ERRORED))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var start time.Time
			var finished, passed uint32
			if err := rows.Scan(&start, &finished, &passed); err != nil {
				return err
			}
			week := weeks[int(start.Sub(first)/(7*24*time.Hour))]
			week.Finished, week.Passed = finished, passed
		}
		return rows.Err()
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.GetRepositoryFullRunTrendResponse{Weeks: weeks}), nil
}
