package projects

import (
	"context"
	"path"
	"regexp"
	"strings"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	repositoryNamePattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	errRepositoryRootUnusable = store.NewDomainError("The folder path cannot be used.")
	// errRepositoryNameReserved refuses to make or clone a repository whose folder would take a
	// folder that the client keeps in its repositories folder.
	errRepositoryNameReserved = store.NewDomainError("A repository on a machine cannot be named merges or worktrees.")
)

// reservedRepositoryFolders are the folders that the client keeps in its repositories folder: the
// temporary worktrees of merges and the worktrees of agents. A clone or a new repository under one
// of these names would share its folder with them. The names count in any case, because a macOS
// file system ignores case by default.
var reservedRepositoryFolders = []string{"merges", "worktrees"}

func reservedRepositoryName(name string) bool {
	for _, reserved := range reservedRepositoryFolders {
		if strings.EqualFold(name, reserved) {
			return true
		}
	}
	return false
}

type repositoryRootReader interface {
	CurrentRepositoryRoot(context.Context, *store.Tx, string) (string, error)
}

// CreateRepository starts or replays a keyed repository creation on a machine.
func (s *Service) CreateRepository(ctx context.Context, req *connect.Request[webv1.CreateRepositoryRequest]) (*connect.Response[webv1.CreateRepositoryResponse], error) {
	var response webv1.CreateRepositoryResponse
	if err := s.runFolderOperation(ctx, req.Header(), folderRequest{
		kind: "create", procedure: lgtmv1connect.ProjectServiceCreateRepositoryProcedure,
		machineID: req.Msg.GetClientId(), requestedName: req.Msg.GetName(),
	}, &response); err != nil {
		return nil, err
	}
	return connect.NewResponse(&response), nil
}

func validRepositoryCreationName(name string) bool {
	return name != "." && name != ".." && repositoryNamePattern.MatchString(name)
}

func (s *Service) repositoryCreationRoot(ctx context.Context, tx *store.Tx, machineID, name string) (string, error) {
	reader, ok := s.commands.(repositoryRootReader)
	if !ok {
		return "", errRepositoryRootUnusable
	}
	root, err := reader.CurrentRepositoryRoot(ctx, tx, machineID)
	if err != nil {
		return "", err
	}
	if len(root) > maxResolvedPathBytes || !validFolderFactText(root) || !path.IsAbs(root) || path.Clean(root) != root {
		return "", errRepositoryRootUnusable
	}
	child := path.Join(root, name)
	if path.Dir(child) != root || len(child) > maxResolvedPathBytes {
		return "", errRepositoryRootUnusable
	}
	return root, nil
}
