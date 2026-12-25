package projects

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// The limits of a workspace. Its text becomes the text of a project's level of agent files, so
// both have the same limit.
const (
	maxWorkspaceRepositories = 8
	maxWorkspaceTextBytes    = 12 << 10
	workspacesTopic          = "workspaces"
	// workspacesRefreshKey asks every watch for a new snapshot.
	workspacesRefreshKey = "!refresh"
)

var (
	errWorkspaceMissing = store.NewDomainError("The workspace was not found.")
	errWorkspaceChanged = store.NewDomainError("The workspace changed since it was read.")
	errWorkspaceMember  = store.NewDomainError("The repository is not in this workspace.")
	// ErrProjectFilesTooLarge refuses a project whose agent files have no room for the text of its
	// workspace.
	ErrProjectFilesTooLarge = store.NewDomainError("The agent files of the project would be larger than 1 MiB.")
)

var _ lgtmv1connect.WorkspaceServiceHandler = (*Service)(nil)

// ProjectText stores the first text of a new project's level of agent files, in the write that
// creates the project.
type ProjectText func(ctx context.Context, tx *store.Tx, projectID, text string) error

// SetProjectText installs the Agent files part's store of a new project's text before the service
// starts serving.
func (s *Service) SetProjectText(save ProjectText) {
	s.projectText = save
}

const workspaceSelect = `
SELECT w.id, w.name, w.instructions, w.revision,
    ARRAY(SELECT m.repository_id FROM workspace_repositories m WHERE m.workspace_id = w.id ORDER BY m.position)
FROM workspaces w`

func scanWorkspace(row pgx.Row) (*webv1.Workspace, error) {
	var workspace webv1.Workspace
	var revision int64
	if err := row.Scan(&workspace.Id, &workspace.Name, &workspace.Instructions, &revision, &workspace.RepositoryIds); err != nil {
		return nil, err
	}
	workspace.Revision = uint64(revision)
	return &workspace, nil
}

