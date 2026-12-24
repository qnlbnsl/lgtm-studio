package settings

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

const reportPageSize = 100

func validReportField(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func (s *Service) ListSessionReports(ctx context.Context, req *connect.Request[v1.ListSessionReportsRequest]) (*connect.Response[v1.ListSessionReportsResponse], error) {
	if !validReportField(req.Msg.RepositoryId, 128) || !validReportField(req.Msg.Query, 256) || !validReportField(req.Msg.ReportId, 128) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The report search is invalid."))
	}
	result := &v1.ListSessionReportsResponse{}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var last *time.Time
		if err := tx.QueryRow(ctx, "SELECT enabled, automatic_review, last_review_at, review_runner_id, model_review_state FROM session_report_settings WHERE id = 1").
			Scan(&result.Enabled, &result.AutomaticReview, &last, &result.ReviewRunnerId, &result.ModelReviewState); err != nil {
			return err
		}
		if last != nil {
			result.LastReviewAt = timestamppb.New(*last)
		}
		if !req.Msg.SuggestionsOnly {
			if err := readReports(ctx, tx, req.Msg, result); err != nil {
				return err
			}
			if err := readUnfiled(ctx, tx, req.Msg.RepositoryId, result); err != nil {
				return err
			}
		}
		return readSuggestions(ctx, tx, req.Msg, result)
	})
	if err != nil {
		return nil, settingsError(err)
	}
	return connect.NewResponse(result), nil
}

