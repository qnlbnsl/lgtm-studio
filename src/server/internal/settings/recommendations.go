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

// SubmitAgentReport runs inside the authenticated tool call and its receipt. The model supplies only
// lesson text. Its current start supplies the scope. A saved report also settles the closing report
// of the agent's work so far. It returns the sentence of a refusal, or none.
func SubmitAgentReport(ctx context.Context, tx *store.Tx, machine string, req *linkv1.CallToolRequest) (string, error) {
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1").Scan(&enabled); err != nil {
		return "", err
	}
	if !enabled {
		return "Session recording is off. Skip the report and continue.", nil
	}
	r, state, sentence := agentReport(req)
	if sentence != "" {
		return sentence, nil
	}
	err := tx.QueryRow(ctx, `SELECT coalesce(a.project_id,''),coalesce(p.repository_id,c.repository_id,'')
 FROM agents a LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN chats c ON c.agent_id=a.id
 WHERE a.id=$1 AND a.machine_id=$2 AND a.start_id=$3 AND a.state='working'`, req.AgentId, machine, req.StartId).Scan(&r.ProjectId, &r.RepositoryId)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Only a working agent can submit a report. Skip the report.", nil
	}
	if err != nil {
		return "", err
	}
	fields := []string{r.Outcome}
	if state == "reported" {
		fields = []string{r.Outcome, r.WhatWentWrong, r.Prevention, r.Improvement, r.Category}
	}
	if err := saveReport(ctx, tx, r, false, submission(req, fields...), true); err != nil {
		return "", err
	}
	return "", settleClosing(ctx, tx, req.AgentId, state)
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

// submission identifies one report of one start. An agent that lost the reply can send the same
// report in a new call, and the unique column keeps one row. Another text is another lesson.
func submission(req *linkv1.CallToolRequest, fields ...string) []byte {
	hash := sha256.New()
	for _, field := range append([]string{"agent report", req.GetAgentId(), req.GetStartId()}, fields...) {
		field = strings.TrimSpace(field)
		_, _ = fmt.Fprintf(hash, "%d:%s", len(field), field)
	}
	return hash.Sum(nil)
}

// CloseImportReport settles the lesson of an import in the write that ends its session, because the
// archived lead can submit nothing afterwards. reported is true when this start already submitted a
// report. It returns the sentence of a refusal, or none.
func CloseImportReport(ctx context.Context, tx *store.Tx, machine string, req *linkv1.CallToolRequest, reported bool) (string, error) {
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1").Scan(&enabled); err != nil || !enabled {
		return "", err
	}
	report := &linkv1.SubmitSessionReportRequest{}
	switch lesson := req.GetFinishImport().GetLesson().(type) {
	case *linkv1.FinishImportRequest_Retrospective:
		report = lesson.Retrospective
	case *linkv1.FinishImportRequest_NoLesson:
		report.NoLesson = lesson.NoLesson
	default:
		if reported {
			return "", settleClosing(ctx, tx, req.GetAgentId(), "reported")
		}
		return "Session recording is on. Call finish_import again with retrospective for one concrete lesson, or with no_lesson for the reason that there is none. The import is still open.", nil
	}
	sentence, err := SubmitAgentReport(ctx, tx, machine, &linkv1.CallToolRequest{AgentId: req.GetAgentId(), StartId: req.GetStartId(),
		Tool: &linkv1.CallToolRequest_SubmitSessionReport{SubmitSessionReport: report}})
	if err != nil || sentence == "" {
		return "", err
	}
	return sentence + " The import is still open.", nil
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
