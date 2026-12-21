package requests

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Only the owner answering this server-built question can commission an import.
// Studio reconciles the survey with its records before presenting the list.
func validateImportProposal(req *linkv1.AskOwnerRequest) error {
	items := req.ImportDeliverables
	if len(items) == 0 || len(items) > 12 || req.GetMultiple() || req.Recommendation != nil ||
		req.Rationale != nil || len(req.Options) != 0 || req.TaskId != nil || req.Statement != nil ||
		req.Grant != 0 || len(req.References) != 0 {
		return askInvalid("Supply only the question and 1 to 12 import_deliverables. Studio supplies the choices.")
	}
	for _, item := range items {
		if importscope.TestExecution(item) {
			return askInvalid(importscope.HealthCorrection)
		}
		if importscope.Setup(item) {
			return askInvalid(importscope.Correction)
		}
		if !cleanText(item, 140) || strings.TrimSpace(item) == "" || strings.ContainsAny(item, "\u2028\u2029") ||
			strings.IndexFunc(item, unicode.IsControl) >= 0 {
			return askInvalid("Each import deliverable must be one nonempty line of at most 140 bytes.")
		}
	}
	return nil
}

func importQuestion(items []string) *linkv1.QuestionAsked {
	return &linkv1.QuestionAsked{
		ImportDeliverables: items,
		Questions: []*linkv1.Question{{
			Header: "Import project",
			Text: "Proposed deliverables\n\n• " + strings.Join(items, "\n• ") +
				"\n\nWould you like to start the project?",
			Options: []*linkv1.QuestionOption{
				{Label: "Start import project", Description: "Start an import lead in a separate worktree and define the requirements."},
				{Label: "Not now", Description: "Keep the repository available without starting a project."},
			}, OwnText: true,
		}},
	}
}

// The machine lock orders proposals, retries and answers. A cancelled question
// can be superseded, but two open proposals cannot compete for the same survey.
func reserveImport(ctx context.Context, tx *store.Tx, projectID, agentID, requestID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE repository_imports SET proposal_id=$3
WHERE state='importing' AND NOT `+importscope.DirectProjectSQL+` AND EXISTS (
 SELECT 1 FROM projects p WHERE p.id=$1 AND p.kind='repository' AND p.lead_agent_id=$2
 AND p.folder_id=repository_imports.folder_id AND p.repository_id=repository_imports.repository_id
 AND NOT p.deleted AND NOT p.archived)
AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.id=repository_imports.proposal_id AND r.open)
AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.import_source_agent_id=$2)`, projectID, agentID, requestID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return askInvalid("Only the current repository import agent can propose a project, once at a time.")
	}
	return nil
}

// No free text, generated answer, recommendation or permission grant is consent.
func importDecision(msg *webv1.AnswerRequestRequest) (start, skip bool) {
	answers := msg.GetAnswers().GetAnswers()
	if len(answers) != 1 || answers[0].Text != nil || len(answers[0].Options) != 1 {
		return false, false
	}
	return answers[0].Options[0] == 0, answers[0].Options[0] == 1
}

func (s *Service) SetImportProjects(p *projects.Service) { s.imports = p }

// If the model finishes without a proposal, use the same visible question and
// the same explicit start decision. Never auto-create a worktree on turn end.
func (s *Service) missingImport(ctx context.Context, tx *store.Tx, agent, start string, turn int64) error {
	var machine string
	err := tx.QueryRow(ctx, `SELECT a.machine_id FROM agents a JOIN projects p ON p.id=a.project_id AND p.lead_agent_id=a.id
 JOIN repository_imports ON repository_imports.repository_id=p.repository_id AND repository_imports.folder_id=p.folder_id
 WHERE a.id=$1 AND a.start_id=$2 AND a.last_answer_turn=$3 AND p.kind='repository'
 AND repository_imports.state='importing' AND NOT `+importscope.DirectProjectSQL+` AND NOT p.deleted AND NOT p.archived
 AND NOT EXISTS(SELECT 1 FROM projects ip WHERE ip.import_source_agent_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM requests q WHERE q.agent_id=a.id AND q.by_tool AND q.open)`, agent, start, turn).Scan(&machine)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	inventory, err := importscope.Read(ctx, tx, agent)
	if err != nil {
		return err
	}
	if items := inventory.Proposal(nil); len(items) > 0 {
		_, err = s.AskOwner(ctx, tx, machine, agent, &linkv1.AskOwnerRequest{Question: "Would you like to start the project?", ImportDeliverables: items})
	}
	return err
}

func interfaceChoice(question *linkv1.QuestionAsked, msg *webv1.AnswerRequestRequest) string {
	if len(question.Questions) != 1 {
		return ""
	}
	q := question.Questions[0]
	if q.Multiple || len(q.Options) != 2 || q.Options[0].Label != "No UI" || q.Options[1].Label != "Include design or UI" {
		return ""
	}
	skip, include := importDecision(msg)
	if skip {
		return "skip"
	}
	if include {
		return "include"
	}
	return ""
}
