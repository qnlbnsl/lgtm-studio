package machines

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// lockedBuffer collects the process log while the service writes it from other goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestWatchRunnersOwnFollowerReportsToTheLog covers issue 1665.
// A service without the shared follower starts one for its watch, and an outage of that follower reaches the log.
func TestWatchRunnersOwnFollowerReportsToTheLog(t *testing.T) {
	// Serial. The test replaces the process logger.
	logged := new(lockedBuffer)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	f := newRunnersWatchFixture(t)
	httpClient, url, _ := f.serve(t, 0, 0)
	stream, err := openRunnersWatch(t, lgtmv1connect.NewRunnerServiceClient(httpClient, url), f.cookie, 15*time.Second)
	if err != nil {
		t.Fatalf("Opening WatchRunners with a live session failed: %v", err)
	}
	nextRunnersWatchMessage(t, stream, "the snapshot")

	// The watch's own follower listens on a connection of its own. Ending that connection is an outage of the listener.
	storetest.Poll(t, "the end of the watch follower's listening connection", func() bool {
		var ended int
		err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE pg_terminate_backend(pid)) FROM pg_stat_activity
WHERE datname = current_database() AND query = 'LISTEN lgtm_feed_changed'`).Scan(&ended)
		})
		return err == nil && ended > 0
	})
	storetest.Poll(t, "the outage in the process log", func() bool {
		text := logged.String()
		return strings.Contains(text, ownFollowerReport) && strings.Contains(text, store.ErrFeedListenerLost.Error())
	})
}
