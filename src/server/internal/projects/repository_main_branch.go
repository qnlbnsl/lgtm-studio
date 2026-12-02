package projects

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// UpdateRepository changes a repository's main branch in one keyed write. It is the owner's
// correction of the branch that the first checkout or clone reported (issue 1885). RequestMerge
// reads the main branch at each request, so a merge into the new main branch waits for the owner
// from the next request on. The server does not ask a machine whether the branch exists.
func (s *Service) UpdateRepository(ctx context.Context, req *connect.Request[webv1.UpdateRepositoryRequest]) (*connect.Response[webv1.UpdateRepositoryResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.RepositoryId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	if !validBranchName(msg.MainBranch) {
		return nil, projectBranchError()
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceUpdateRepositoryProcedure,
		msg.RepositoryId, msg.MainBranch)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var current string
		err := tx.QueryRow(ctx, "SELECT main_branch FROM repositories WHERE id = $1 FOR UPDATE", msg.RepositoryId).
			Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errTrackRepositoryMissing
		}
		if err != nil {
			return nil, err
		}
		if current != msg.MainBranch {
			if _, err := tx.Exec(ctx, "UPDATE repositories SET main_branch = $2 WHERE id = $1",
				msg.RepositoryId, msg.MainBranch); err != nil {
				return nil, err
			}
			if err := recordRepository(ctx, tx, msg.RepositoryId); err != nil {
				return nil, err
			}
		}
		repository, found, err := loadRepository(ctx, tx, msg.RepositoryId)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errTrackRepositoryMissing
		}
		return proto.Marshal(&webv1.UpdateRepositoryResponse{Repository: repository})
	})
	if err != nil {
		return nil, trackError(err)
	}
	var response webv1.UpdateRepositoryResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}
