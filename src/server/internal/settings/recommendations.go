package settings

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

var errRecommendationChanged = store.NewDomainError("This recommendation changed. Refresh and review it again.")

func validCategory(value string) bool {
	switch value {
	case "", "rule", "skill", "workflow", "product", "reliability", "other":
		return true
	}
	return false
}

// SubmitAgentReport saves the report of the request that the calling turn answers. It runs inside
// the authenticated tool call and its receipt. The model supplies only the lesson. The runner
// supplies the request, and the request supplies the scope. Studio accepts a report only while the
// request is open. The same report again for an accepted request changes nothing and succeeds,
// because an agent that lost the reply sends it again. It returns the sentence of a refusal, or none.
func SubmitAgentReport(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) (string, error) {
	enabled, err := lockRecording(ctx, tx)
	if err != nil {
		return "", err
	}
	if !enabled {
		return "Session recording is off. Skip the report and continue.", nil
	}
	id := req.GetClosingRequestId()
	if id == "" {
		return "Studio did not ask for a report in this turn. Continue without it. Studio asks when the session closes.", nil
	}
	r, state, sentence := agentReport(req)
	if sentence != "" {
		return sentence, nil
	}
	var current string
	err = tx.QueryRow(ctx, "SELECT state, project_id, repository_id FROM session_closings WHERE id=$1 AND agent_id=$2", id, req.GetAgentId()).
		Scan(&current, &r.ProjectId, &r.RepositoryId)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	key := submission(id, r)
	switch current {
	case "asked":
		if err := saveReport(ctx, tx, r, false, key, true); err != nil {
			return "", err
		}
		return "", settle(ctx, tx, id, state, "")
	case "reported", "no_lesson":
		var saved bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM session_reports WHERE success_session=$1)", key).Scan(&saved); err != nil || saved {
			return "", err
		}
		return "This session already has its report. Continue without another one.", nil
	}
	return "Studio no longer waits for this report. Skip the report and continue.", nil
}

// agentReport checks a lesson, or the reason that there is none, and returns the report and the
// state that it gives the closing report.
func agentReport(req *linkv1.CallToolRequest) (*v1.AddSessionReportRequest, string, string) {
	m := req.GetSubmitSessionReport()
	if reason := strings.TrimSpace(m.GetNoLesson()); reason != "" {
		if strings.TrimSpace(m.Outcome+m.WhatWentWrong+m.Prevention+m.Improvement) != "" {
			return nil, "", "Give either a lesson or no_lesson, not both."
		}
		if !validReportField(reason, 500) {
			return nil, "", "The reason in no_lesson must contain between 1 and 500 bytes."
		}
		return &v1.AddSessionReportRequest{AgentId: req.AgentId, Outcome: "No new lesson: " + reason}, "no_lesson", ""
	}
	if strings.TrimSpace(m.GetOutcome()) == "" || strings.TrimSpace(m.GetImprovement()) == "" {
		return nil, "", "Give an outcome and an improvement, or only no_lesson with the reason that there is no lesson."
	}
	for _, text := range []string{m.Outcome, m.WhatWentWrong, m.Prevention, m.Improvement} {
		if !validReportField(text, 2000) {
			return nil, "", "Each field of the report must fit in 2000 bytes."
		}
	}
	if !validCategory(m.Category) {
		return nil, "", "Choose the category rule, skill, workflow, product, reliability or other."
	}
	return &v1.AddSessionReportRequest{AgentId: req.AgentId, Outcome: m.Outcome, WhatWentWrong: m.WhatWentWrong,
		Prevention: m.Prevention, Improvement: m.Improvement, Category: m.Category}, "reported", ""
}

// submission identifies one report of one request. The unique column keeps one row for it.
func submission(id string, r *v1.AddSessionReportRequest) []byte {
	hash := sha256.New()
	for _, field := range []string{"agent report", id, r.Outcome, r.WhatWentWrong, r.Prevention, r.Improvement, r.Category} {
		field = strings.TrimSpace(field)
		_, _ = fmt.Fprintf(hash, "%d:%s", len(field), field)
	}
	return hash.Sum(nil)
}

