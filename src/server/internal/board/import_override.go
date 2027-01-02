package board

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// OverrideImportFinding records one owner decision. Only a later delivery
// check can ask the runner to apply it to a reviewed candidate.
func (s *Service) OverrideImportFinding(ctx context.Context, req *connect.Request[web.OverrideImportFindingRequest]) (*connect.Response[web.OverrideImportFindingResponse], error) {
	m := req.Msg
	if !validID(m.ProjectId) {
		return nil, errInvalidID
	}
	for _, id := range []string{m.Manifest, m.AssignmentId, m.FindingId} {
		if strings.TrimSpace(id) == "" || strings.ContainsRune(id, '\x00') {
			return nil, errInvalidID
		}
	}
	if strings.TrimSpace(m.Reason) == "" || len(m.Reason) > 1000 || strings.ContainsRune(m.Reason, '\x00') {
		return nil, publicError(codeInvalidArgument, "Give a reason of at most 1,000 bytes.")
	}
	_, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceOverrideImportFindingProcedure, m, func(ctx context.Context, tx *store.Tx) (string, error) {
		p, found, err := s.board.lockProject(ctx, tx, m.ProjectId, false)
		if err != nil {
			return "", err
		}
		if !found || !p.Import {
			return "", importProblem("The import was not found.")
		}
		return p.ID, recordFindingOverride(ctx, tx, m)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&web.OverrideImportFindingResponse{}), nil
}

func recordFindingOverride(ctx context.Context, tx *store.Tx, m *web.OverrideImportFindingRequest) error {
	var pending []byte
	err := tx.QueryRow(ctx, `SELECT c.pending FROM import_candidate_reviews c JOIN projects p ON p.id=c.project_id
 JOIN project_stages ps ON ps.project_id=p.id
 WHERE c.project_id=$1 AND c.manifest=$2 AND c.verdict='' AND c.problem<>'' AND length(c.review)>0
 AND ps.phase_id='import' AND p.import_status=$3 AND NOT p.archived AND NOT p.deleted AND NOT p.import_end_requested
 FOR UPDATE OF c`, m.ProjectId, m.Manifest, int32(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&pending)
	stale := importProblem("The finding is no longer open on this candidate. Refresh the review.")
	if errors.Is(err, pgx.ErrNoRows) {
		return stale
	}
	if err != nil {
		return err
	}
	var progress link.ImportReviewProgress
	if proto.Unmarshal(pending, &progress) != nil || progress.Manifest != m.Manifest || len(progress.Assignments) > 0 {
		return stale
	}
	for _, a := range progress.Summaries {
		if a.AssignmentId != m.AssignmentId || a.Approved || a.Overridden || len(a.Findings) != len(a.FindingIds) {
			continue
		}
		for i, id := range a.FindingIds {
			if id != m.FindingId || strings.TrimSpace(a.Findings[i]) == "" {
				continue
			}
			tag, err := tx.Exec(ctx, `INSERT INTO import_finding_overrides(project_id,manifest,assignment_id,finding_id,finding,reason,recorded_at)
 VALUES($1,$2,$3,$4,$5,$6,now()) ON CONFLICT DO NOTHING`, m.ProjectId, m.Manifest, m.AssignmentId, id, a.Findings[i], m.Reason)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return stale
			}
			return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: m.ProjectId, Change: store.Saved})
		}
	}
	return stale
}

func findingOverrides(ctx context.Context, q querier, project string, out *web.GetImportProgressResponse) error {
	rows, err := q.Query(ctx, `SELECT manifest,assignment_id,finding_id,finding,reason,recorded_at,applied FROM import_finding_overrides
 WHERE project_id=$1 ORDER BY recorded_at,manifest,assignment_id,finding_id`, project)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at time.Time
		var applied bool
		o := new(web.ImportFindingOverride)
		if err := rows.Scan(&o.Manifest, &o.AssignmentId, &o.FindingId, &o.Finding, &o.Reason, &at, &applied); err != nil {
			return err
		}
		o.RecordedAt = timestamppb.New(at)
		out.FindingOverrides = append(out.FindingOverrides, o)
		if out.ReviewBlocked && !applied && o.Manifest == out.ReviewManifest {
			out.ReviewRetryable = true
		}
	}
	return rows.Err()
}
