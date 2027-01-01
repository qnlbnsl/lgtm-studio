package projects

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type planningHighKey struct{}

// ImportPlanning selects a ranking, never a new agent role or permission level.
func ImportPlanning(ctx context.Context) bool {
	enabled, _ := ctx.Value(planningHighKey{}).(bool)
	return enabled
}

// StartImport is called by the owner-only setup action in the transaction
// that claims the repository. A general project request cannot set this role.
func (s *Service) StartImport(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, head string, choice *web.ImportLeadChoice, parts []string, replacement bool, discovery *web.ImportDiscovery) (string, error) {
	if !validBranchName(branch) || importdestination.IsLocalBranch(branch) || request == "" || s.stages == nil {
		return "", projectError(connect.CodeFailedPrecondition, "Select the base branch for the import.")
	}
	var existing bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE repository_id=$1 AND kind='import'
 AND NOT archived AND NOT deleted AND (import_status<>$2 OR EXISTS(
 SELECT 1 FROM agents WHERE id=projects.lead_agent_id AND state='starting')))`, repo, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&existing); err != nil {
		return "", err
	}
	if existing {
		return "", projectError(connect.CodeFailedPrecondition, errImportProjectLive.Error())
	}
	msg := &web.CreateProjectRequest{RepositoryId: repo, RunnerId: machine, Kind: web.ProjectKind_PROJECT_KIND_IMPORT,
		MergeTarget: proto.String(branch), RunMode: web.RunMode_RUN_MODE_ACP.Enum(), Goal: "The import covers the repository at commit " + head + "."}
	if choice != nil {
		if !projectHarness(choice.Harness) || !validOptionalProjectText(choice.ModelId, maxProjectChoiceBytes) || !validOptionalProjectText(choice.EffortId, maxProjectChoiceBytes) ||
			choice.SignInId != nil && !leadSignInID.MatchString(choice.GetSignInId()) {
			return "", projectError(connect.CodeInvalidArgument, "Select an available import lead.")
		}
		msg.Harness, msg.ModelId, msg.EffortId, msg.SignInId = choice.Harness, choice.ModelId, choice.EffortId, choice.SignInId
	}
	// A choice of only a harness keeps the planning order and takes its best model for that harness.
	if choice == nil || choice.ModelId == nil && choice.EffortId == nil {
		ctx = context.WithValue(ctx, planningHighKey{}, true)
	}
	level, err := settingsLeadLevel(ctx, tx)
	if err != nil {
		return "", err
	}
	if level == web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return "", projectError(connect.CodeFailedPrecondition, "The lead permission is read-only. The import lead needs write access to commit the repository guide and integrate the team’s work.")
	}
	epoch, err := admitImport(ctx, tx)
	if err != nil {
		return "", err
	}
	msg.PermissionLevel = &level
	h := &importHandoff{discovery: discovery, replacement: replacement, folder: folder, request: request, head: head, items: []string{importscope.Guide}, parts: parts}
	if len(parts) > 0 {
		msg.Goal = "The import updates " + strings.Join(parts, ", ") + " at commit " + head + "."
		h.items = []string{importscope.GuideUpdate}
	}
	raw, err := s.startProjectFrom(ctx, tx, msg, level, nil, h)
	if err != nil {
		return "", createProjectError(err)
	}
	var response web.CreateProjectResponse
	if err := proto.Unmarshal(raw, &response); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_epoch=$2 WHERE id=$1", response.ProjectId, epoch); err != nil {
		return "", err
	}
	return response.ProjectId, nil
}
