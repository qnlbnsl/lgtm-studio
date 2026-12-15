// Package agent takes the calls of the server on a warehouse machine.
package agent

import (
	"context"
	"log"

	"example.com/shop/gen/shopv1"
)

// Agent takes the calls of the server.
type Agent struct {
	inbox chan *shopv1.WorkerCall
}

// New returns an agent.
func New() *Agent { return &Agent{inbox: make(chan *shopv1.WorkerCall, 16)} }

// Run takes calls until the context ends.
func (a *Agent) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case call := <-a.inbox:
			a.dispatch(call)
		}
	}
}

// supported says whether this agent answers a call. It names the arms and handles none.
func supported(workerCall *shopv1.WorkerCall) bool {
	switch workerCall.GetKind().(type) {
	case *shopv1.WorkerCall_Reindex, *shopv1.WorkerCall_SendReceipt:
		return true
	}
	return false
}

// dispatch runs one call of the server.
func (a *Agent) dispatch(workerCall *shopv1.WorkerCall) {
	if ping := workerCall.GetPing(); ping != nil {
		log.Println("ping")
		return
	}
	if !supported(workerCall) {
		return
	}
	switch kind := workerCall.GetKind().(type) {
	case *shopv1.WorkerCall_Reindex:
		log.Println("reindex", kind.Reindex.GetIndex())
	case *shopv1.WorkerCall_SendReceipt:
		log.Println("receipt", kind.SendReceipt.GetOrder())
	}
}
