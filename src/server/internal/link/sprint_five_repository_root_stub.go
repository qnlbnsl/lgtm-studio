package link

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// prepareRepositoryRootFacts is a stub of the test writer for the Machines input boundary.
func prepareRepositoryRootFacts(*linkv1.Facts, machines.Approval, uint64, uint64) *linkv1.Facts {
	return nil
}

// CurrentRepositoryRoot is a stub of the test writer for the locked root lookup.
func (*State) CurrentRepositoryRoot(context.Context, *store.Tx, string) (string, error) {
	return "", nil
}
