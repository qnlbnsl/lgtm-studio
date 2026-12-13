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
)

const reportPageSize = 100

func validReportField(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func (s *Service) ListSessionReports(ctx context.Context, req *connect.Request[v1.ListSessionReportsRequest]) (*connect.Response[v1.ListSessionReportsResponse], error) {
	if !validReportField(req.Msg.Query, 256) || !validReportField(req.Msg.ReportId, 128) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The report search is invalid."))
	}
	result := &v1.ListSessionReportsResponse{}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var last *time.Time
		if err := tx.QueryRow(ctx, "SELECT enabled, automatic_review, last_review_at FROM session_report_settings WHERE id = 1").
			Scan(&result.Enabled, &result.AutomaticReview, &last); err != nil {
			return err
		}
		if last != nil {
			result.LastReviewAt = timestamppb.New(*last)
		}
		if err := readReports(ctx, tx, req.Msg, result); err != nil {
			return err
		}
		return readSuggestions(ctx, tx, result)
	})
	if err != nil {
		return nil, settingsError(err)
	}
	return connect.NewResponse(result), nil
}

func readReports(ctx context.Context, tx *store.ReadTx, req *v1.ListSessionReportsRequest, result *v1.ListSessionReportsResponse) error {
	search := strings.TrimSpace(req.Query)
	offset := req.Offset
	if req.ReportId != "" {
		offset = 0
	}
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)
	rows, err := tx.Query(ctx, `
SELECT id, created_at, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic
FROM session_reports
WHERE ($1 <> '' AND id = $1) OR ($1 = '' AND ($2 = '%%' OR
    lower(agent_id || ' ' || project_id || ' ' || outcome || ' ' || what_went_wrong || ' ' || prevention || ' ' || improvement)
        LIKE lower($2) ESCAPE '!'))
ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`, req.ReportId, "%"+escaped+"%", reportPageSize+1, int64(offset))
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
		if err := rows.Scan(&r.Id, &created, &r.AgentId, &r.ProjectId, &r.Outcome, &r.WhatWentWrong, &r.Prevention, &r.Improvement, &r.Automatic); err != nil {
			return err
		}
		r.CreatedAt = timestamppb.New(created)
		result.Reports = append(result.Reports, r)
	}
	return rows.Err()
}

// Group equivalent proposals across sessions. Keep the response bounded even when
// the same failure recurs for months. The newest report identifies the group.
func readSuggestions(ctx context.Context, tx *store.ReadTx, result *v1.ListSessionReportsResponse) error {
	rows, err := tx.Query(ctx, `
SELECT id, proposal, evidence FROM (
    SELECT id, proposal, row_number() OVER (PARTITION BY lower(proposal) ORDER BY created_at DESC, id DESC) AS evidence
    FROM session_reports WHERE proposal IS NOT NULL
) AS sources WHERE evidence <= 20 ORDER BY lower(proposal), evidence`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var group *v1.SessionSuggestion
	for rows.Next() {
		var id, proposal string
		var evidence int64
		if err := rows.Scan(&id, &proposal, &evidence); err != nil {
			return err
		}
		if evidence == 1 {
			if len(result.Suggestions) == reportPageSize {
				break
			}
			group = &v1.SessionSuggestion{Id: id, Suggestion: proposal}
			result.Suggestions = append(result.Suggestions, group)
		}
		group.ReportIds = append(group.ReportIds, id)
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
	if errors.Is(err, errReportsDisabled) {
		return connect.NewError(connect.CodeFailedPrecondition, errReportsDisabled)
	}
	if err != nil {
		return settingsError(err)
	}
	return nil
}

func (s *Service) ConfigureSessionReports(ctx context.Context, req *connect.Request[v1.ConfigureSessionReportsRequest]) (*connect.Response[v1.ConfigureSessionReportsResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceConfigureSessionReportsProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE session_report_settings SET enabled = $1, automatic_review = $2 WHERE id = 1", req.Msg.Enabled, req.Msg.Enabled && req.Msg.AutomaticReview)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.ConfigureSessionReportsResponse{}), nil
}

func (s *Service) AddSessionReport(ctx context.Context, req *connect.Request[v1.AddSessionReportRequest]) (*connect.Response[v1.AddSessionReportResponse], error) {
	m := req.Msg
	if strings.TrimSpace(m.Outcome) == "" || !validReportField(m.AgentId, 128) || !validReportField(m.ProjectId, 128) {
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
		return insertReport(ctx, tx, m, false)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.AddSessionReportResponse{}), nil
}

var errReportsDisabled = store.NewDomainError("Enable session reports first.")

func insertReport(ctx context.Context, tx *store.Tx, r *v1.AddSessionReportRequest, automatic bool) error {
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO session_reports (id, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, r.AgentId, r.ProjectId, strings.TrimSpace(r.Outcome), strings.TrimSpace(r.WhatWentWrong), strings.TrimSpace(r.Prevention), strings.TrimSpace(r.Improvement), automatic)
	return err
}

func (s *Service) DeleteSessionReport(ctx context.Context, req *connect.Request[v1.DeleteSessionReportRequest]) (*connect.Response[v1.DeleteSessionReportResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceDeleteSessionReportProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if req.Msg.Id == "" || !validReportField(req.Msg.Id, 128) {
			return errInvalid
		}
		_, err := tx.Exec(ctx, "DELETE FROM session_reports WHERE id = $1", req.Msg.Id)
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
		if req.Msg.Id == "" || !validReportField(req.Msg.Id, 128) {
			return errInvalid
		}
		_, err := tx.Exec(ctx, `
UPDATE session_reports SET proposal = NULL
WHERE lower(proposal) = (SELECT lower(proposal) FROM session_reports WHERE id = $1)
AND (created_at, id) <= (SELECT created_at, id FROM session_reports WHERE id = $1)`, req.Msg.Id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.DismissSessionSuggestionResponse{}), nil
}
