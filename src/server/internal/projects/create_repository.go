package projects

import (
	"context"
	"regexp"
	"strings"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	repositoryNamePattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	errRepositoryRootUnusable = store.NewDomainError("The folder path cannot be used.")
	// errRepositoryNameReserved refuses to make or clone a repository whose folder would take a
	// folder that the runner keeps in its repositories folder.
	errRepositoryNameReserved = store.NewDomainError("A repository on a machine cannot be named merges or worktrees.")
	// errRepositoryDestinationAttached refuses to make a repository at a path where the server holds
	// an attached folder (issue 2033). It is the sentence of a name that exists on the machine.
	errRepositoryDestinationAttached = store.NewDomainError("That repository name already exists on the machine.")
)

// attachedDestination says whether the server holds an attached folder on the machine at the path
// where Make would put the repository name under root. A root in the home folder matches the paths
// that a creation report could name (reportedCreationPath).
func attachedDestination(ctx context.Context, tx *store.Tx, machineID, root, name string) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT resolved_path FROM repository_folders WHERE machine_id = $1`, machineID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var resolved string
		if err := rows.Scan(&resolved); err != nil {
			return false, err
		}
		if reportedCreationPath(resolved, root, name) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// reservedRepositoryFolders are the folders that the runner keeps in its repositories folder: the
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
	if err := validateCreation(req.Msg); err != nil {
		return nil, err
	}
	var response webv1.CreateRepositoryResponse
	if err := s.runFolderOperation(ctx, req.Header(), folderRequest{
		kind: "create", procedure: lgtmv1connect.ProjectServiceCreateRepositoryProcedure,
		machineID: req.Msg.GetRunnerId(), requestedName: req.Msg.GetName(), creation: req.Msg,
	}, &response); err != nil {
		return nil, err
	}
	return connect.NewResponse(&response), nil
}

func validRepositoryCreationName(name string) bool {
	return name != "." && name != ".." && repositoryNamePattern.MatchString(name)
}

func (s *Service) repositoryCreationRoot(ctx context.Context, tx *store.Tx, machineID, name string) (root string, workspace bool, err error) {
	var mounted bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('service_settings') IS NOT NULL").Scan(&mounted); err != nil {
		return "", false, err
	}
	if mounted {
		current, err := settings.Read(ctx, tx)
		if err != nil {
			return "", false, err
		}
		if root = current.GetWorkspaceFolder(); root != "" {
			workspace = true
			if !link.ValidCreationRoot(root, name, workspace) {
				return "", false, errRepositoryRootUnusable
			}
			return root, workspace, nil
		}
	}
	reader, ok := s.commands.(repositoryRootReader)
	if !ok {
		return "", false, errRepositoryRootUnusable
	}
	root, err = reader.CurrentRepositoryRoot(ctx, tx, machineID)
	if err != nil {
		return "", false, err
	}
	if !link.ValidCreationRoot(root, name, false) {
		return "", false, errRepositoryRootUnusable
	}
	return root, false, nil
}
