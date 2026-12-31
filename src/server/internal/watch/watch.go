// Package watch serves a typed snapshot followed by live changes from the store's feed.
package watch

import (
	"context"
	"errors"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	authorizationTimeout  = 2 * time.Second
	authorizationInterval = 30 * time.Second
)

// Source reads records and checks authorization for one topic and scope.
// Authorize must honor its context and may run concurrently with another read.
type Source[T any] struct {
	Topic     string
	Scope     string
	Authorize func(context.Context, *store.ReadTx) error
	Snapshot  func(context.Context, *store.ReadTx) ([]T, error)
	Load      func(context.Context, *store.ReadTx, string) (T, bool, error)
	// RefreshKey identifies a global save that requires a new snapshot.
	RefreshKey string
	// SnapshotOnRefresh sends the new snapshot on the open stream. Without it the watch ends, and
	// the reader reopens it. Only a reader that replaces its list on every snapshot can use it.
	SnapshotOnRefresh bool
	// Matches selects dependent topics whose changes reload this view.
	Matches func(store.FeedRow) bool
}

// Snapshot holds the complete list, including when the list is empty.
type Snapshot[T any] struct {
	Records []T
}

var (
	ErrInvalidSource            = store.NewDomainError("The watch source is invalid.")
	ErrWatchUnauthorized        = store.NewDomainError("Sign in again to reopen this watch.")
	ErrAuthorizationUnavailable = store.NewDomainError("The watch authorization check is unavailable.")
)

// Permit admits the start of one frame of a watch.
// Admit refuses once the authority that granted the permit has ended, such as a session that signed out or expired.
// Admit is ordered with that ending: an Admit that succeeds comes before it.
type Permit interface {
	Admit() error
}

type permitSlot struct{}

// Grant hands the permit of a successful authorization to the watch frame that asked for it.
// Outside the authorization of a frame it does nothing.
func Grant(ctx context.Context, permit Permit) {
	if slot, ok := ctx.Value(permitSlot{}).(*Permit); ok {
		*slot = permit
	}
}

// admit asks the permit of a frame right before its first write.
// A frame whose authorization granted no permit starts on the authorization alone.
func admit(permit Permit) error {
	if permit != nil && permit.Admit() != nil {
		return ErrWatchUnauthorized
	}
	return nil
}

// Message carries one snapshot, saved record or removed key at a feed position.
type Message[T any] struct {
	Position   int64
	Snapshot   *Snapshot[T]
	Saved      *T
	RemovedKey string
}

// Serve sends a snapshot and later matching changes until the stream ends.
// The send callback must honor cancellation of the context it receives.
func Serve[T any](
	ctx context.Context,
	s *store.Store,
	follower *store.Follower,
	source Source[T],
	send func(context.Context, Message[T]) error,
) error {
	return serve(ctx, s, follower, source, send, nil)
}

