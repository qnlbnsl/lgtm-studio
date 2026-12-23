package agents

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// Promotion relies on handle-relative file operations and atomic exchange.
// Leave all state with the worker that owns the original checkout and ledger.
const promotionConflictMessage = "Chat promotion is unavailable on the native Windows client."

var errPromotionUnsupported = errors.New(promotionConflictMessage)

func StageChatPromotion(context.Context, string, string, string, *linkv1.StageChatPromotion) (*linkv1.StageChatPromotionReply, *linkv1.CallError) {
	return nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: promotionConflictMessage}
}

func completeChatPromotion(context.Context, string, string, *linkv1.StartAgent) error {
	return errPromotionUnsupported
}

func (*Options) startPromotionLedger(context.Context, string, *folders.Reserved) (*promotionLedger, error) {
	return nil, errPromotionUnsupported
}

// The common transcript decoder checks for a non-nil ledger before capture.
// No ledger can open here, and the decoder never retains promotion evidence.
type promotionLedger struct{}
type promotionFrame struct{ input []byte }

func (*promotionLedger) observe(context.Context, toolFrame, promotionFrame) {}
func (*promotionFrame) capture(*acpDecoder, string) func()                  { return func() {} }