func readReports(ctx context.Context, tx *store.ReadTx, req *v1.ListSessionReportsRequest, result *v1.ListSessionReportsResponse) error {
	const columns = `SELECT id, created_at, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic, repository_id, agent_submitted, category FROM session_reports WHERE ($3 = '' OR repository_id = $3)`
	const page = ` ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`
	query := columns + page
	args := []any{reportPageSize + 1, int64(req.Offset), req.RepositoryId}
	if req.ReportId != "" {
		query = columns + " AND id = $4" + page
		args[1] = 0
		args = append(args, req.ReportId)
	} else if search := strings.TrimSpace(req.Query); search != "" {
		escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(search))
		query = columns + ` AND lower(agent_id || ' ' || project_id || ' ' || outcome || ' ' || what_went_wrong || ' ' || prevention || ' ' || improvement) LIKE $4 ESCAPE '!'` + page
		args = append(args, "%"+escaped+"%")
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(result.Reports) == reportPageSize {
			result.HasMore = true
			break
		}
		r := &v1.SessionReport{}
		var created time.Time
		if err := rows.Scan(&r.Id, &created, &r.AgentId, &r.ProjectId, &r.Outcome, &r.WhatWentWrong, &r.Prevention, &r.Improvement, &r.Automatic, &r.RepositoryId, &r.AgentSubmitted, &r.Category); err != nil {
			return err
		}
		r.CreatedAt = timestamppb.New(created)
		result.Reports = append(result.Reports, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ids := make([]string, len(result.Reports))
	for i, r := range result.Reports {
		ids[i] = r.Id
	}
	covered, err := readAssignments(ctx, tx, ids)
	for _, r := range result.Reports {
		r.Assignments = covered[r.Id]
	}
	return err
}

// Read just the requested group heads and their twenty newest evidence IDs.
// IDs are server-generated UUIDs, so a comma cannot appear in an ID.
func readSuggestions(ctx context.Context, tx *store.ReadTx, req *v1.ListSessionReportsRequest, result *v1.ListSessionReportsResponse) error {
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM session_reports WHERE suggestion_head AND approved=$1 AND ($2='' OR repository_id=$2)", req.Approved, req.RepositoryId).Scan(&result.SuggestionCount); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
SELECT h.id, h.proposal, h.repository_id, h.category, h.synthesized,
    (SELECT count(*) FROM session_reports WHERE proposal IS NOT NULL AND lower(proposal) = lower(h.proposal)
    AND repository_id=h.repository_id AND approved=h.approved AND category=h.category), (
    SELECT string_agg(id, ',' ORDER BY review_number DESC, created_at DESC, id DESC)
    FROM (
        SELECT id, review_number, created_at FROM session_reports
        WHERE proposal IS NOT NULL AND lower(proposal) = lower(h.proposal)
        AND repository_id=h.repository_id AND approved=h.approved AND category=h.category
        ORDER BY review_number DESC, created_at DESC, id DESC LIMIT 20
    ) AS evidence
)
FROM session_reports h WHERE h.suggestion_head AND h.approved=$3 AND ($4='' OR h.repository_id=$4)
ORDER BY h.review_number DESC, h.created_at DESC, h.id DESC LIMIT $1 OFFSET $2`, reportPageSize+1, int64(req.SuggestionOffset), req.Approved, req.RepositoryId)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(result.Suggestions) == reportPageSize {
			result.HasMoreSuggestions = true
			break
		}
		group := &v1.SessionSuggestion{}
		var ids string
		if err := rows.Scan(&group.Id, &group.Suggestion, &group.RepositoryId, &group.Category, &group.Synthesized, &group.EvidenceCount, &ids); err != nil {
			return err
		}
		group.ReportIds = strings.Split(ids, ",")
		result.Suggestions = append(result.Suggestions, group)
	}
	return rows.Err()
}

// Receipts retain only the request digest and the empty acknowledgement.
// Replaying a request cannot restore a report the owner has since deleted.
func (s *Service) changeReports(ctx context.Context, h http.Header, procedure string, msg proto.Message, write func(context.Context, *store.Tx) error) error {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return settingsError(errInvalid)
	}
	receipt, err := ownerReceipt(h, procedure, data)
	if err != nil {
		return err
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return nil, write(ctx, tx)
	})
	for _, refusal := range []error{errRecommendationChanged, errReportsDisabled, changes.ErrStale, changes.ErrFull, changes.ErrInvalid} {
		if errors.Is(err, refusal) {
			return connect.NewError(connect.CodeFailedPrecondition, refusal)
		}
	}
	if err != nil {
		return settingsError(err)
	}
	return nil
}

func (s *Service) ConfigureSessionReports(ctx context.Context, req *connect.Request[v1.ConfigureSessionReportsRequest]) (*connect.Response[v1.ConfigureSessionReportsResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceConfigureSessionReportsProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		client := req.Msg.ReviewRunnerId
		if !req.Msg.Enabled {
			client = ""
		}
		if client != "" {
			var ok bool
			if !validReportField(client, 128) {
				return errInvalid
			}
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM machines WHERE id=$1 AND approval='approved' AND runs_agents)", client).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return errInvalid
			}
		}
		_, err := tx.Exec(ctx, `UPDATE session_report_settings SET enabled = $1, automatic_review = $2,
			enabled_at=CASE WHEN NOT $1 THEN NULL WHEN enabled THEN enabled_at ELSE CURRENT_TIMESTAMP END,
			model_review_state=CASE WHEN review_runner_id=$3 THEN model_review_state ELSE '' END, review_runner_id=$3 WHERE id = 1`,
			req.Msg.Enabled, req.Msg.Enabled && req.Msg.AutomaticReview, client)
		if err == nil && client == "" {
			_, err = tx.Exec(ctx, "UPDATE session_reports SET model_pending=false WHERE model_pending")
		}
		if err == nil && !req.Msg.Enabled {
			err = cancelClosings(ctx, tx)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !req.Msg.Enabled && s.EndClosings != nil {
		// Every request is already cancelled. The sweep of the agents ends a turn that this misses.
		_ = s.EndClosings(ctx, time.Now())
	}
	return connect.NewResponse(&v1.ConfigureSessionReportsResponse{}), nil
}

func (s *Service) AddSessionReport(ctx context.Context, req *connect.Request[v1.AddSessionReportRequest]) (*connect.Response[v1.AddSessionReportResponse], error) {
	m := req.Msg
	if !validReportField(m.RepositoryId, 128) || !validCategory(m.Category) || strings.TrimSpace(m.Outcome) == "" || !validReportField(m.AgentId, 128) || !validReportField(m.ProjectId, 128) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Provide an outcome and valid identifiers."))
	}
	for _, value := range []string{m.Outcome, m.WhatWentWrong, m.Prevention, m.Improvement} {
		if !validReportField(value, 2000) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Each report field must fit in 2,000 bytes."))
		}
	}
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceAddSessionReportProcedure, m, func(ctx context.Context, tx *store.Tx) error {
		var enabled bool
		if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id = 1 FOR UPDATE").Scan(&enabled); err != nil {
			return err
		}
		if !enabled {
			return errReportsDisabled
		}
		r := proto.Clone(m).(*v1.AddSessionReportRequest)
		if r.ProjectId != "" {
			if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT repository_id FROM projects WHERE id=$1),'')", r.ProjectId).Scan(&r.RepositoryId); err != nil {
				return err
			}
			if r.RepositoryId == "" {
				return errInvalid
			}
		} else if r.RepositoryId != "" {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM repositories WHERE id=$1 AND NOT removed)", r.RepositoryId).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return errInvalid
			}
		}
		return insertReport(ctx, tx, r, false, nil)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.AddSessionReportResponse{}), nil
}

var errReportsDisabled = store.NewDomainError("Enable session reports first.")

func insertReport(ctx context.Context, tx *store.Tx, r *v1.AddSessionReportRequest, automatic bool, fingerprint []byte) error {
	return saveReport(ctx, tx, r, automatic, fingerprint, "")
}

// saveReport saves a report. The report of an agent has the identifier of its request, which links it
// to the assignments that it covers.
func saveReport(ctx context.Context, tx *store.Tx, r *v1.AddSessionReportRequest, automatic bool, fingerprint []byte, request string) error {
	category := r.Category
	if category == "" {
		category = "workflow"
	}
	id := request
	if id == "" {
		var err error
		if id, err = store.NewID(); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
INSERT INTO session_reports (id, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic, success_session,repository_id,category,agent_submitted)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (success_session) DO NOTHING`, id, r.AgentId, r.ProjectId, strings.TrimSpace(r.Outcome), strings.TrimSpace(r.WhatWentWrong), strings.TrimSpace(r.Prevention), strings.TrimSpace(r.Improvement), automatic, fingerprint, r.RepositoryId, category, request != "")
	return err
}

