package reviews

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
)

// listSeries reads every review series of a project, oldest first.
func listSeries(ctx context.Context, q board.Querier, projectID string) ([]*webv1.ReviewSeries, error) {
	rows, err := q.Query(ctx, `
SELECT r.id FROM review_series r JOIN projects p ON p.id = r.project_id AND NOT p.deleted
WHERE r.project_id = $1 ORDER BY r.created_at, r.id`, projectID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	list := make([]*webv1.ReviewSeries, 0, len(ids))
	for _, id := range ids {
		record, found, err := loadSeries(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if found {
			list = append(list, record)
		}
	}
	return list, nil
}

// loadSeries reads one series with its rounds, findings, scores, stuck statements and the owner's
// decisions.
func loadSeries(ctx context.Context, q board.Querier, id string) (*webv1.ReviewSeries, bool, error) {
	s, found, err := scanSeries(q.QueryRow(ctx, "SELECT "+seriesColumns+` FROM review_series r WHERE r.id = $1
AND EXISTS (SELECT FROM projects p WHERE p.id = r.project_id AND NOT p.deleted)`, id))
	if err != nil || !found {
		return nil, false, err
	}
	record := &webv1.ReviewSeries{
		Id: s.ID, ProjectId: s.ProjectID, SprintId: s.SprintID,
		Kind: webv1.ReviewSeriesKind(s.Kind), State: webv1.ReviewSeriesState(s.State),
	}
	rows, err := q.Query(ctx, `
SELECT number, mode, approved_by_owner, scope_change, opened_at, closed_at, plan_bytes FROM review_rounds
WHERE series_id = $1 ORDER BY number`, s.ID)
	if err != nil {
		return nil, false, err
	}
	byNumber := map[uint32]*webv1.ReviewRound{}
	var firstPlanSize uint32
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var round webv1.ReviewRound
		var number, mode int32
		var opened time.Time
		var closed *time.Time
		if err := row.Scan(&number, &mode, &round.ApprovedByOwner, &round.ScopeChange, &opened, &closed, &round.PlanBytes); err != nil {
			return struct{}{}, err
		}
		round.PlanGrowthWarning = planGrew(round.PlanBytes, firstPlanSize)
		if firstPlanSize == 0 {
			firstPlanSize = round.GetPlanBytes()
		}
		round.Number, round.Mode, round.OpenedAt = uint32(number), webv1.ReviewRoundMode(mode), timestamppb.New(opened)
		if closed != nil {
			round.ClosedAt = timestamppb.New(*closed)
		}
		record.Rounds = append(record.Rounds, &round)
		byNumber[round.Number] = &round
		return struct{}{}, nil
	})
	if err != nil {
		return nil, false, err
	}

	rows, err = q.Query(ctx, `
SELECT round, id, review_task_id, statement, severity, risk_score, text, settled, repeats_finding_id FROM review_findings
WHERE series_id = $1 ORDER BY round, number`, s.ID)
	if err != nil {
		return nil, false, err
	}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var round, severity, settled int32
		var risk *int32
		var f webv1.FindingRecord
		var finding webv1.Finding
		if err := row.Scan(&round, &f.Id, &f.ReviewTaskId, &finding.Statement, &severity, &risk, &finding.Text, &settled,
			&f.RepeatsFindingId); err != nil {
			return struct{}{}, err
		}
		finding.Severity = webv1.FindingSeverity(severity)
		if risk != nil {
			finding.RiskScore = proto.Uint32(uint32(*risk))
		}
		f.Finding, f.Settled = &finding, webv1.FindingSeverity(settled)
		if r := byNumber[uint32(round)]; r != nil {
			r.Findings = append(r.Findings, &f)
		}
		return struct{}{}, nil
	})
	if err != nil {
		return nil, false, err
	}

	rows, err = q.Query(ctx, `
SELECT round, statement, points, share_percent, stuck FROM review_scores WHERE series_id = $1
ORDER BY round, points DESC, statement`, s.ID)
	if err != nil {
		return nil, false, err
	}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var round, points, share int32
		var score webv1.StatementScore
		if err := row.Scan(&round, &score.Statement, &points, &share, &score.Stuck); err != nil {
			return struct{}{}, err
		}
		score.Points, score.SharePercent = uint32(points), uint32(share)
		if r := byNumber[uint32(round)]; r != nil {
			r.Scores = append(r.Scores, &score)
		}
		return struct{}{}, nil
	})
	if err != nil {
		return nil, false, err
	}

	rows, err = q.Query(ctx, `
SELECT statement, text, round, reason, decision, new_text, note, decided_at FROM review_stuck WHERE series_id = $1
ORDER BY round, statement`, s.ID)
	if err != nil {
		return nil, false, err
	}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var stuck webv1.StuckStatement
		var round int32
		var decision *int32
		var decided *time.Time
		if err := row.Scan(&stuck.Statement, &stuck.Text, &round, &stuck.Reason, &decision, &stuck.NewText, &stuck.Note,
			&decided); err != nil {
			return struct{}{}, err
		}
		stuck.Round = uint32(round)
		if decision != nil {
			value := webv1.StatementDecision(*decision)
			stuck.Decision = &value
		}
		if decided != nil {
			stuck.DecidedAt = timestamppb.New(*decided)
		}
		record.Stuck = append(record.Stuck, &stuck)
		return struct{}{}, nil
	})
	if err != nil {
		return nil, false, err
	}
	return record, true, nil
}
