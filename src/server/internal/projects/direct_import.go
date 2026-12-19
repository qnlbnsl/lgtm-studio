package projects

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
	msg := &web.CreateProjectRequest{RepositoryId: repo, ClientId: machine, Kind: web.ProjectKind_PROJECT_KIND_WORK,
		MergeTarget: proto.String(branch), RunMode: web.RunMode_RUN_MODE_ACP.Enum(), Goal: discoveryGoal(head)}
	if choice != nil {
		if !projectHarness(choice.Harness) || !validOptionalProjectText(choice.ModelId, maxProjectChoiceBytes) || !validOptionalProjectText(choice.EffortId, maxProjectChoiceBytes) ||
			choice.SignInId != nil && !leadSignInID.MatchString(choice.GetSignInId()) {
			return "", projectError(connect.CodeInvalidArgument, "Select an available import lead.")
		}
		msg.Harness, msg.ModelId, msg.EffortId, msg.SignInId = choice.Harness, choice.ModelId, choice.EffortId, choice.SignInId
	} else {
		ctx = context.WithValue(ctx, planningHighKey{}, true)
	}
	if len(parts) > 0 {
		msg.Goal = "Update only the following parts of the existing Studio import at commit " + head + ": " + strings.Join(parts, ", ") + ". Begin Define in this project. Read .lgtm/repository.md and the saved setup first. Preserve unaffected assets and decisions. Use only the assigned discovery workers for selected parts and their prerequisites. Studio handles Architecture only if selected. Keep the repository guide current. Ask only about choices required for this update. Do not install packages or run tests without this import's explicit choice."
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

func discoveryGoal(head string) string {
	return strings.Join([]string{
		"Import this repository from commit " + head + ". You are the import project lead. The owner already started this project. There is no repository survey or promoted conversation. Begin Define.",
		"Start independent read-only discovery workers in parallel as capacity permits. Set discovery_part to products, dependencies, interface or tests, one worker per part. Studio handles Architecture separately. Do not start a map yourself. Use start_worker with role builder, permission_level read_only, read_only_boundary true, in_lead_checkout true, required_capabilities [read_only_scouting], complexity medium, complexity_reason and the relevant work_area. Escalate only unresolved assignments to high complexity with the exact question, prior findings and a reason. Use no sprint_id, task_id or branch. Start each task with Subject: and its short name. Collect their reports through Studio. Reuse completed findings. Release completed workers after saving their findings. If capacity is limited, run the remaining assignments as slots open. An incomplete search is not evidence of absence. Do not poll.",
		"Products: identify active products, entry points, instructions, shared code and retired examples. Dependencies: identify tools, lockfiles, versions and missing prerequisites. Interface: find actual screens, components, design sources and sample data. Tests: discover suites, commands, platforms and prerequisites without running them.",
		"Each report must include the commit, supporting paths and gaps. Read only during discovery. No installs, test runs, app launches, product edits or product plans. Never claim a complete architecture map from a folder listing.",
		"Expand statement 1 for a portable, secret-free .lgtm/repository.md guide. Use import_choice testing when suites exist. Use import_choice environment before package preparation for requested previews. Resolve product selection, UI scope and external design sources with the owner before adding optional deliverables. Group related decisions. Preserve explicit skips. Studio writes .lgtm/studio.json. Never request approval for that file or ask whether to start this project again.",
	}, "\n\n")
}
