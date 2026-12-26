package link

import (
	"context"
	"errors"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// writeStream retries only admission to the writer and the machine lock.
// Once write starts, even a timeout may follow a send or an unconfirmed commit.
func (s *State) writeStream(ctx context.Context, machineID, streamID string, limit time.Duration, write func(context.Context, *store.Tx, machines.Machine) error) error {
	controls, _ := ctx.Value(streamControlsKey{}).(*streamControls)
	wait := commandSendLimit
	if controls != nil && controls.writerWait > 0 {
		wait = controls.writerWait
	}
	for {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		attempt, cancel := context.WithCancelCause(ctx)
		timer := time.AfterFunc(wait, func() { cancel(errDatabaseUnavailable) })
		locked := false
		err := s.store.Write(attempt, func(ctx context.Context, tx *store.Tx) error {
			machine, err := s.registry.Lock(ctx, tx, machineID)
			if err == machines.ErrNoMachine {
				return ErrUnknownMachine
			}
			if err != nil {
				return err
			}
			if !timer.Stop() {
				return context.Canceled
			}
			locked = true
			if limit > 0 {
				// The transport needs an absolute deadline. Keep the same limit
				// on the enclosing transaction through its commit.
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, limit)
				defer stop()
				timer.Reset(limit)
			}
			s.locked(ctx, machineID)
			if err := checkCurrentStream(ctx, tx, machineID, streamID); err != nil {
				return err
			}
			return write(ctx, tx, machine)
		})
		expired := !timer.Stop()
		cancel(nil)
		if err == nil {
			return nil
		}
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if locked || (!expired && !store.Retryable(err)) {
			if errors.Is(err, context.DeadlineExceeded) || context.Cause(attempt) == errDatabaseUnavailable {
				return errDatabaseUnavailable
			}
			return err
		}
		// A read can still use a reserved connection while writers are queued.
		// Do not keep retrying a dead database or a superseded stream.
		probe, stop := context.WithTimeout(ctx, watchdogIdentityTimeout)
		_, err = s.CheckCurrent(probe, machineID, streamID)
		stop()
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return errDatabaseUnavailable
			}
			return err
		}
		if controls != nil && controls.onWriterRetry != nil {
			controls.onWriterRetry()
		}
	}
}
