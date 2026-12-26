package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/jackc/pgx/v5"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteStore struct {
	path                   string
	writer, readers, pages *sql.DB
	mu                     sync.Mutex
	listeners              map[chan struct{}]struct{}
}

// sqliteOpenTimeout bounds the opening of the file. A busy disk only delays it, and no other server can
// answer instead, so it is longer than the limit of a network connection.
const sqliteOpenTimeout = 30 * time.Second

// OpenSQLite opens a local database inside an existing private directory.
// The caller owns the same instance lock and migration lifecycle as for Open.
// Only a filesystem path is accepted. SQLite URI options are controlled here.
func OpenSQLite(ctx context.Context, path string) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, errConnection
	}
	path = filepath.Clean(path)
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, errConnection
	}
	path = filepath.Join(dir, filepath.Base(path))
	// Never open and close a second descriptor for an existing database. On Unix
	// that can drop the process's SQLite byte-range locks on the same file.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if file.Close() != nil {
			return nil, errConnection
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, errConnection
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errConnection
	}
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath}
	ctx, cancel := context.WithTimeout(ctx, sqliteOpenTimeout)
	defer cancel()
	open := func(write bool, limit int) (*sql.DB, error) {
		options := url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "case_sensitive_like(1)"}}
		if write {
			options.Set("mode", "rw")
			options.Set("_txlock", "immediate")
			options.Add("_pragma", "synchronous(FULL)")
		} else {
			options.Set("mode", "ro")
			options.Add("_pragma", "query_only(1)")
		}
		uri.RawQuery = options.Encode()
		db, err := sql.Open("sqlite", uri.String())
		if err != nil {
			return nil, errConnection
		}
		db.SetMaxOpenConns(limit)
		if write {
			var mode string
			err = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode)
			if err == nil && mode != "wal" {
				err = errConnection
			}
		} else {
			err = db.PingContext(ctx)
		}
		if err != nil {
			db.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errConnection
		}
		return db, nil
	}
	writer, err := open(true, 1)
	if err != nil {
		return nil, err
	}
	readers, err := open(false, minPoolConnections)
	if err != nil {
		writer.Close()
		return nil, err
	}
	// A follower must still be able to catch up when all normal readers
	// hold snapshots. Give it the same reservation as the PostgreSQL pool.
	pages, err := open(false, 1)
	if err != nil {
		readers.Close()
		writer.Close()
		return nil, err
	}
	return &Store{sqlite: &sqliteStore{
		path: path, writer: writer, readers: readers, pages: pages,
		listeners: make(map[chan struct{}]struct{}),
	}}, nil
}

func readSQLite(ctx context.Context, pool *sql.DB, read func(context.Context, *ReadTx) error) error {
	// Bound the whole snapshot, including pool admission and idle time.
	// BeginTx rolls it back on cancellation even if the callback is idle.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return runSQLite(ctx, pool, true, func(ctx context.Context, tx transaction) error {
		return read(ctx, &ReadTx{tx: tx})
	})
}

func (s *sqliteStore) write(ctx context.Context, write func(context.Context, transaction) error) error {
	// The pool queues local writers with context cancellation. BEGIN IMMEDIATE
	// also excludes writers from other handles before any read-modify-write.
	return runSQLite(ctx, s.writer, false, write)
}

func runSQLite(ctx context.Context, db *sql.DB, readOnly bool, run func(context.Context, transaction) error) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: readOnly})
	if err != nil {
		return sanitizeError(ctx, err)
	}
	defer tx.Rollback()
	local := &sqliteTx{tx: tx, started: time.Now().UTC().Format(sqliteTimeLayout)}
	if err := run(ctx, local); err != nil {
		return sanitizeError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !readOnly && local.failed != nil {
		return sanitizeError(ctx, local.failed)
	}
	if err := tx.Commit(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if failure := sqliteError(err); failure != nil && failure.SQLState != "" {
			return failure
		}
		return databaseError("", "", OutcomeUnknown)
	}
	return nil
}

