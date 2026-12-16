// Package link carries typed calls between the server and the warehouse agent.
package link

import (
	"context"

	"example.com/shop/gen/shopv1"
)

var outbox = make(chan *shopv1.WorkerCall, 16)

// SendReindex asks the agent to rebuild one index.
func SendReindex(_ context.Context, index string) {
	outbox <- &shopv1.WorkerCall{Kind: &shopv1.WorkerCall_Reindex{Reindex: &shopv1.Reindex{Index: index}}}
}

// SendReceipt asks the agent to print a receipt.
func SendReceipt(_ context.Context, order string) {
	call := &shopv1.WorkerCall{}
	call.Kind = &shopv1.WorkerCall_SendReceipt{SendReceipt: &shopv1.SendReceipt{Order: order}}
	outbox <- call
}
