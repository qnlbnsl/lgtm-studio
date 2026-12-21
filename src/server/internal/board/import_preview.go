package board

import (
	"context"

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
	for _, check := range acceptance.Checks("sprint/"+sprint.ID, goal, "") {
		if acceptance.Tag(check, "design") == "" && acceptance.Tag(check, "screens") == "" && acceptance.Tag(check, "screen") == "" && acceptance.Tag(check, "components") == "" {
			continue
		}
		failure, err := previews.ImportFailure(ctx, q, sprint.ProjectID)
		if err != nil {
			return err
		}
		if failure != nil {
			return importProblem(failure.Sentence)
		}
		break
	}
	return nil
}