// Only expose constraint identities used by domain error handlers. A driver
// error can contain query data, a database path, or an arbitrary trigger message.
func sqliteError(err error) *Error {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return nil
	}
	code, constraint := "", ""
	switch e.Code() {
	case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
		code = "23505"
		// The driver appends the numeric result code after the complete column list.
		_, columns, _ := strings.Cut(e.Error(), "UNIQUE constraint failed: ")
		columns, _, _ = strings.Cut(columns, " (")
		switch {
		case strings.Contains(e.Error(), "index 'machines_approved_name'"):
			constraint = "machines_approved_name"
		case strings.Contains(e.Error(), "index 'projects_one_import'"), columns == "projects.repository_id":
			constraint = "projects_one_import"
		case strings.Contains(e.Error(), "previews.project_id, previews.name"):
			constraint = "previews_project_name"
		case strings.Contains(e.Error(), "previews.repository_id, previews.name"):
			constraint = "previews_repository_name"
		}
	case sqlite3.SQLITE_CONSTRAINT_NOTNULL:
		code = "23502"
	case sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY:
		code = "23503"
	case sqlite3.SQLITE_CONSTRAINT_TRIGGER, sqlite3.SQLITE_CONSTRAINT_CHECK:
		code = "23514"
	default:
		switch e.Code() & 255 {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			code = "55P03"
		case sqlite3.SQLITE_READONLY:
			code = "25006"
		}
	}
	return databaseError(code, constraint, OutcomeRolledBack)
}

type sqliteLock struct{ file *flock.Flock }

var (
	errLocalAcquire = NewDomainError("The server could not acquire its SQLite instance lock.")
	errLocalLost    = NewDomainError("The server lost its SQLite instance lock.")
	errLocalRelease = NewDomainError("The server could not release its SQLite instance lock.")
)

func (s *sqliteStore) acquire(ctx context.Context, wait time.Duration) (*InstanceLock, error) {
	admission, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	// Keep the sidecar in place after unlock, so waiters always lock the same
	// file. The operating system releases the lock on a crash.
	f := flock.New(s.path+".lock", flock.SetPermissions(0600))
	locked, err := f.TryLockContext(admission, 20*time.Millisecond)
	if err != nil || !locked {
		f.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(admission.Err(), context.DeadlineExceeded) {
			return nil, ErrServerInstanceBusy
		}
		return nil, errLocalAcquire
	}
	return &InstanceLock{local: &sqliteLock{file: f}}, nil
}

func (l *sqliteLock) check(ctx context.Context) error {
	if l.file == nil {
		return errLocalLost
	}
	held, err := l.file.Stat()
	current, statErr := os.Lstat(l.file.Path())
	if ctx.Err() != nil || err != nil || statErr != nil || !l.file.Locked() || !os.SameFile(held, current) {
		l.close()
		return errLocalLost
	}
	return nil
}

func (l *sqliteLock) close() error {
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	if err != nil {
		return errLocalRelease
	}
	return nil
}

type savepoint struct {
	transaction
	finish func(context.Context, bool) error
	done   bool
}

func (s *savepoint) commit(ctx context.Context) error {
	err := s.finish(ctx, true)
	s.done = err == nil
	return err
}

func (s *savepoint) rollback(ctx context.Context) error {
	s.done = true
	return s.finish(ctx, false)
}

func beginSavepoint(ctx context.Context, tx transaction) (*savepoint, error) {
	if pg, ok := tx.(pgx.Tx); ok {
		nested, err := pg.Begin(ctx)
		if err != nil {
			return nil, err
		}
		return &savepoint{transaction: nested, finish: func(ctx context.Context, commit bool) error {
			if commit {
				return nested.Commit(ctx)
			}
			return nested.Rollback(ctx)
		}}, nil
	}
	local := tx.(*sqliteTx)
	// SQLite resolves a repeated savepoint name to the innermost match.
	if _, err := local.tx.ExecContext(ctx, "SAVEPOINT lgtm_child"); err != nil {
		return nil, err
	}
	child := &sqliteTx{tx: local.tx, started: local.started}
	return &savepoint{transaction: child, finish: func(ctx context.Context, commit bool) error {
		if commit && child.failed != nil {
			return child.failed
		}
		if !commit {
			if _, err := local.tx.ExecContext(ctx, "ROLLBACK TO lgtm_child"); err != nil {
				return err
			}
		}
		_, err := local.tx.ExecContext(ctx, "RELEASE lgtm_child")
		return err
	}}, nil
}
