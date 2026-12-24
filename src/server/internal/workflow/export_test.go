package workflow

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RunView is the run of a project as the website watches it.
var RunView = (*Service).runView

// StartAgain asks for the run of the newest attempt of a step once more, as a repeated request does.
func (s *Service) StartAgain(ctx context.Context, tx *store.Tx, projectID, stepID string) error {
	r, _, err := newestRun(ctx, tx, projectID)
	if err != nil {
		return err
	}
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return err
	}
	return s.startChild(ctx, tx, r, Step(r.workflow, stepID), attempts[stepID].number)
}
