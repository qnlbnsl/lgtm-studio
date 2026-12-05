package projects

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ListProjectsForTest reads the snapshot of the projects watch.
func ListProjectsForTest(ctx context.Context, tx *store.ReadTx) ([]*webv1.Project, error) {
	return listProjects(ctx, tx)
}

// LoadRepositoryForTest reads one repository's projection, or nil when it does not exist.
func LoadRepositoryForTest(ctx context.Context, q machines.Querier, id string) (*webv1.Repository, error) {
	repository, _, err := loadRepository(ctx, q, id)
	return repository, err
}