// CloseImportReport settles the lesson of an import in the write that ends its session, because the
// archived lead can submit nothing afterwards. The call itself is the request. It returns the
// sentence of a refusal, or none.
func CloseImportReport(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) (string, error) {
	enabled, err := lockRecording(ctx, tx)
	if err != nil || !enabled {
		return "", err
	}
	c, files, err := readClosing(ctx, tx, req.GetAgentId())
	if err != nil || !files {
		return "", err
	}
	report := &linkv1.SubmitSessionReportRequest{}
	switch lesson := req.GetFinishImport().GetLesson().(type) {
	case *linkv1.FinishImportRequest_Retrospective:
		report = lesson.Retrospective
	case *linkv1.FinishImportRequest_NoLesson:
		report.NoLesson = lesson.NoLesson
	default:
		return "Session recording is on. Call finish_import again with retrospective for one concrete lesson, or with no_lesson for the reason that there is none. The import is still open.", nil
	}
	r, state, sentence := agentReport(&linkv1.CallToolRequest{AgentId: req.GetAgentId(),
		Tool: &linkv1.CallToolRequest_SubmitSessionReport{SubmitSessionReport: report}})
	if sentence != "" {
		return sentence + " The import is still open.", nil
	}
	id, err := open(ctx, tx, req.GetAgentId(), "", c)
	if err != nil {
		return "", err
	}
	r.ProjectId, r.RepositoryId = c.project, c.repository
	if err := saveReport(ctx, tx, r, false, submission(id, r), true); err != nil {
		return "", err
	}
	return "", settle(ctx, tx, id, state, "")
}

// ScopeExistingReports runs once after all parts have migrated. Old reports
// whose project has gone remain visible in the overall list.
func ScopeExistingReports(ctx context.Context, tx *store.Tx) error {
	tag, err := tx.Exec(ctx, "UPDATE session_report_settings SET scoped=true WHERE id=1 AND NOT scoped")
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE session_reports SET repository_id=coalesce(
 (SELECT repository_id FROM projects WHERE id=session_reports.project_id),'')
 WHERE project_id<>'' AND repository_id=''`); err != nil {
		return err
	}
	return regroup(ctx, tx)
}

func regroup(ctx context.Context, tx *store.Tx) error {
	_, err := tx.Exec(ctx, `UPDATE session_reports SET suggestion_head=id IN (
 SELECT id FROM (
 SELECT id,row_number() OVER (PARTITION BY repository_id,approved,category,lower(proposal)
 ORDER BY review_number DESC,created_at DESC,id DESC) AS position FROM session_reports WHERE proposal IS NOT NULL
 ) AS grouped WHERE position=1) WHERE proposal IS NOT NULL`)
	return err
}

func (s *Service) ApproveSessionSuggestion(ctx context.Context, req *connect.Request[v1.ApproveSessionSuggestionRequest]) (*connect.Response[v1.ApproveSessionSuggestionResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceApproveSessionSuggestionProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if err := decide(ctx, tx, req.Msg.Id, req.Msg.Suggestion, true); err != nil || req.Msg.Apply == nil {
			return err
		}
		return changes.Save(ctx, tx, "", 0, req.Msg.Suggestion, req.Msg.Apply)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.ApproveSessionSuggestionResponse{}), nil
}

// SaveInstructionChange saves the next revision of an applied change, or withdraws it.
func (s *Service) SaveInstructionChange(ctx context.Context, req *connect.Request[v1.SaveInstructionChangeRequest]) (*connect.Response[v1.SaveInstructionChangeResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceSaveInstructionChangeProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if req.Msg.Id == "" || req.Msg.Revision == 0 {
			return errInvalid
		}
		return changes.Save(ctx, tx, req.Msg.Id, req.Msg.Revision, "", req.Msg.Content)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.SaveInstructionChangeResponse{}), nil
}

// ListInstructionChanges lists the applied changes with the agents that received them.
func (s *Service) ListInstructionChanges(ctx context.Context, req *connect.Request[v1.ListInstructionChangesRequest]) (*connect.Response[v1.ListInstructionChangesResponse], error) {
	result := &v1.ListInstructionChangesResponse{}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) (err error) {
		result.Changes, err = changes.List(ctx, tx, req.Msg.RepositoryId)
		return err
	})
	if err != nil {
		return nil, settingsError(err)
	}
	return connect.NewResponse(result), nil
}

// Serialize with review and deletion. Later evidence must survive a decision
// made against a previous page. Approval never dispatches an agent.
func decide(ctx context.Context, tx *store.Tx, id, text string, approve bool) error {
	if id == "" || !validReportField(id, 128) || !validReportField(text, 2200) || approve && text == "" {
		return errInvalid
	}
	var sequence int64
	if err := tx.QueryRow(ctx, "SELECT review_number FROM session_report_settings WHERE id=1 FOR UPDATE").Scan(&sequence); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE session_reports SET approved=$1,model_pending=false,suggestion_head=false,
 proposal=CASE WHEN $1 THEN proposal ELSE NULL END
 WHERE proposal IS NOT NULL AND NOT approved AND (repository_id,category,lower(proposal))=(
 SELECT repository_id,category,lower(proposal) FROM session_reports WHERE id=$2 AND NOT approved AND ($3='' OR proposal=$3))
 AND review_number<=(SELECT review_number FROM session_reports WHERE id=$2)`, approve, id, text)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errRecommendationChanged
	}
	if approve {
		return regroup(ctx, tx)
	}
	return nil
}