func loadWorkspace(ctx context.Context, q machines.Querier, id string) (*webv1.Workspace, bool, error) {
	workspace, err := scanWorkspace(q.QueryRow(ctx, workspaceSelect+" WHERE w.id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return workspace, err == nil, err
}

// WatchWorkspaces streams every workspace and each later change for a live session.
func (s *Service) WatchWorkspaces(ctx context.Context, _ *connect.Request[webv1.WatchWorkspacesRequest],
	stream *connect.ServerStream[webv1.WatchWorkspacesResponse]) error {
	source := watch.Source[*webv1.Workspace]{
		Topic:      workspacesTopic,
		RefreshKey: workspacesRefreshKey,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Workspace, error) {
			rows, err := tx.Query(ctx, workspaceSelect+" ORDER BY w.name, w.id")
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Workspace, error) { return scanWorkspace(row) })
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Workspace, bool, error) {
			return loadWorkspace(ctx, tx, id)
		},
	}
	return serveProjectWatch(ctx, s, source, func(message watch.Message[*webv1.Workspace]) error {
		response := &webv1.WatchWorkspacesResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchWorkspacesResponse_All{All: &webv1.WorkspaceList{Workspaces: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchWorkspacesResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchWorkspacesResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

func validWorkspace(msg *webv1.SaveWorkspaceRequest) bool {
	if msg == nil || (msg.WorkspaceId == "") != (msg.BaseRevision == 0) || msg.BaseRevision >= 1<<63 ||
		(msg.WorkspaceId != "" && !projectID.MatchString(msg.WorkspaceId)) ||
		len(msg.Name) > maxProjectNameBytes || strings.TrimSpace(msg.Name) == "" || !validFolderFactText(msg.Name) ||
		len(msg.Instructions) > maxWorkspaceTextBytes || !utf8.ValidString(msg.Instructions) || strings.ContainsRune(msg.Instructions, 0) ||
		len(msg.RepositoryIds) == 0 || len(msg.RepositoryIds) > maxWorkspaceRepositories {
		return false
	}
	for i, id := range msg.RepositoryIds {
		if !projectID.MatchString(id) || slices.Contains(msg.RepositoryIds[:i], id) {
			return false
		}
	}
	return true
}

// SaveWorkspace creates or replaces a workspace in one keyed write. No project reads a workspace
// after its start, so a save reaches no project.
func (s *Service) SaveWorkspace(ctx context.Context, req *connect.Request[webv1.SaveWorkspaceRequest]) (*connect.Response[webv1.SaveWorkspaceResponse], error) {
	msg := req.Msg
	if !validWorkspace(msg) {
		return nil, projectError(connect.CodeInvalidArgument, "The name, repositories or instructions of the workspace are invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.WorkspaceServiceSaveWorkspaceProcedure,
		append([]string{msg.WorkspaceId, strconv.FormatUint(msg.BaseRevision, 10), msg.Name, msg.Instructions}, msg.RepositoryIds...)...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		// The repositories are locked before the workspace, as a removal of a repository locks them.
		rows, err := tx.Query(ctx, `
SELECT id FROM repositories WHERE id = ANY($1) AND NOT removed AND NOT scratch ORDER BY id FOR KEY SHARE`, msg.RepositoryIds)
		if err != nil {
			return nil, err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		if len(found) != len(msg.RepositoryIds) {
			return nil, errProjectRepositoryMissing
		}
		id := msg.WorkspaceId
		if id == "" {
			if id, err = store.NewID(); err != nil {
				return nil, err
			}
			_, err = tx.Exec(ctx, "INSERT INTO workspaces (id, name, instructions, revision) VALUES ($1, $2, $3, 1)",
				id, msg.Name, msg.Instructions)
		} else {
			if err = lockWorkspace(ctx, tx, id, msg.BaseRevision); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, "UPDATE workspaces SET name = $2, instructions = $3, revision = revision + 1 WHERE id = $1",
				id, msg.Name, msg.Instructions); err != nil {
				return nil, err
			}
			_, err = tx.Exec(ctx, "DELETE FROM workspace_repositories WHERE workspace_id = $1", id)
		}
		if err != nil {
			return nil, err
		}
		for position, repository := range msg.RepositoryIds {
			if _, err := tx.Exec(ctx, "INSERT INTO workspace_repositories (workspace_id, repository_id, position) VALUES ($1, $2, $3)",
				id, repository, position); err != nil {
				return nil, err
			}
		}
		if err := tx.Record(store.ChangeRef{Topic: workspacesTopic, Key: id, Change: store.Saved}); err != nil {
			return nil, err
		}
		workspace, ok, err := loadWorkspace(ctx, tx, id)
		if err != nil || !ok {
			return nil, errors.Join(err, errWorkspaceMissing)
		}
		return proto.Marshal(&webv1.SaveWorkspaceResponse{Workspace: workspace})
	})
	if err != nil {
		return nil, workspaceError(err)
	}
	var response webv1.SaveWorkspaceResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

// DeleteWorkspace deletes a workspace in one keyed write. Its repositories and projects stay.
func (s *Service) DeleteWorkspace(ctx context.Context, req *connect.Request[webv1.DeleteWorkspaceRequest]) (*connect.Response[webv1.DeleteWorkspaceResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.WorkspaceId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.WorkspaceServiceDeleteWorkspaceProcedure,
		msg.WorkspaceId, strconv.FormatUint(msg.BaseRevision, 10))
	if err != nil {
		return nil, err
	}
	if _, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := lockWorkspace(ctx, tx, msg.WorkspaceId, msg.BaseRevision); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM workspaces WHERE id = $1", msg.WorkspaceId); err != nil {
			return nil, err
		}
		return []byte{}, tx.Record(store.ChangeRef{Topic: workspacesTopic, Key: msg.WorkspaceId, Change: store.Removed})
	}); err != nil {
		return nil, workspaceError(err)
	}
	return connect.NewResponse(&webv1.DeleteWorkspaceResponse{}), nil
}

func lockWorkspace(ctx context.Context, tx *store.Tx, id string, base uint64) error {
	var revision int64
	err := tx.QueryRow(ctx, "SELECT revision FROM workspaces WHERE id = $1 FOR UPDATE", id).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return errWorkspaceMissing
	}
	if err == nil && uint64(revision) != base {
		return errWorkspaceChanged
	}
	return err
}

// workspaceText returns the text that a new project of the repository copies from the workspace.
// The caller holds the repository's lock.
func workspaceText(ctx context.Context, tx *store.Tx, workspaceID, repositoryID string) (string, error) {
	var text string
	var member bool
	err := tx.QueryRow(ctx, `
SELECT w.instructions, EXISTS (SELECT FROM workspace_repositories m WHERE m.workspace_id = w.id AND m.repository_id = $2)
FROM workspaces w WHERE w.id = $1 FOR SHARE OF w`, workspaceID, repositoryID).Scan(&text, &member)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", errWorkspaceMissing
	case err != nil:
		return "", err
	case !member:
		return "", errWorkspaceMember
	}
	return text, nil
}

// leaveWorkspaces takes removed repositories out of every workspace. The caller locked the
// repositories, and calls this before it deletes them.
func leaveWorkspaces(ctx context.Context, tx *store.Tx, repositoryIDs []string) error {
	rows, err := tx.Query(ctx, `
SELECT id FROM workspaces WHERE id IN (SELECT workspace_id FROM workspace_repositories WHERE repository_id = ANY($1))
ORDER BY id FOR UPDATE`, repositoryIDs)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM workspace_repositories WHERE repository_id = ANY($1)", repositoryIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE workspaces SET revision = revision + 1 WHERE id = ANY($1)", ids); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: workspacesTopic, Key: workspacesRefreshKey, Change: store.Saved})
}

func workspaceError(err error) error {
	switch {
	case errors.Is(err, errWorkspaceMissing), errors.Is(err, errProjectRepositoryMissing):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errWorkspaceChanged):
		return connect.NewError(connect.CodeAborted, errWorkspaceChanged)
	default:
		return folderOperationError(err)
	}
}
