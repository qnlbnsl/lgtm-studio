package requests

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Import questions share the ordinary request and answer records. A suggestion
// is only a starting selection. It cannot grant execution or create a project.
func importForm(ctx context.Context, tx *store.Tx, project, agent string, req *linkv1.AskOwnerRequest, form *linkv1.QuestionAsked) error {
	if err := shapeImportForm(req, form); err != nil {
		return err
	}
	var assigned string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 WHERE p.id=$1 AND p.lead_agent_id=$2 AND p.import_start_commit IS NOT NULL
 AND NOT p.deleted AND NOT p.archived AND ps.phase_id='define' FOR UPDATE`, project, agent).Scan(&assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return askInvalid("Only the direct import lead can ask a scope question during Define.")
	}
	if err != nil {
		return err
	}
	var previous string
	var open bool
	err = tx.QueryRow(ctx, `SELECT c.kind,r.open FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND (r.open OR (c.kind=$2 AND r.outcome=$3)) ORDER BY r.open DESC LIMIT 1`, project, req.ImportChoice, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&previous, &open)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if open {
		return askInvalid("An import choice is already waiting. Continue independent discovery and use the owner's answer when it arrives.")
	}
	return askInvalid("The owner already answered this import choice. Reuse the saved answer in the conversation.")
}

func shapeImportForm(req *linkv1.AskOwnerRequest, form *linkv1.QuestionAsked) error {
	if req.Grant != 0 || req.Recommendation != nil || req.Rationale != nil || len(req.ImportDeliverables) > 0 || req.TaskId != nil || req.Statement != nil {
		return askInvalid("Keep import choices separate from grants, recommendations, proposals and task requests.")
	}
	if req.ImportChoice != "products" && len(req.ActiveProducts) > 0 {
		return askInvalid("Use active_products only with the products checklist.")
	}
	q := form.Questions[0]
	form.ImportChoice = req.ImportChoice
	switch req.ImportChoice {
	case "products", "previews":
		if len(req.Options) < 2 {
			return askInvalid("Give at least two distinct options with a short reason for each. Omit the question for a single product.")
		}
		q.Multiple = req.ImportChoice == "products"
		q.Header = "Which products should Studio import?"
		if !q.Multiple {
			if req.Multiple {
				return askInvalid("Choose one preview strategy.")
			}
			q.Header = "How should Studio build the previews?"
		}
		labels := map[string]bool{}
		for _, option := range req.Options {
			key := strings.ToLower(strings.TrimSpace(option.GetLabel()))
			if key == "" || labels[key] || strings.TrimSpace(option.GetDescription()) == "" {
				return askInvalid("Use distinct labels and explain each option with evidence.")
			}
			labels[key] = true
		}
		for _, label := range req.ActiveProducts {
			found := false
			for i, option := range req.Options {
				if option.GetLabel() == label && labels[strings.ToLower(strings.TrimSpace(label))] {
					form.SuggestedOptions = append(form.SuggestedOptions, uint32(i))
					delete(labels, strings.ToLower(strings.TrimSpace(label)))
					found = true
					break
				}
			}
			if !found {
				return askInvalid("Each active product must match one option label exactly and appear only once.")
			}
		}
	case "coverage", "design_source":
		if len(req.Options) > 0 || req.Multiple {
			return askInvalid("Studio supplies these choices. Omit options and multiple.")
		}
		if req.ImportChoice == "coverage" {
			q.Header = "How much of the interface should Studio import?"
			q.Options = []*linkv1.QuestionOption{
				{Label: "Complete", Description: "Include all screens and their states for the selected products."},
				{Label: "Essential", Description: "Focus on the main user journeys."},
				{Label: "Custom", Description: "Choose specific screens and states with the import lead."},
				{Label: "Skip UI", Description: "Leave design and interactive previews out of this import."},
			}
			form.SuggestedOptions = []uint32{0}
		} else {
			q.Header = "Is there an existing design source?"
			q.Options = []*linkv1.QuestionOption{
				{Label: "I have a Figma file or link", Description: "Use the original design and compare it with the application."},
				{Label: "Recreate from the app", Description: "Build the design from the running interface."},
				{Label: "Decide later", Description: "Continue other work and leave the design source open."},
			}
		}
	default:
		return askInvalid("Choose products, coverage, design_source or previews for import_choice.")
	}
	return nil
}

// Preserve the chosen labels with the assignment. The request holds the full
// evidence and free text. Do not copy private owner notes into project lists.
func saveImportAnswer(ctx context.Context, tx *store.Tx, request stored, question *linkv1.QuestionAsked, msg *webv1.AnswerRequestRequest) error {
	part := "interface"
	title := ""
	switch question.ImportChoice {
	case "products":
		part, title = "products", "Selected products"
	case "coverage":
		title = "Coverage"
	case "design_source":
		title = "Design source"
	case "previews":
		title = "Previews"
	default:
		return nil
	}
	var labels []string
	for _, answer := range msg.GetAnswers().GetAnswers() {
		for _, index := range answer.GetOptions() {
			labels = append(labels, question.Questions[0].Options[index].Label)
		}
		if strings.TrimSpace(answer.GetText()) != "" {
			labels = append(labels, "See owner notes in Questions")
		}
	}
	if len(labels) == 0 {
		return nil
	}
	detail := title + " · " + strings.Join(labels, ", ")
	_, err := tx.Exec(ctx, `UPDATE import_discovery SET detail=CASE WHEN detail='' THEN $3 ELSE detail || $4 || $3 END
 WHERE project_id=$1 AND part=$2`, request.projectID, part, detail, "\n")
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: request.projectID, Change: store.Saved})
}
