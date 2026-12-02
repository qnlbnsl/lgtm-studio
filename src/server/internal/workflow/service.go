package workflow

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxProjectIDBytes bounds a project identifier that GetWorkflow looks up.
const maxProjectIDBytes = 128

// Service answers the calls of the Workflow part. The Board part mounts WorkService and passes
// GetWorkflow to it.
type Service struct {
	db      *store.Store
	library *Library
}

// NewService returns the service of the Workflow part.
func NewService(db *store.Store, library *Library) *Service {
	return &Service{db: db, library: library}
}

// Library returns the library that finds a project's effective workflow.
func (s *Service) Library() *Library { return s.library }

// ForProject returns the effective workflow of a project, read inside the caller's transaction.
// It returns a not_found error when the project does not exist.
func (s *Service) ForProject(ctx context.Context, q Querier, projectID string) (Effective, error) {
	if projectID == "" || len(projectID) > maxProjectIDBytes || strings.ContainsRune(projectID, 0) {
		return Effective{}, connect.NewError(connect.CodeInvalidArgument, errors.New("The project identifier is not valid."))
	}
	var repositoryID string
	err := q.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", projectID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Effective{}, connect.NewError(connect.CodeNotFound, errors.New("The project was not found."))
	}
	if err != nil {
		return Effective{}, err
	}
	return s.library.Effective(repositoryID), nil
}

// GetWorkflow returns a project's effective workflow, the file it came from, its SHA-256, and
// the reason of each override that was not valid.
func (s *Service) GetWorkflow(ctx context.Context, req *connect.Request[webv1.GetWorkflowRequest]) (*connect.Response[webv1.GetWorkflowResponse], error) {
	var effective Effective
	var refusal error
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		effective, refusal = s.ForProject(ctx, tx, req.Msg.GetProjectId())
		return refusal
	})
	// The store removes a foreign error's details, so the service's own refusal is kept.
	var own *connect.Error
	if errors.As(refusal, &own) {
		return nil, own
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server could not read the project."))
	}
	return connect.NewResponse(effective.Response()), nil
}