func (s *Service) DeleteSessionReport(ctx context.Context, req *connect.Request[v1.DeleteSessionReportRequest]) (*connect.Response[v1.DeleteSessionReportResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceDeleteSessionReportProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if req.Msg.Id == "" || !validReportField(req.Msg.Id, 128) {
			return errInvalid
		}
		// Serialize changes to the group head with review and dismissal.
		var sequence int64
		if err := tx.QueryRow(ctx, "SELECT review_number FROM session_report_settings WHERE id = 1 FOR UPDATE").Scan(&sequence); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
UPDATE session_reports SET suggestion_head = true
WHERE id = (
    SELECT id FROM session_reports WHERE id <> $1 AND proposal IS NOT NULL
        AND (repository_id,category,approved,lower(proposal)) = (SELECT repository_id,category,approved,lower(proposal) FROM session_reports WHERE id = $1 AND suggestion_head)
    ORDER BY review_number DESC, created_at DESC, id DESC LIMIT 1
)`, req.Msg.Id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM session_reports WHERE id = $1", req.Msg.Id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.DeleteSessionReportResponse{}), nil
}

// A review can finish while the owner reads an earlier suggestion. Only
// dismiss evidence through the source that identified the displayed group.
func (s *Service) DismissSessionSuggestion(ctx context.Context, req *connect.Request[v1.DismissSessionSuggestionRequest]) (*connect.Response[v1.DismissSessionSuggestionResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceDismissSessionSuggestionProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		return decide(ctx, tx, req.Msg.Id, req.Msg.Suggestion, false)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.DismissSessionSuggestionResponse{}), nil
}
