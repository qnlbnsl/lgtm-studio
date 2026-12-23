package runnertest

import (
	"context"
	"io"
)

// ObserveRefusedArchives reports each adapter archive that a runner without a
// agent supervisor fixture asked for, and returns the function that removes the observer.
func ObserveRefusedArchives(observe func()) func() {
	previous := refuseAdapterArchive
	refuseAdapterArchive = func(ctx context.Context, address string) (io.ReadCloser, error) {
		observe()
		return previous(ctx, address)
	}
	return func() { refuseAdapterArchive = previous }
}
