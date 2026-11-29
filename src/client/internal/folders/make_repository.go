package folders

import (
	"context"
	"errors"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// RepositoryOptions is the test writer's stub for the creation callbacks.
type RepositoryOptions struct {
	SafeKey           func(string) bool
	InitGit           func(context.Context, *os.File) error
	CanPublish        func() bool
	BeforeRootRecheck func(context.Context) error
	AfterPublish      func(context.Context) error
}

// ErrRepositoryExpired is the test writer's stub for prepublication expiry.
var ErrRepositoryExpired = errors.New("repository creation expired")

// MakeRepository is the test writer's stub for local repository creation.
func MakeRepository(context.Context, string, *linkv1.MakeRepository, RepositoryOptions) (*linkv1.FolderFacts, linkv1.RepositoryRefusal, error) {
	return nil, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_UNSPECIFIED, nil
}

// InitRepositoryMain is the test writer's stub for the private folder-init role.
func InitRepositoryMain() int { return 0 }

// RunRepositoryInit is the test writer's stub for the descriptor handoff.
func RunRepositoryInit(context.Context, string, *os.File) error { return nil }
