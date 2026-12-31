package runnertest

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/serve"
)

// ServeDrawings connects an isolated checkout and drawing engine to a test link.
func ServeDrawings(ctx context.Context, workspace, state, worker string, stream serve.Stream) error {
	loc := checkout.Locator{Workspace: workspace, StateDir: state}
	engine := designsession.New([]string{worker})
	defer engine.Close()
	rooms := designroom.New(engine, loc)
	defer rooms.Close()
	return serve.New(serve.Options{Locator: loc, Designs: rooms}).Serve(ctx, stream)
}
