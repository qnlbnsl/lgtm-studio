package store

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MaxWriteChanges is the largest number of individual references that one write may record.
const MaxWriteChanges = 256

// ErrTooManyChanges reports a write that recorded more than MaxWriteChanges references.
var ErrTooManyChanges = NewDomainError("The write contains too many changes.")

var errInvalidChange = NewDomainError("The change reference is invalid.")

// Change names what happened to a domain record.
type Change string

const (
	Saved   Change = "saved"
	Removed Change = "removed"
)

// ChangeRef points at a changed domain record without carrying its value.
// A blank scope denotes a server-wide record.
type ChangeRef struct {
	Topic  string
	Scope  string
	Key    string
	Change Change
}

// FeedRow is one committed feed entry.
type FeedRow struct {
	Position int64
	ChangeRef
	WrittenAt time.Time
}

// Tx exposes queries within the lifetime of a Store write callback.
// It buffers the recorded changes until the store flushes them before commit.
type Tx struct {
	tx transaction
	// outer is the write that holds this savepoint, or nil.
	outer       *Tx
	changes     []ChangeRef
	removals    []ChangeRef
	afterCommit []func()
	err         error
}

// Savepoint keeps a refused operation's SQL and feed references out of the enclosing write.
// A caller may then store the refusal receipt in the enclosing transaction.
func (tx *Tx) Savepoint(ctx context.Context, write func(*Tx) error) error {
	nested, err := beginSavepoint(ctx, tx.tx)
	if err != nil {
		return sanitizeError(ctx, err)
	}
	defer func() {
		if !nested.done {
			if err := nested.rollback(ctx); err != nil {
				tx.err = sanitizeError(ctx, err)
			}
		}
	}()
	child := &Tx{tx: nested.transaction, outer: tx}
	err = write(child)
	if child.err != nil {
		err = child.err
	}
	if err != nil {
		if evidence := retainedRefusal(err); evidence != nil {
			if rollbackErr := nested.rollback(ctx); rollbackErr != nil {
				tx.err = sanitizeError(ctx, rollbackErr)
				return tx.err
			}
			if retainErr := evidence.RetainRefusal(ctx, tx); retainErr != nil {
				return retainErr
			}
		}
		return err
	}
	if len(tx.changes)+len(child.changes) > MaxWriteChanges {
		return ErrTooManyChanges
	}
	if err := nested.commit(ctx); err != nil {
		return sanitizeError(ctx, err)
	}
	tx.changes = append(tx.changes, child.changes...)
	tx.removals = append(tx.removals, child.removals...)
	tx.afterCommit = append(tx.afterCommit, child.afterCommit...)
	return nil
}

// AfterCommit schedules work only after the enclosing Store write commits. A callback in a
// savepoint survives only when both the savepoint and the enclosing transaction commit.
func (tx *Tx) AfterCommit(callback func()) {
	if callback != nil {
		tx.afterCommit = append(tx.afterCommit, callback)
	}
}

func (tx *Tx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := tx.tx.Exec(ctx, sql, args...)
	return tag, sanitizeError(ctx, err)
}

func (tx *Tx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := tx.tx.Query(ctx, sql, args...)
	if rows != nil {
		rows = &readRows{Rows: rows, ctx: ctx}
	}
	return rows, sanitizeError(ctx, err)
}

func (tx *Tx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return readRow{Row: tx.tx.QueryRow(ctx, sql, args...), ctx: ctx}
}

// Record buffers a reference to a changed domain record.
// Its first error fails the whole write, even if the callback ignores it.
func (tx *Tx) Record(change ChangeRef) error {
	if tx.err != nil {
		return tx.err
	}
	switch {
	case len(tx.changes) >= MaxWriteChanges:
		tx.err = ErrTooManyChanges
	case change.Topic == "", change.Key == "",
		change.Change != Saved && change.Change != Removed,
		!validText(change.Topic), !validText(change.Scope), !validText(change.Key):
		tx.err = errInvalidChange
	default:
		tx.changes = append(tx.changes, change)
		return nil
	}
	return tx.err
}

// Changes counts the references that this write has recorded, with those outside the savepoint.
func (tx *Tx) Changes() int {
	count := 0
	for write := tx; write != nil; write = write.outer {
		count += len(write.changes)
	}
	return count
}

// RecordOnce records a reference if this write has not already recorded it, also outside the savepoint.
func (tx *Tx) RecordOnce(change ChangeRef) error {
	if tx.err != nil {
		return tx.err
	}
	for write := tx; write != nil; write = write.outer {
		if slices.Contains(write.changes, change) {
			return nil
		}
	}
	return tx.Record(change)
}

