package requests

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

// Import questions share the ordinary request and answer records. A suggestion
// is only a starting selection. It cannot grant execution or create a project.
func importForm(ctx context.Context, tx *store.Tx, project, agent string, req *linkv1.AskOwnerRequest, form *linkv1.QuestionAsked) error {
	if err := shapeImportForm(req, form); err != nil {
		return err
	}
	var assigned, parts, extras string
	err := tx.QueryRow(ctx, `SELECT p.id,p.import_extras,coalesce((SELECT o.parts FROM import_options o WHERE o.project_id=p.id),'') FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 WHERE p.id=$1 AND p.lead_agent_id=$2 AND p.import_start_commit IS NOT NULL
 AND NOT p.deleted AND NOT p.archived AND p.import_status=1 AND NOT p.import_end_requested AND ps.phase_id='define' FOR UPDATE`, project, agent).Scan(&assigned, &extras, &parts)
	if errors.Is(err, pgx.ErrNoRows) {
		return askInvalid("Only the direct import lead can ask a scope question during Define.")
	}
	if err != nil {
		return err
	}
	if extras != "" && req.ImportChoice != "environment" {
		return askInvalid("The owner confirmed Extras. Reuse read_import_extras for tests, coverage, design and previews. Ask a separate question only for a new decision.")
	}
	if req.ImportChoice != "products" {
		single, err := singleProductRecorded(ctx, tx, project)
		if err != nil {
			return err
		}
		if !single {
			product, err := resolvedProducts(ctx, tx, project)
			if err != nil {
				return err
			}
			if product == nil {
				return askInvalid("Record a single product with set_read_up or wait for the owner's Products answer before other import choices.")
			}
		}
	}
	if parts != "" && req.ImportChoice != "products" {
		selected := strings.Split(parts, ",")
		permitted := map[string]string{"testing": "tests", "environment": "dependencies", "design_source": "interface", "coverage": "interface", "previews": "interface"}
		if !slices.Contains(selected, permitted[req.ImportChoice]) && !(req.ImportChoice == "environment" && slices.Contains(selected, "interface")) {
			return askInvalid("Continue only the parts selected for this import. Reuse the other saved decisions.")
		}
	}
	var previous string
	var open bool
	err = tx.QueryRow(ctx, `SELECT c.kind,r.open FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND (r.open OR (c.kind=$2 AND r.outcome=$3)) ORDER BY r.open DESC LIMIT 1`, project, req.ImportChoice, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&previous, &open)
	if errors.Is(err, pgx.ErrNoRows) {
		if req.ImportChoice == "products" {
			inv, err := readPinnedInventory(ctx, tx, project)
			if err != nil {
				return err
			}
			if err := validateProductPaths(inv, req.Options); err != nil {
				return err
			}
			// The accepted checklist supersedes an earlier single-product finding.
			// The project lock is held until both changes commit with the request.
			tag, err := tx.Exec(ctx, `UPDATE import_discovery SET single_product=false
                WHERE project_id=$1 AND part='products' AND single_product`, project)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 0 {
				return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
			}
		}
		if req.ImportChoice == "testing" {
			text, detail, e := testruns.StageQuestion(ctx, tx, project)
			if e != nil {
				return e
			}
			if text == "" {
				return askInvalid("No valid committed definition or supported preset is available. Document discovered commands in the repository guide and leave the runner unchanged.")
			}
			form.Questions[0].Text = text
			form.Questions[0].Options[1].Description += "\n" + detail
		}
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

// Exact shared paths count once. Only a recursive parent includes its child.
func validateProductPaths(inv *webv1.RepositoryInventory, options []*linkv1.QuestionOption) error {
	available := productComponents(inv)
	used := map[string]bool{}
	for _, option := range options {
		for _, name := range option.ComponentPaths {
			if available[name] == nil {
				return askInvalid("Use only component or subpath names from the pinned inventory in read_import_extras.")
			}
			used[name] = true
		}
	}
	for name := range used {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if used[parent] && importpaths.OwnsDirectory(parent, name) {
				return askInvalid("Use distinct subpaths within a component. A recursive folder overlaps its descendants. Separate scanner components such as src and src/web are independent.")
			}
		}
	}
	return nil
}

const maxComponentPaths = 32

// shapeComponentPaths checks the folders that a product stands for and writes them in their plain form. Only a product
// carries them, and each product needs at least one, so the website can mark the product's parts on the map.
func shapeComponentPaths(choice string, option *linkv1.QuestionOption) error {
	if choice != "products" {
		if len(option.ComponentPaths) > 0 {
			return askInvalid("Use component_paths only with the products checklist.")
		}
		return nil
	}
	if len(option.ComponentPaths) == 0 || len(option.ComponentPaths) > maxComponentPaths {
		return askInvalid("Give each product between 1 and 32 component_paths: the exact component or subpath names in read_import_extras.")
	}
	seen := map[string]bool{}
	for i, raw := range option.ComponentPaths {
		clean := path.Clean(strings.TrimPrefix(strings.TrimSpace(raw), "./"))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") ||
			strings.ContainsAny(clean, "\\:") || !cleanText(clean, maxAskOptionDescription) {
			return askInvalid("A component path is a tracked path relative to the repository root, with / between folders.")
		}
		for part := range strings.SplitSeq(clean, "/") {
			if strings.EqualFold(part, ".git") {
				return askInvalid("A component path must be outside the repository metadata directory.")
			}
		}
		if seen[clean] {
			return askInvalid("List each component path of a product once.")
		}
		seen[clean] = true
		option.ComponentPaths[i] = clean
	}
	return nil
}

func shapeImportForm(req *linkv1.AskOwnerRequest, form *linkv1.QuestionAsked) error {
	if req.Grant != 0 || req.Recommendation != nil || req.Rationale != nil || req.TaskId != nil || req.Statement != nil {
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
			if req.ImportChoice == "products" {
				return askInvalid("Give at least two products with reasons and component_paths. For a single product use set_read_up with single_product true.")
			}
			return askInvalid("Give at least two distinct options with a short reason for each.")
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
			if err := shapeComponentPaths(req.ImportChoice, option); err != nil {
				return err
			}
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
	case "testing", "environment":
		if len(req.Options) != 0 || req.Multiple {
			return askInvalid("Omit options and multiple. Studio supplies the choices.")
		}
		q.OwnText = false
		if req.ImportChoice == "testing" {
			q.Header = "What should Studio do with these test suites?"
			q.Options = []*linkv1.QuestionOption{
				{Label: "Discover only", Description: "Document commands and leave runner settings unchanged."},
				{Label: "Configure testing", Description: "Apply the reviewed settings after merge. No tests run."},
				{Label: "Configure and run", Description: "The selected suites run once in isolated test environments. Only their settings are applied after merge."},
			}
			form.SuggestedOptions = []uint32{1}
		} else {
			q.Header = "Preview permissions for this import"
			q.Options = []*linkv1.QuestionOption{
				{Label: "Prepare when needed", Description: "Studio runs the selected previews and installs missing project packages in the isolated workspace. System tools stay unchanged."},
				{Label: "Run with existing packages", Description: "Studio runs the selected previews without installing packages. I handle any preparation."},
				{Label: "Skip previews", Description: "The app stays off. Studio installs no packages and continues independent work."},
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
		return askInvalid("Choose products, coverage, design_source, testing, environment or previews for import_choice.")
	}
	return nil
}

// Preserve the chosen labels with the assignment. The request holds the full
// evidence and free text. Do not copy private owner notes into project lists.
func saveImportAnswer(ctx context.Context, tx *store.Tx, request stored, question *linkv1.QuestionAsked, msg *webv1.AnswerRequestRequest) error {
	var active bool
	if err := tx.QueryRow(ctx, "SELECT import_status=1 AND NOT import_end_requested AND NOT archived AND NOT deleted FROM projects WHERE id=$1 FOR UPDATE", request.projectID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return askInvalid("Resume the import before changing its scope.")
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: request.projectID, Change: store.Saved}); err != nil {
		return err
	}
	part := "interface"
	title := ""
	switch question.ImportChoice {
	case "testing", "environment":
		answers := msg.GetAnswers().GetAnswers()
		if len(answers) != 1 || len(answers[0].Options) != 1 || answers[0].Options[0] > 2 || answers[0].GetText() != "" {
			return nil
		}
		idx := answers[0].Options[0]
		query := "UPDATE import_options SET testing=$2 WHERE project_id=$1 AND testing=''"
		value := []string{"discover", "configure", "baseline"}[idx]
		part, title = "tests", "Testing"
		if question.ImportChoice == "environment" {
			part, title = "dependencies", "Preview permissions"
			query = "UPDATE import_options SET setup_policy=$2 WHERE project_id=$1 AND setup_policy=''"
			value = []string{"prepare", "manual", "skip"}[idx]
		}
		tag, err := tx.Exec(ctx, query, request.projectID, value)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return askInvalid("This import decision changed. Refresh the project.")
		}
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
	return err
}
