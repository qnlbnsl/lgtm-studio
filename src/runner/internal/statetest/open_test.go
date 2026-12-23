package statetest

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

func TestRetryStateLocks(t *testing.T) {
	t.Parallel()
	for _, lock := range []error{state.ErrFolderLocked, state.ErrStoreOpen} {
		t.Run(lock.Error(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				before := time.Now()
				attempts := 0
				got, err := retry(t, lock, func() (int, error) {
					attempts++
					if attempts < 3 {
						return 0, fmt.Errorf("fixture: %w", lock)
					}
					return 42, nil
				})
				if got != 42 || err != nil || attempts != 3 || time.Now() != before {
					t.Fatalf("got %d, %v after %d attempts and %v of simulated time", got, err, attempts, time.Since(before))
				}
			})
		})
	}
}

func TestRetryReturnsOtherErrorsImmediately(t *testing.T) {
	t.Parallel()
	first := errors.New("fixture failed")
	attempts := 0
	_, err := retry(t, state.ErrStoreOpen, func() (int, error) {
		attempts++
		return 0, first
	})
	if err != first || attempts != 1 {
		t.Fatalf("got %v after %d attempts", err, attempts)
	}
}
