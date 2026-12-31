package machines

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Presence describes the saved connection, its liveness and recent failed requests.
type Presence struct {
	StreamID                                       string
	Generation                                     int64
	ConnectedAt, LastHeardAt                       time.Time
	Address                                        string
	CPUPercent, MemoryPercent, DiskPressurePercent *uint32
	ReservedThreads, WorkerCores                   uint32
	// LoadAt is when the machine reported that load.
	LoadAt                           *time.Time
	FactsReceived, HarnessesReceived bool
	Held                             bool
	FailedRequests                   []*lgtmv1.FailedRunnerRequest
}

// maxLoadAge is three reports of the load, and the silence after which a connection ends.
const maxLoadAge = 30 * time.Second

// CurrentMemoryPercent returns the used memory of the machine, or nil when its last reading is
// too old to plan work with.
func (p Presence) CurrentMemoryPercent() *uint32 {
	if p.LoadAt == nil || time.Since(*p.LoadAt) > maxLoadAge {
		return nil
	}
	return p.MemoryPercent
}

type Link interface {
	Presence(context.Context, Querier, []string) (map[string]Presence, error)
	Forget(context.Context, *store.Tx, string) error
}

// CommandQueue saves a command in the caller's machine write.
type CommandQueue interface {
	Enqueue(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) error
}
