package board

import (
	"context"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
)

// Apply the same gate to inventory, collection and independent acceptance.
// Tests, the repository guide and other independent work remain available.
func checkInterfacePreview(ctx context.Context, q querier, sprint sprintRow) error {
	var goal string
	if err := q.QueryRow(ctx, "SELECT goal FROM sprints WHERE id=$1 AND project_id=$2", sprint.ID, sprint.ProjectID).Scan(&goal); err != nil {
		return err
	}
	return checkPreviewForChecks(ctx, q, sprint.ProjectID, sprint.ID, acceptance.Checks("sprint/"+sprint.ID, goal, ""))
}

func checkPreviewForChecks(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) error {
	failure, err := interfaceFailure(ctx, q, project, sprint, checks)
	if err != nil || failure == nil {
		return err
	}
	return &Refusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET, Sentence: failure.Sentence, PreviewFailure: failure}
}

func interfaceFailure(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) (*web.ImportPreviewFailure, error) {
	for _, check := range checks {
		if acceptance.Tag(check, "screens") != "" || acceptance.Tag(check, "screen") != "" || acceptance.Tag(check, "components") != "" {
			return previews.SprintFailure(ctx, q, project, sprint)
		}
	}
	return nil, nil
}