func serve[T any](
	ctx context.Context,
	s *store.Store,
	follower *store.Follower,
	source Source[T],
	send func(context.Context, Message[T]) error,
	ticks <-chan time.Time,
) (err error) {
	if source.Topic == "" || source.Authorize == nil || source.Snapshot == nil || source.Load == nil || send == nil {
		return ErrInvalidSource
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	sub, err := follower.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer sub.Close()
	ctx = sub.Context()
	var authorizationDone chan struct{}
	defer func() {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		cancel(err)
		if authorizationDone != nil {
			<-authorizationDone
		}
	}()

	head, records, permit, err := readSnapshot(ctx, s, source)
	if err != nil {
		return err
	}
	if err := sub.Start(head); err != nil {
		return err
	}

	authorizationDone = make(chan struct{})
	go func() {
		defer close(authorizationDone)
		reauthorize(ctx, s, source.Authorize, cancel, ticks)
	}()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := admit(permit); err != nil {
		return err
	}
	if err := send(ctx, Message[T]{Position: head, Snapshot: &Snapshot[T]{Records: records}}); err != nil {
		return err
	}

	for {
		row, err := sub.Next()
		if err != nil {
			return err
		}
		refresh := source.RefreshKey != "" && row.Scope == "" && row.Change == store.Saved && row.Key == source.RefreshKey
		if row.Position <= head {
			// A snapshot sent after this change already holds it.
			if err := sub.Ack(row.Position); err != nil {
				return err
			}
			continue
		}
		if refresh && source.SnapshotOnRefresh && row.Topic == source.Topic {
			head, records, permit, err = readSnapshot(ctx, s, source)
			if err != nil {
				return err
			}
			if err := context.Cause(ctx); err != nil {
				return err
			}
			if err := admit(permit); err != nil {
				return err
			}
			if err := send(ctx, Message[T]{Position: head, Snapshot: &Snapshot[T]{Records: records}}); err != nil {
				return err
			}
			if err := sub.Ack(row.Position); err != nil {
				return err
			}
			continue
		}
		if row.Topic == source.Topic && (refresh || row.Scope == source.Scope) || source.Matches != nil && source.Matches(row) {
			message, permit, err := readChange(ctx, s, source, row, refresh)
			if err != nil {
				return err
			}
			if err := context.Cause(ctx); err != nil {
				return err
			}
			if err := admit(permit); err != nil {
				return err
			}
			if err := send(ctx, message); err != nil {
				return err
			}
		}
		if err := sub.Ack(row.Position); err != nil {
			return err
		}
	}
}

// readSnapshot authorizes and reads the complete list, and returns the feed position that it holds and
// the permit that its authorization granted.
func readSnapshot[T any](ctx context.Context, s *store.Store, source Source[T]) (int64, []T, Permit, error) {
	var records []T
	var permit Permit
	head, err := s.Snapshot(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		checkCtx, finish := context.WithTimeout(ctx, authorizationTimeout)
		defer finish()
		if err := authorize(context.WithValue(checkCtx, permitSlot{}, &permit), tx, source.Authorize); err != nil {
			return err
		}
		var err error
		records, err = source.Snapshot(ctx, tx)
		return err
	})
	return head, records, permit, err
}

// readChange authorizes and loads one change in one read, and returns the permit that its authorization granted.
func readChange[T any](
	ctx context.Context, s *store.Store, source Source[T], row store.FeedRow, refresh bool,
) (Message[T], Permit, error) {
	// Bound acquisition and authorization. The record load uses the stream context.
	readCtx, cancelRead := context.WithCancel(ctx)
	defer cancelRead()
	checkCtx, finishCheck := context.WithTimeout(readCtx, authorizationTimeout)
	defer finishCheck()
	stopDeadline := context.AfterFunc(checkCtx, cancelRead)
	defer stopDeadline()

	message := Message[T]{Position: row.Position, RemovedKey: row.Key}
	authorized := false
	var permit Permit
	err := s.Read(readCtx, func(_ context.Context, tx *store.ReadTx) error {
		if err := authorize(context.WithValue(checkCtx, permitSlot{}, &permit), tx, source.Authorize); err != nil {
			return err
		}
		if !stopDeadline() || checkCtx.Err() != nil {
			return ErrAuthorizationUnavailable
		}
		finishCheck()
		authorized = true

		if refresh {
			return store.ErrWatchLagged
		}
		if row.Change == store.Saved || source.Matches != nil && source.Matches(row) {
			record, found, err := source.Load(readCtx, tx, row.Key)
			if err != nil {
				return err
			}
			if found {
				message.Saved = &record
				message.RemovedKey = ""
			}
		}
		return nil
	})
	if err != nil && !authorized {
		err = authorizationError(err)
	}
	return message, permit, err
}

func reauthorize(
	ctx context.Context,
	s *store.Store,
	check func(context.Context, *store.ReadTx) error,
	cancel context.CancelCauseFunc,
	ticks <-chan time.Time,
) {
	if ticks == nil {
		ticker := time.NewTicker(authorizationInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open {
				return
			}
		}
		checkCtx, finish := context.WithTimeout(ctx, authorizationTimeout)
		err := s.Read(checkCtx, func(ctx context.Context, tx *store.ReadTx) error {
			return authorize(ctx, tx, check)
		})
		finish()
		if err != nil {
			cancel(authorizationError(err))
			return
		}
	}
}

func authorize(
	ctx context.Context, tx *store.ReadTx, check func(context.Context, *store.ReadTx) error,
) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrAuthorizationUnavailable
		}
	}()
	if ctx.Err() != nil {
		return ErrAuthorizationUnavailable
	}
	err = check(ctx, tx)
	if ctx.Err() != nil {
		return ErrAuthorizationUnavailable
	}
	if err != nil {
		return authorizationError(err)
	}
	return nil
}

func authorizationError(err error) error {
	if errors.Is(err, ErrWatchUnauthorized) {
		return ErrWatchUnauthorized
	}
	return ErrAuthorizationUnavailable
}
