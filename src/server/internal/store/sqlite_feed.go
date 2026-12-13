package store

import "context"

// Feed positions are allocated by the AUTOINCREMENT key in the same immediate
// transaction as the domain changes, after all savepoints have finished.
func (tx *sqliteTx) flushFeed(ctx context.Context, changes, removals []ChangeRef) error {
	if len(changes)+len(removals) == 0 {
		return nil
	}
	if _, err := tx.tx.ExecContext(ctx, "INSERT INTO feed_guard VALUES ('flush')"); err != nil {
		return err
	}
	stmt, err := tx.tx.PrepareContext(ctx, "INSERT INTO feed (topic,scope,key,change) VALUES (?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, batch := range [][]ChangeRef{changes, removals} {
		for _, change := range batch {
			if _, err := stmt.ExecContext(ctx, change.Topic, change.Scope, change.Key, change.Change); err != nil {
				return err
			}
		}
	}
	_, err = tx.tx.ExecContext(ctx, "DELETE FROM feed_guard WHERE operation='flush'")
	return err
}

// Notifications are hints. Readers recheck their durable cursor on registration
// and periodically, including after writes made by a separate local process.
func (s *sqliteStore) listen(wake chan struct{}) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners[wake] = struct{}{}
	wake <- struct{}{}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners, wake)
	}
}

func (s *sqliteStore) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for wake := range s.listeners {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}
