package projects

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"google.golang.org/protobuf/proto"
)

const directBranch = "lgtm-studio-import"

type planningHighKey struct{}

// ImportPlanning selects a ranking, never a new agent role or permission level.
func ImportPlanning(ctx context.Context) bool {
	enabled, _ := ctx.Value(planningHighKey{}).(bool)
	return enabled
}

// StartImport is called by the owner-only setup action in the transaction
// that claims the repository. A general project request cannot set this role.
func (s *Service) StartImport(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, head string, choice *web.ImportLeadChoice, parts []string) (string, error) {
	if !validBranchName(branch) || branch == directBranch || request == "" || s.stages == nil {
		return "", projectError(connect.CodeFailedPrecondition, "Select the base branch for the import.")
	}
	var existing bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE repository_id=$1 AND kind='import' AND NOT archived AND NOT deleted)", repo).Scan(&existing); err != nil {
		return "", err
	}
	if existing {
		return "", projectError(connect.CodeFailedPrecondition, "This repository already has an import project.")
	}
	msg := &web.CreateProjectRequest{RepositoryId: repo, ClientId: machine, Kind: web.ProjectKind_PROJECT_KIND_IMPORT,
		MergeTarget: proto.String(branch), RunMode: web.RunMode_RUN_MODE_ACP.Enum(), Goal: discoveryGoal(head, parts)}
	if choice != nil {
		if !projectHarness(choice.Harness) || !validOptionalProjectText(choice.ModelId, maxProjectChoiceBytes) || !validOptionalProjectText(choice.EffortId, maxProjectChoiceBytes) ||
			choice.SignInId != nil && !leadSignInID.MatchString(choice.GetSignInId()) {
			return "", projectError(connect.CodeInvalidArgument, "Select an available import lead.")
		}
		msg.Harness, msg.ModelId, msg.EffortId, msg.SignInId = choice.Harness, choice.ModelId, choice.EffortId, choice.SignInId
	} else {
		ctx = context.WithValue(ctx, planningHighKey{}, true)
	}
	level, err := settingsLeadLevel(ctx, tx)
	if err != nil {
		return "", err
	}
	msg.PermissionLevel = &level
	h := &importHandoff{folder: folder, request: request, head: head, items: []string{"Document the repository"}, parts: parts}
	if len(parts) > 0 {
		h.items = []string{"Update repository guide"}
	}
	raw, err := s.startProjectFrom(ctx, tx, msg, level, nil, h)
	if err != nil {
		return "", createProjectError(err)
	}
	var response web.CreateProjectResponse
	if err := proto.Unmarshal(raw, &response); err != nil {
		return "", err
	}
	return response.ProjectId, nil
}

// discoveryParts is shared by the opening prompt and the saved assignments.
// The guide always needs a product inventory. Studio owns the architecture job.
func discoveryParts(parts []string) []string {
	if len(parts) == 0 {
		return []string{"products", "dependencies", "interface", "tests", "architecture"}
	}
	result := []string{"products"}
	if slices.Contains(parts, "dependencies") || slices.Contains(parts, "tests") || slices.Contains(parts, "interface") {
		result = append(result, "dependencies")
	}
	for _, part := range []string{"interface", "tests", "architecture"} {
		if slices.Contains(parts, part) {
			result = append(result, part)
		}
	}
	return result
}

func discoveryGoal(head string, parts []string) string {
	opening := "Import this repository from commit " + head + ". You are the import project lead. The owner already started this project. There is no repository survey or promoted conversation. Begin Define."
	scope := "Expand statement 1 for a portable, secret-free .lgtm/repository.md guide. Use the confirmed Extras scope for optional deliverables."
	if len(parts) > 0 {
		opening = "Update only the following parts of the existing Studio import at commit " + head + ": " + strings.Join(parts, ", ") + ". Begin Define in this project. Read .lgtm/repository.md and the saved setup first. Preserve unaffected assets and decisions."
		scope = "Keep the repository guide current. Ask only about choices required for this update. Do not install packages or run tests without this import's explicit choice."
	}
	sections := []string{opening,
		"Check read_import_extras on startup and resume. Resolve Products first. For one product, record single_product with set_read_up during Define without asking the owner. For several products, use ask_owner with import_choice products. Include component_paths for each option, including shared dependencies. Wait for the answer before other import choices. After the owner finishes Extras, discovery ends and all scope questions have answers, set import_scope_ready to true in the final write_end_result. Then wait for owner approval.",
		"Start independent read-only discovery workers in parallel as capacity permits, one per assignment below. Use start_worker with role explorer, permission_level read_only, read_only_boundary true, in_lead_checkout true, required_capabilities [read_only_scouting], complexity medium, complexity_reason and the relevant work_area. Escalate only unresolved assignments to high complexity with the exact question, prior findings and a reason. Use no sprint_id, task_id or branch. Start each task with Subject: and its short name. Collect reports through Studio. Reuse completed findings. Release completed workers after saving their findings. As slots open start the remaining assignments. Do not poll."}
	for _, part := range discoveryParts(parts) {
		if task, ok := roles.DiscoveryTask(part); ok {
			sections = append(sections, "Set discovery_part to "+part+". "+task)
		} else {
			sections = append(sections, "Studio handles Architecture separately. Do not start a map yourself.")
		}
	}
	if len(parts) == 0 || slices.Contains(parts, "tests") {
		scope += " Consult read_import_extras first. Use import_choice testing only while Extras is undecided and suites exist."
	}
	if len(parts) == 0 || slices.Contains(parts, "interface") || slices.Contains(parts, "dependencies") {
		scope += " Use import_choice environment before package preparation for requested previews."
	}
	return strings.Join(append(sections,
		"Each report must include the commit, supporting paths and gaps. Read only during discovery. No installs, test runs, app launches, product edits or product plans. Never claim a complete architecture map from a folder listing.",
		scope+" Reuse confirmed Extras for every scope decision. Preserve explicit skips. Studio writes .lgtm/studio.json. Never request approval for that file or ask whether to start this project again."), "\n\n")
}
