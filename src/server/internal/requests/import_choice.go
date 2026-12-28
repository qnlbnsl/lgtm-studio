package requests

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Import questions share the ordinary request and answer records. A suggestion
// is only a starting selection. It cannot grant execution or create a project.
func importForm(ctx context.Context, tx *store.Tx, project, agent string, req *linkv1.AskOwnerRequest, form *linkv1.QuestionAsked) error {
	if err := shapeImportForm(req, form); err != nil {
		return err
	}
	var assigned, parts, extras string
	// The owner can select the interface again after refusing previews. Only the permission for that
	// selection is asked after Define.
	err := tx.QueryRow(ctx, `SELECT p.id,p.import_extras,coalesce((SELECT o.parts FROM import_options o WHERE o.project_id=p.id),'') FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 WHERE p.id=$1 AND p.lead_agent_id=$2 AND p.import_start_commit IS NOT NULL
 AND NOT p.deleted AND NOT p.archived AND p.import_status=1 AND NOT p.import_end_requested AND (ps.phase_id='define' OR $3='environment' AND ps.phase_id='import'
 AND EXISTS(SELECT 1 FROM import_options o WHERE o.project_id=p.id AND o.setup_policy='')) FOR UPDATE`, project, agent, req.ImportChoice).Scan(&assigned, &extras, &parts)
	if errors.Is(err, pgx.ErrNoRows) {
		return askInvalid("Only the direct import lead can ask a scope question, during Define of an import in progress.")
	}
	if err != nil {
		return err
	}
	if extras != "" && req.ImportChoice != "environment" {
		return askInvalid("The owner confirmed Extras. Reuse read_import_extras for tests, coverage, design and previews. Ask a separate question only for a new decision.")
	}
	if err := discoverySettled(ctx, tx, project); err != nil {
		return err
	}
	if req.ImportChoice == "environment" {
		// The permission covers the interface paths of the saved selection and nothing else.
		if extras == "" {
			return askInvalid("Wait until the owner saves Extras. Its interface paths decide whether this question is needed.")
		}
		permission, err := importscope.ReadPermission(ctx, tx, project)
		if err != nil {
			return err
		}
		if len(permission.Components) == 0 {
			return askInvalid("The owner set no interface cell to Now in Extras. No preview runs, so no permission is needed.")
		}
		var locations []string
		var pnpm, yarn bool
		for _, component := range permission.Components {
			scope := permission.Scope(component)
			location := previewFolderLabel(scope.Folder)
			var dirs []string
			for _, file := range scope.Manifests {
				dirs = append(dirs, previewFolderLabel(path.Dir(file)))
			}
			if len(dirs) == 0 {
				location += " needs no package installation"
			} else {
				location = "Studio installs missing packages for " + location + " from " + strings.Join(dirs, ", ")
			}
			for _, file := range scope.Lockfiles {
				location += fmt.Sprintf(" (%s in %s)", path.Base(file), previewFolderLabel(path.Dir(file)))
				switch path.Base(file) {
				case "pnpm-lock.yaml":
					pnpm = true
				case "yarn.lock":
					yarn = true
				}
			}
			locations = append(locations, location)
		}
		description := "Studio runs the previews in isolation. " + strings.Join(locations, ". ") + "."
		if pnpm {
			description += " The pnpm installation can include dependencies of the workspace root."
		}
		if yarn {
			description += " Yarn Classic installs the whole workspace."
		}
		form.Questions[0].Options[0].Description = description + " System tools stay unchanged."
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
		if !slices.Contains(selected, "dependencies") && !slices.Contains(selected, "interface") {
			return askInvalid("Continue only the parts selected for this import. Reuse the other saved decisions.")
		}
	}
	var previous string
	var open bool
	err = tx.QueryRow(ctx, `SELECT c.kind,r.open FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND c.kind IN ('products','environment') AND (r.open OR (c.kind=$2 AND r.outcome=$3)) ORDER BY r.open DESC LIMIT 1`, project, req.ImportChoice, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&previous, &open)
	if errors.Is(err, pgx.ErrNoRows) {
		if req.ImportChoice == "products" {
			inv, err := readPinnedInventory(ctx, tx, project)
			if errors.Is(err, errNotWaiting) {
				return askInvalid("The inventory of the starting commit is not ready. Call read_import_extras and ask again when it lists the components.")
			}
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

func previewFolderLabel(dir string) string {
	if dir == "." {
		return "the repository root"
	}
	return fmt.Sprintf("%q", dir)
}

// noProducts is the owner's explicit selection of no product.
const noProducts = "None of these products"

// discoverySettled refuses a scope choice before the discovery of the import has its results.
func discoverySettled(ctx context.Context, q machines.Querier, project string) error {
	d, err := importscope.ReadDiscovery(ctx, q, project)
	switch {
	case err != nil || d.Settled:
		return err
	case !d.Mapped:
		return askInvalid("The architecture map comes before the owner's import choices. Continue independent discovery, then end the turn. Studio sends a message when the map is ready or the owner goes on without it.")
	}
	return askInvalid("Each discovery part needs its report before the owner's import choices. Start or recover the missing explorers, then end the turn. The owner can also go on without a part, and Studio sends a message then.")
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
	case "products":
		if len(req.Options) < 2 {
			return askInvalid("Give at least two products with reasons and component_paths. For a single product use set_read_up with single_product true.")
		}
		q.Multiple = true
		q.Header = "Which products should Studio import?"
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
	case "environment":
		if len(req.Options) != 0 || req.Multiple {
			return askInvalid("Omit options and multiple. Studio supplies the choices.")
		}
		q.OwnText = false
		q.Header = "Preview permissions for this import"
		q.Options = []*linkv1.QuestionOption{
			{Label: "Prepare when needed", Description: "Studio runs the selected previews and installs missing project packages in the isolated workspace. System tools stay unchanged."},
			{Label: "Run with existing packages", Description: "Studio runs the selected previews without installing packages. I handle any preparation."},
			{Label: "Skip previews", Description: "The app stays off. Studio installs no packages and continues independent work."},
		}
	case "testing", "coverage", "design_source", "previews":
		return askInvalid("The owner decides about tests, coverage, design and previews in Extras. Ask no question about them. Record the findings and wait until the owner saves Extras.")
	default:
		return askInvalid("Choose products or environment for import_choice.")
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
	part, title := "products", "Selected products"
	switch question.ImportChoice {
	case "products":
	case "environment":
		answers := msg.GetAnswers().GetAnswers()
		if len(answers) != 1 || len(answers[0].Options) != 1 || answers[0].Options[0] > 2 || answers[0].GetText() != "" {
			return nil
		}
		// The permission belongs to the saved selection and to the question about it.
		permission, err := importscope.ReadPermission(ctx, tx, request.projectID)
		if err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_choices WHERE project_id=$1 AND kind='environment' AND request_id=$2)",
			request.projectID, request.id).Scan(&current); err != nil {
			return err
		}
		if !current || len(permission.Components) == 0 {
			return askInvalid("This import decision changed. Refresh the project.")
		}
		part, title = "dependencies", "Preview permissions"
		tag, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=$2 WHERE project_id=$1 AND setup_policy=''",
			request.projectID, []string{"prepare", "manual", "skip"}[answers[0].Options[0]])
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return askInvalid("This import decision changed. Refresh the project.")
		}
	default:
		return nil
	}
	var labels []string
	for _, answer := range msg.GetAnswers().GetAnswers() {
		for _, index := range answer.GetOptions() {
			labels = append(labels, question.Questions[0].Options[index].Label)
		}
		if answer.GetNone() {
			labels = append(labels, noProducts)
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
