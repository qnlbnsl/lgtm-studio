package projects

import (
	"context"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// CreateRepository is a stub of the test writer.
func (s *Service) CreateRepository(context.Context, *connect.Request[webv1.CreateRepositoryRequest]) (*connect.Response[webv1.CreateRepositoryResponse], error) {
	return nil, nil
}
