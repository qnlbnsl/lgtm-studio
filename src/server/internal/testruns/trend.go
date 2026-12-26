package testruns

import (
	"context"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// GetTestTrend reads the 30 newest finished all-scope runs that ran the selected suite.
func (p *Part) GetTestTrend(ctx context.Context, req *connect.Request[lgtmv1.GetTestTrendRequest]) (*connect.Response[lgtmv1.GetTestTrendResponse], error) {
	suite := req.Msg.GetSuiteKey()
	if !validPlace(req.Msg.GetRepositoryId(), req.Msg.GetProjectId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	if !link.TestSuiteKey.MatchString(suite) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSuite)
	}
	response := &lgtmv1.GetTestTrendResponse{}
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		repository, err := placeOf(ctx, tx, req.Msg.GetRepositoryId(), req.Msg.GetProjectId())
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT r.id, r.finished_at, r.started_at, sum(l.archived_test_ms)::bigint, array_agg(l.state)
FROM test_runs r JOIN test_legs l ON l.run_id = r.id
WHERE r.repository_id = $1 AND r.scope = 2 AND r.finished_at IS NOT NULL AND l.suite_key = $2
GROUP BY r.id
HAVING bool_or(l.state IN ('passed', 'failed', 'over_budget', 'errored') AND
              EXISTS (SELECT FROM test_jobs j WHERE j.run_id = l.run_id AND j.suite_key = l.suite_key
                        AND j.os = l.os AND j.sent_at IS NOT NULL))
ORDER BY r.finished_at DESC, r.id DESC LIMIT 30`, repository, suite)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			point := &lgtmv1.TestTrendPoint{}
			var finished, started time.Time
			var states []string
			if err := rows.Scan(&point.RunId, &finished, &started, &point.TestMilliseconds, &states); err != nil {
				return err
			}
			point.FinishedAt = timestamppb.New(finished)
			point.WallMilliseconds = uint64(max(0, finished.Sub(started).Milliseconds()))
			for _, state := range runOutcomeOrder {
				if slices.Contains(states, state) {
					point.State = legState(state)
					break
				}
			}
			response.Points = append(response.Points, point)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}
