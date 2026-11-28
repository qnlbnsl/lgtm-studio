package linktest

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestSprintFourCorruptRequiredHistoryStops(t *testing.T) {
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	r := startRelay(t, server.Link())
	logs := new(diagnostics)
	opts := newClient(t, logs)
	id := join(t, server.Clients(t), opts, r.address)
	db := openObserver(t, server)
	filename := filepath.Join(opts.StateDir, "client.db")
	seedPairedEvents(t, opts, []byte{1, 0xff})
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal("Could not read the seeded client history before starting the client.")
	}

	startClient(t, opts).expectCleanExit(t)
	requireSingleHistoryStop(t, logs, "store_failed")
	leg := receive(t, r.legs, "the admitted stream before the local stop")
	receive(t, leg.requestsDone, "the stopped client's last request")
	trace := leg.observe()
	after, err := os.ReadFile(filename)
	if !trace.welcomed || len(trace.events) != 0 || len(trace.results) != 0 || len(r.legs) != 0 ||
		err != nil || !bytes.Equal(after, before) || mark(t, db, id) != 0 {
		t.Fatal("The local history stop changed retained state, replayed traffic or retried the connection.")
	}
}

func pairedMachineWatch(t *testing.T, page lgtmv1connect.ClientServiceClient) *connect.ServerStreamForClient[webv1.WatchClientsResponse] {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	watch, err := page.WatchClients(ctx, connect.NewRequest(&webv1.WatchClientsRequest{}))
	if err != nil {
		t.Fatal("The paired machine watch did not open.")
	}
	t.Cleanup(func() { _ = watch.Close() })
	return watch
}

func requireSingleHistoryStop(t *testing.T, logs *diagnostics, code string) {
	t.Helper()
	logs.mu.Lock()
	defer logs.mu.Unlock()
	var count int
	for _, entry := range logs.entries {
		if entry.Message == "link_stopped" && entry.Code == code {
			if !strings.Contains(entry.Remedy, "Restore the original client.db history") {
				t.Fatal("The client did not tell the owner how to recover the stopped history.")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("The client emitted %d history remedies, want one.", count)
	}
}
