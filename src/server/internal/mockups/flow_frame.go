package mockups

import (
	"context"
	"slices"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// OpenDesignFlowFrame serves a page from the repository's current recorded design and its commit.
func (s *Service) OpenDesignFlowFrame(ctx context.Context, req *connect.Request[webv1.OpenDesignFlowFrameRequest]) (*connect.Response[webv1.OpenDesignFlowFrameResponse], error) {
	msg := req.Msg
	t, err := newTarget("", msg.GetRepositoryId())
	if err != nil || !validCommit(msg.GetCommit()) || !validPath(msg.GetPath()) {
		return nil, publicError(errInvalid)
	}
	var design designRevision
	err = s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if _, err := resolveTarget(ctx, tx, t, false); err != nil {
			return err
		}
		revision, err := selectDesign(ctx, tx, t.repositoryID)
		if err != nil {
			return err
		}
		if revision.record.GetCommit() != msg.GetCommit() {
			return errStale
		}
		if !slices.ContainsFunc(revision.record.GetFlows(), func(flow *linkv1.DesignFlowRecord) bool {
			return flow.GetScreen() == msg.GetScreen() && flow.GetState() == msg.GetState() && flow.GetPath() == msg.GetPath()
		}) {
			return errNotFound
		}
		design = revision
		return nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	handler := display.CommitPage(msg.GetPath(), func(ctx context.Context, name string) ([]byte, error) {
		return s.readSaved(ctx, design.place, design.record.GetCommit(), name)
	})
	frame, err := s.openPage(ctx, t, handler, design.place, design.record.GetCommit(), msg.GetPath(), "")
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.OpenDesignFlowFrameResponse{Frame: frame}), nil
}
