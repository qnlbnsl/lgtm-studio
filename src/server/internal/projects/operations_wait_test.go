package projects_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// TestProjectOperationWaitReadLost loses the reply to the commit of a waiting read, after the
// acceptance has committed. The waiting read writes nothing, so the call answers with the fixed
// sentence for an unavailable database, not with the uncertain outcome of a write. A retry with
// the same key then recovers the settled result (issue 1704).
func TestProjectOperationWaitReadLost(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	config := f.config.Copy()
	var armed, dropped atomic.Bool
	dial := config.ConnConfig.DialFunc
	config.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &operationCommitWire{Conn: conn, armed: &armed, dropped: &dropped}, nil
	}
	s := f.service(t, openOperationStore(t, config), f.state)
	call := operationCall{key: "lost-wait-read-fixture", machine: f.machine, path: "/workspace/checkout"}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	task := call.start(t, ctx, s)
	// The acceptance is visible, so its commit was sent before the fixture arms; the next commit
	// on the service's Store is that of a waiting read.
	id, _ := f.awaitOperation(t, call, task)
	armed.Store(true)
	result := task.Wait(t)
	if !dropped.Load() {
		t.Fatal("The fixture did not lose the reply to a waiting read's commit.")
	}
	requireOperationRefusal(t, result, connect.CodeUnavailable, operationDatabase)

	want := f.settleFixtureReply(t, id, inspectOperationReply())
	requireOperationReply(t, call.run(t.Context(), s, call.key), want)
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
}
