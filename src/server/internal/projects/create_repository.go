package projects

import (
	"context"
	"path"
	"regexp"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	repositoryNamePattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	errRepositoryRootUnusable = store.NewDomainError("The folder path cannot be used.")
)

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
