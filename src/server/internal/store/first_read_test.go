package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// firstReads runs a test of the first read of the feed on both databases.
func firstReads(t *testing.T, test func(*testing.T, *Store)) {
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		s, _, _ := feedFixture(t, nil)
		test(t, s)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		test(t, localFeed(t, filepath.Join(t.TempDir(), "feed.sqlite")))
	})
}

func TestFirstFeedReadTriesAgain(t *testing.T) {
	t.Parallel()
	firstReads(t, func(t *testing.T, s *Store) {
		errs := []error{context.DeadlineExceeded, databaseError("55P03", "", OutcomeRolledBack)}
		var reports []string
		tries := 0
		f, err := startFollower(t.Context(), s, func(err error) { reports = append(reports, err.Error()) }, feedReaderOptions{
			ticks: make(chan time.Time), disableListener: true,
			readHead: func(ctx context.Context) (int64, error) {
				if _, limited := ctx.Deadline(); !limited {
					t.Error("A try of the first read has no limit.")
				}
				tries++
				if tries <= len(errs) {
					return 0, errs[tries-1]
				}
				return 7, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if tries != 3 || f.initialHead != 7 {
			t.Fatalf("The follower read %d times and began after %d.", tries, f.initialHead)
		}
		if len(reports) < 2 || !strings.Contains(reports[0], "context deadline exceeded") || !strings.Contains(reports[1], "SQLSTATE 55P03") {
			t.Fatalf("The reports do not name the causes: %q", reports)
		}
	})
}

func TestFirstFeedReadEndsWithItsCause(t *testing.T) {
	t.Parallel()
	firstReads(t, func(t *testing.T, s *Store) {
		// The start ends while the third try waits.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tries := 0
		_, err := startFollower(ctx, s, nil, feedReaderOptions{readHead: func(ctx context.Context) (int64, error) {
			tries++
			if tries < 3 {
				return 0, databaseError("55P03", "", OutcomeRolledBack)
			}
			cancel()
			<-ctx.Done()
			return 0, ctx.Err()
		}})
		var cause *Error
		if !errors.Is(err, context.Canceled) || !errors.As(err, &cause) || cause.SQLState != "55P03" {
			t.Fatalf("The follower ended with %v.", err)
		}
	})
}

func TestFirstFeedReadStopsForALastingError(t *testing.T) {
	t.Parallel()
	firstReads(t, func(t *testing.T, s *Store) {
		// The database refuses the read itself, because the table is gone.
		if err := s.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
			_, err := tx.Exec(ctx, "ALTER TABLE feed_retention RENAME TO feed_retention_gone")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		_, err := startFollower(t.Context(), s, func(err error) { t.Errorf("The follower tried again after: %v", err) }, feedReaderOptions{})
		var cause *Error
		if !errors.As(err, &cause) {
			t.Fatalf("The follower ended with %v.", err)
		}
	})
}

func TestFirstFeedReadKnowsPassingErrors(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]bool{"": false, "08006": true, "53300": true, "57P03": true, "40001": true, "42P01": false, "25006": false, "28P01": false} {
		if got := (&Store{}).readCanPass(databaseError(code, "", OutcomeRolledBack)); got != want {
			t.Errorf("PostgreSQL error %q: a new try is %t, want %t.", code, got, want)
		}
	}
	// PostgreSQL gives no code when a connection breaks, and none when an answer cannot be read.
	for _, c := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("receive message failed: %w", io.ErrUnexpectedEOF), true},
		{&net.OpError{Op: "read", Err: syscall.ECONNRESET}, true},
		{&pgconn.ConnectError{}, true},
		{pgx.ScanArgError{Err: errors.New("cannot scan text")}, false},
		{errors.New("another error"), false},
	} {
		safe := sanitizeError(t.Context(), sanitizeError(t.Context(), c.err))
		if got := (&Store{}).readCanPass(safe); got != c.want {
			t.Errorf("%T: a new try is %t, want %t.", c.err, got, c.want)
		}
	}
	if (&Store{sqlite: &sqliteStore{}}).readCanPass(databaseError("", "", OutcomeRolledBack)) {
		t.Error("A damaged SQLite file gets a new try.")
	}
}
