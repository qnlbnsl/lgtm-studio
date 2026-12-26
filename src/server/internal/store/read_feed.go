package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	feedPageSize             = 512
	feedPollInterval         = 2 * time.Second
	feedPageTimeout          = 2 * time.Second
	feedListenTimeout        = 3 * time.Second
	snapshotAdmissionTimeout = 2 * time.Second
)

// ErrFeedUnavailable reports that the change feed cannot be read now.
var ErrFeedUnavailable = NewDomainError("The change feed is unavailable.")

// ErrFeedListenerLost reports that the notification listener of the feed is down.
// The reader still polls the feed every two seconds until the listener is back.
var ErrFeedListenerLost = NewDomainError("The change feed lost its notification listener and is polled until it returns.")

var errFeedPageOrder = NewDomainError("The change feed page is out of order.")

// activeSnapshots holds a completion channel for each Store with a snapshot in progress.
var activeSnapshots sync.Map // map[*Store]chan struct{}

type feedPage struct {
	PrunedThrough int64
	Rows          []FeedRow
}

type feedReaderOptions struct {
	ticks           <-chan time.Time
	now             func() time.Time
	disableListener bool
	onListen        func(int32)
	onListenLost    func(error)
	onReadError     func(error)
	afterAcquire    func(context.Context, *ReadTx, int64) error
	onPage          func(feedPage)
	// readHead replaces one try of the first read of the head.
	readHead func(context.Context) (int64, error)
}

// The first read of the feed waits longer and tries less often after each error, up to these limits.
const (
	firstReadPause    = 100 * time.Millisecond
	firstReadMaxPause = 2 * time.Second
	firstReadMaxTry   = 15 * time.Second
)

// firstReadError is a try of the first read that ended without the head of the feed.
type firstReadError struct{ cause error }

func (e *firstReadError) Error() string {
	detail := e.cause.Error()
	var known *Error
	if errors.As(e.cause, &known) && known.SQLState != "" {
		detail += " SQLSTATE " + known.SQLState + "."
	}
	return "The first read of the change feed errored: " + detail
}

func (e *firstReadError) Unwrap() error { return e.cause }

// firstHead reads the head of the feed. A slow disk or a busy database can end one read, so it tries
// again until ctx ends, with more time for each new try. It stops at once for an error that would return.
func (s *Store) firstHead(ctx context.Context, report func(error), read func(context.Context) (int64, error)) (int64, error) {
	if read == nil {
		read = func(ctx context.Context) (head int64, err error) {
			err = s.readFeedOnce(ctx, func(ctx context.Context, tx *ReadTx) error {
				head, err = readHead(ctx, tx)
				return err
			})
			return head, err
		}
	}
	var last error
	for limit, pause := feedPageTimeout, firstReadPause; ; limit, pause = min(2*limit, firstReadMaxTry), min(2*pause, firstReadMaxPause) {
		try, cancel := context.WithTimeout(ctx, limit)
		head, err := read(try)
		cancel()
		if err == nil {
			return head, nil
		}
		if ctx.Err() == nil {
			last = &firstReadError{cause: err}
			if !s.readCanPass(err) {
				return 0, last
			}
			if report != nil {
				report(last)
			}
			select {
			case <-ctx.Done():
			case <-time.After(pause):
				continue
			}
		}
		if last == nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("%w: %w", ctx.Err(), last)
	}
}

// readCanPass reports whether the same read can succeed later without a change to the database.
func (s *Store) readCanPass(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || Retryable(err) {
		return true
	}
	var known *Error
	if s.sqlite != nil || !errors.As(err, &known) {
		return false
	}
	// PostgreSQL gives no code when the connection breaks. Its own codes name a lost connection,
	// exhausted resources and a server that starts or stops.
	return known.SQLState == "" || slices.ContainsFunc([]string{"08", "53", "57P"}, func(prefix string) bool {
		return strings.HasPrefix(known.SQLState, prefix)
	})
}

// Snapshot reads the feed head and loads records in one read-only repeatable read.
// Only one snapshot at a time can use the main pool.
func (s *Store) Snapshot(ctx context.Context, load func(context.Context, *ReadTx) error) (int64, error) {
	release, err := s.admitSnapshot(ctx)
	if err != nil {
		return 0, err
	}
	defer release()

	var head int64
	err = s.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
		var err error
		head, err = readHead(ctx, tx)
		if err != nil {
			return err
		}
		return load(ctx, tx)
	})
	if err != nil {
		return 0, err
	}
	return head, nil
}

