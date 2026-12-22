package link

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	bolt "go.etcd.io/bbolt"
)

// An unsafe client.db ends the client with a line that names what is wrong with the file, not
// with the bare line of a plain store failure (issue 1696).
func TestRunNamesAnUnsafeStoreFile(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		dials := countRecoveryDials(t)
		f.seed(t, fixtureFactsPayload(t, "saved"))
		if err := os.Chmod(f.file(), 0o640); err != nil {
			t.Fatal("could not expose the fixture store to its group")
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		outcome, err := Run(ctx, f.opts)
		if outcome != RunStopped || !errors.Is(err, ErrStoreUnsafe) {
			t.Errorf("Run returned outcome %v and error %v, want RunStopped and ErrStoreUnsafe", outcome, err)
		}
		if got := dials.Load(); got != 0 {
			t.Errorf("an unsafe store initialized transport %d times, want zero", got)
		}
		unsafe := 0
		for _, line := range f.diagnostics(t) {
			if line.Code == "store_failed" {
				t.Error("an unsafe store was logged as a plain store failure")
			}
			if line.Level == "ERROR" && line.Msg == "link_stopped" && line.Code == "store_unsafe" &&
				strings.Contains(line.Message, "0600") && strings.Contains(line.Message, "client.db") {
				unsafe++
			}
		}
		if unsafe != 1 {
			t.Errorf("the client logged %d lines that name the unsafe store, want one", unsafe)
		}
	})
}

// A failed runner shutdown does not hide the store's fault of the same stop: the log names both,
// and the returned error keeps both (issue 1792).
func TestRunnerStopFailureKeepsTheStoreFault(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	synctest.Test(t, func(t *testing.T) {
		f := newSprint5InventoryFixture(t, nil)
		f.seed(t, fixtureFactsPayload(t, "saved"))
		runnerFolder := filepath.Join(f.opts.Folder.Paths().Dir, "runner")
		t.Cleanup(swapCommit(func(*bolt.DB, func(*bolt.Tx) error) error {
			// Without its folder, the runner's recovery of descriptions fails at shutdown.
			if err := os.RemoveAll(runnerFolder); err != nil {
				t.Error("could not remove the runner's folder")
			}
			return errors.New("fixture commit failed")
		}))

		cancel, done := f.start(t)
		defer cancel()
		// A welcome that confirms an event must delete it durably, and that commit fails.
		f.welcome(t, f.next(t, 0), runWelcome(approvedApproval, 2, 1))
		result := receiveNow(t, done, "the client did not return after the store fault")
		if result.outcome != RunStopped || !errors.Is(result.err, errRunnerLifecycle) || !errors.Is(result.err, ErrStoreFailed) {
			t.Errorf("Run returned outcome %v and error %v, want RunStopped with the runner and the store errors", result.outcome, result.err)
		}
		var runnerLines, storeLines int
		for _, line := range f.diagnostics(t) {
			if line.Level != "ERROR" {
				continue
			}
			if line.Msg == "client_stop_failed" && line.Code == "runner_failed" {
				runnerLines++
			}
			if line.Msg == "link_stopped" && line.Code == "store_failed" {
				storeLines++
			}
		}
		if runnerLines != 1 || storeLines != 1 {
			t.Errorf("the stop logged %d runner failures and %d store failures, want one of each", runnerLines, storeLines)
		}
	})
}
