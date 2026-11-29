package agents

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// SettleCommand is a test writer stub.
func (*Service) SettleCommand(context.Context, *store.Tx, link.Settlement) error { return nil }

// StreamAdmitted is a test writer stub.
func (*Service) StreamAdmitted(context.Context, *store.Tx, link.Admission) error { return nil }

// applyDeferredSettlements is a test writer stub. The plan assigns its implementation to history.go.
func (*Service) applyDeferredSettlements(context.Context, *store.Tx, string) error { return nil }
