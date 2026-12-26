package requests

import (
	"context"
	"errors"

	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// onlyInterface reports whether two selections hold the same cells and suites, and differ at most
// in the timing of interface cells.
func onlyInterface(saved, next *web.ImportExtras) bool {
	type cell struct {
		part      web.ImportPart
		component string
	}
	timing := map[cell]web.ImportExtraChoice_Timing{}
	for _, c := range saved.Cells {
		timing[cell{c.Part, c.Component}] = c.Timing
	}
	if len(timing) != len(next.Cells) {
		return false
	}
	for _, c := range next.Cells {
		was, found := timing[cell{c.Part, c.Component}]
		if !found || was != c.Timing && c.Part != web.ImportPart_IMPORT_PART_INTERFACE {
			return false
		}
	}
	return true
}

// reconsiderPreviews saves the owner's decision after Skip previews. The confirmed choices about
// tests stay as they are.
func (s *Service) reconsiderPreviews(ctx context.Context, tx *store.Tx, project, machine, lead string, saved, next *web.ImportExtras) error {
	if !onlyInterface(saved, next) {
		return errNotOffered
	}
	working, err := board.ReconsiderPreviews(ctx, tx, project, next)
	if errors.Is(err, board.ErrNoPreviewDecision) {
		// A second window can repeat a decision that is already saved.
		if proto.Equal(saved, next) {
			return nil
		}
		return errNotWaiting
	}
	if err != nil || !working || s.notifyExtras == nil {
		return err
	}
	text := "The owner moved the interface to later after refusing previews. Use read_import_extras and continue the import without the interface. Call finish_import when every other selected part is verified and delivered."
	if len(importscope.NowPaths(next, web.ImportPart_IMPORT_PART_INTERFACE)) > 0 {
		text = "The owner selected the interface again after refusing previews. Use read_import_extras, then ask for the preview permission again with ask_owner and import_choice environment."
	}
	return s.notifyExtras(ctx, tx, machine, lead, lead, text)
}