func (s *Store) admitSnapshot(ctx context.Context) (func(), error) {
	admission, cancel := context.WithTimeout(ctx, snapshotAdmissionTimeout)
	defer cancel()
	done := make(chan struct{})
	for admission.Err() == nil {
		active, busy := activeSnapshots.LoadOrStore(s, done)
		if !busy {
			return func() {
				activeSnapshots.Delete(s)
				close(done)
			}, nil
		}
		select {
		case <-admission.Done():
		case <-active.(chan struct{}):
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrFeedUnavailable
}

func readHead(ctx context.Context, tx *ReadTx) (int64, error) {
	var head int64
	err := tx.QueryRow(ctx, `
SELECT greatest(pruned_through, coalesce((SELECT max(position) FROM feed), 0))
FROM feed_retention WHERE singleton`).Scan(&head)
	return head, err
}

func (s *Store) withFeedRead(ctx context.Context, read func(context.Context, *ReadTx) error) error {
	ctx, cancel := context.WithTimeout(ctx, feedPageTimeout)
	defer cancel()
	return s.readFeedOnce(ctx, read)
}

// readFeedOnce reads on the connection that is reserved for the feed. The caller sets the limit.
func (s *Store) readFeedOnce(ctx context.Context, read func(context.Context, *ReadTx) error) error {
	if s.sqlite != nil {
		return readSQLite(ctx, s.sqlite.pages, read)
	}
	return withTransaction(ctx, s.pagePool, nil, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(ctx context.Context, tx pgx.Tx) error { return read(ctx, &ReadTx{tx: tx}) })
}

// readFeedPage returns the floor and the next page from the same database view.
func (s *Store) readFeedPage(ctx context.Context, after int64) (feedPage, error) {
	return s.readFeedPageWithHook(ctx, after, nil)
}

func (s *Store) readFeedPageWithHook(
	ctx context.Context, after int64, afterAcquire func(context.Context, *ReadTx, int64) error,
) (feedPage, error) {
	var page feedPage
	err := s.withFeedRead(ctx, func(ctx context.Context, tx *ReadTx) error {
		if afterAcquire != nil {
			if err := afterAcquire(ctx, tx, after); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx, "SELECT pruned_through FROM feed_retention WHERE singleton").Scan(&page.PrunedThrough); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT position, topic, scope, key, change, written_at FROM feed
WHERE position > $1 ORDER BY position ASC LIMIT $2`, max(after, page.PrunedThrough), feedPageSize)
		if err != nil {
			return err
		}
		page.Rows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (FeedRow, error) {
			var entry FeedRow
			err := row.Scan(&entry.Position, &entry.Topic, &entry.Scope, &entry.Key, &entry.Change, &entry.WrittenAt)
			return entry, err
		})
		return err
	})
	if err != nil {
		return feedPage{}, err
	}
	return page, nil
}

// feedPageEnd returns the cursor that can be used once the whole page is accepted.
func feedPageEnd(after int64, page feedPage) (int64, error) {
	end := max(after, page.PrunedThrough)
	for _, row := range page.Rows {
		if row.Position <= end {
			return after, errFeedPageOrder
		}
		end = row.Position
	}
	return end, nil
}

func runFeedReader(ctx context.Context, s *Store, after int64, options feedReaderOptions, apply func(feedPage)) {
	readFeed(ctx, s, after, options, func(page feedPage) error {
		apply(page)
		return nil
	})
}

// readFeed owns the reader cursor and only advances it after accepting a complete page.
func readFeed(ctx context.Context, s *Store, after int64, options feedReaderOptions, accept func(feedPage) error) {
	ticks := options.ticks
	if ticks == nil {
		ticker := time.NewTicker(feedPollInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	wake := make(chan struct{}, 1)
	if s.sqlite != nil && !options.disableListener {
		// Register before the first catch-up read so a racing commit cannot be lost.
		defer s.sqlite.listen(wake)()
	} else if !options.disableListener {
		ctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			listenForFeed(ctx, s.pool.Config(), wake, options.onListen, options.onListenLost)
		}()
		defer func() {
			cancel()
			<-done
		}()
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open {
				ticks = nil
				continue
			}
		case <-wake:
		}

		for ctx.Err() == nil {
			page, err := s.readFeedPageWithHook(ctx, after, options.afterAcquire)
			var end int64
			if err == nil {
				end, err = feedPageEnd(after, page)
			}
			if err == nil && ctx.Err() == nil {
				err = accept(page)
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if options.onReadError != nil {
					options.onReadError(err)
				}
				break
			}
			after = end
			if options.onPage != nil {
				options.onPage(page)
			}
			if len(page.Rows) < feedPageSize {
				break
			}
		}
	}
}

// listenForFeed keeps one listening connection and wakes the reader on each notification.
// It reports the first failure of each outage to lost, and reports again only after a registration succeeded.
func listenForFeed(
	ctx context.Context, config *pgxpool.Config, wake chan<- struct{}, onListen func(int32), lost func(error),
) {
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	reported := false
	for ctx.Err() == nil {
		conn, err := registerFeedListener(ctx, config)
		if err == nil {
			reported = false
			signal()
			if onListen != nil {
				onListen(int32(conn.PgConn().PID()))
			}
			for ctx.Err() == nil {
				if _, err := conn.WaitForNotification(ctx); err != nil {
					break
				}
				signal()
			}
			closeFeedListener(conn)
		}
		if ctx.Err() == nil && !reported && lost != nil {
			reported = true
			lost(ErrFeedListenerLost)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(feedPollInterval):
		}
	}
}

func registerFeedListener(ctx context.Context, config *pgxpool.Config) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, feedListenTimeout)
	defer cancel()

	connConfig := config.ConnConfig.Copy()
	if config.BeforeConnect != nil {
		if err := config.BeforeConnect(ctx, connConfig); err != nil {
			return nil, err
		}
	}
	conn, err := pgx.ConnectConfig(ctx, connConfig)
	if err != nil {
		return nil, err
	}
	if config.AfterConnect != nil {
		if err := config.AfterConnect(ctx, conn); err != nil {
			closeFeedListener(conn)
			return nil, err
		}
	}
	if _, err := conn.Exec(ctx, "LISTEN lgtm_feed_changed"); err != nil {
		closeFeedListener(conn)
		return nil, err
	}
	return conn, nil
}

func closeFeedListener(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), rollbackTimeout)
	defer cancel()
	_ = conn.Close(ctx)
}