// RecordRemovals buffers the removals of a collection that is being hidden in this write.
// These are appended together after the individual references.
func (tx *Tx) RecordRemovals(changes []ChangeRef) error {
	if tx.err != nil {
		return tx.err
	}
	for _, change := range changes {
		if change.Change != Removed || change.Topic == "" || change.Key == "" ||
			!validText(change.Topic) || !validText(change.Scope) || !validText(change.Key) {
			tx.err = errInvalidChange
			return tx.err
		}
	}
	tx.removals = append(tx.removals, changes...)
	return nil
}

// validText reports whether PostgreSQL can store the value as text.
func validText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// feedTestHooks lets a fixture tracer on the Store's connections interrupt a write.
// Production connections carry no tracer that implements it.
type feedTestHooks interface {
	afterConstraints(context.Context, pgx.Tx) error
	beforeCommit(context.Context, pgx.Tx) error
}

// Write calls write once inside a read-committed transaction.
// It then appends the recorded changes to the feed in the same transaction.
func (s *Store) Write(ctx context.Context, write func(context.Context, *Tx) error) error {
	return s.writeFeed(ctx, write)
}

// writeFeed runs write and flushes its recorded changes before commit.
// WriteOnce inserts its receipt inside write, so the receipt precedes the feed rows.
func (s *Store) writeFeed(ctx context.Context, write func(context.Context, *Tx) error) error {
	finish := func(ctx context.Context, tx *Tx) error {
		if tx.err != nil {
			return tx.err
		}
		if local, ok := tx.tx.(*sqliteTx); ok {
			return local.flushFeed(ctx, tx.changes, tx.removals)
		}
		pg := tx.tx.(pgx.Tx)
		hooks, _ := pg.Conn().Config().Tracer.(feedTestHooks)
		if err := flushFeed(ctx, pg, tx.changes, tx.removals, hooks); err != nil {
			return err
		}
		if hooks != nil {
			return hooks.beforeCommit(ctx, pg)
		}
		return nil
	}
	run := func(ctx context.Context, write func(context.Context, *Tx) error) error {
		var callbacks []func()
		var changed bool
		err := s.withWrite(ctx, func(ctx context.Context, ptx transaction) error {
			tx := &Tx{tx: ptx}
			if err := write(ctx, tx); err != nil {
				return err
			}
			if err := finish(ctx, tx); err != nil {
				return err
			}
			changed = len(tx.changes)+len(tx.removals) > 0
			callbacks = slices.Clone(tx.afterCommit)
			return nil
		})
		if err == nil {
			if changed && s.sqlite != nil {
				s.sqlite.notify()
			}
			for _, callback := range callbacks {
				callback()
			}
		}
		return err
	}
	var refusal error
	err := run(ctx, func(ctx context.Context, tx *Tx) error {
		if err := write(ctx, tx); err != nil {
			if retainedRefusal(err) != nil {
				refusal = err
			}
			return err
		}
		return nil
	})
	if evidence := retainedRefusal(refusal); evidence != nil {
		// The failed operation has fully rolled back. Retain only its bounded audit
		// evidence in a separate transaction, without changing ordinary write semantics.
		if retainErr := run(context.WithoutCancel(ctx), func(ctx context.Context, tx *Tx) error {
			if err := evidence.RetainRefusal(ctx, tx); err != nil {
				return err
			}
			return nil
		}); retainErr != nil {
			return retainErr
		}
		return refusal
	}
	return err
}

// flushFeed allocates feed positions under a transaction-level advisory lock.
// PostgreSQL releases the lock only when the transaction ends, so positions become visible in commit order.
func flushFeed(ctx context.Context, tx pgx.Tx, changes, removals []ChangeRef, hooks feedTestHooks) error {
	if len(changes) == 0 && len(removals) == 0 {
		return nil
	}
	// Deferred domain checks run here, while this writer holds no feed lock.
	if _, err := tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return err
	}
	if hooks != nil {
		if err := hooks.afterConstraints(ctx, tx); err != nil {
			return err
		}
	}

	batch := &pgx.Batch{}
	batch.Queue("SELECT pg_advisory_xact_lock($1::bigint)", feedLockID) // lgtm:feed-lock
	batch.Queue("SELECT set_config('lgtm.feed_flush', 'on', true)")
	for _, change := range changes {
		batch.Queue("INSERT INTO feed (topic, scope, key, change) VALUES ($1, $2, $3, $4)",
			change.Topic, change.Scope, change.Key, string(change.Change))
	}
	if len(removals) > 0 {
		topics, scopes, keys := make([]string, len(removals)), make([]string, len(removals)), make([]string, len(removals))
		for i, change := range removals {
			topics[i], scopes[i], keys[i] = change.Topic, change.Scope, change.Key
		}
		batch.Queue(`INSERT INTO feed (topic, scope, key, change)
SELECT topic, scope, key, 'removed' FROM unnest($1::text[], $2::text[], $3::text[]) AS r(topic, scope, key)`,
			topics, scopes, keys)
	}
	batch.Queue("SELECT pg_notify('lgtm_feed_changed', '')")
	return tx.SendBatch(ctx, batch).Close()
}
