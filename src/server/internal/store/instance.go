package store

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// instanceApplicationName names the dedicated session so that an operator or a test can find its backend.
const instanceApplicationName = "lgtm-server-instance"

// instanceCleanupWait bounds how long a failed acquisition waits for the driver to cancel and close its socket.
const instanceCleanupWait = 2 * time.Second

// instanceDoubt is how long a probe of the lock may stay without an answer before the writes stop.
const instanceDoubt = 5 * time.Second

var (
	// ErrServerInstanceBusy reports that another server held the instance lock for the whole admission wait.
	ErrServerInstanceBusy = NewDomainError("Another server is already using this database.")
	// errInstanceAcquire reports any other failure to open the dedicated session or to take the lock.
	errInstanceAcquire = NewDomainError("The server could not acquire its PostgreSQL instance lock.")
	// errInstanceLost reports a failed probe or a lock that is no longer held.
	errInstanceLost = NewDomainError("The server lost its PostgreSQL instance lock.")
	// errInstanceRelease reports that the unlock did not complete. The socket is closed regardless.
	errInstanceRelease = NewDomainError("The server could not release its PostgreSQL instance lock.")
)

// InstanceLock is the session advisory lock that makes one server the only user of a database.
// It owns one unpooled connection. Its methods are serialized, because a connection runs one query at a time.
type InstanceLock struct {
	mu    sync.Mutex
	conn  *pgx.Conn
	local *sqliteLock
	gate  *writeGate
}

// writeGate holds writes back while it is in doubt whether this server still has the instance lock.
// A slow answer alone does not show that the lock is lost, but the session may have died, and then
// another server can take the lock. The gate shuts instanceDoubt after a probe was sent. An answer that
// comes later says nothing about now, so only the answer of a later probe, in time, opens it again.
type writeGate struct {
	mu      sync.Mutex
	asked   time.Time // when the running probe was sent, or zero
	timer   *time.Timer
	open    context.Context // ends when the gate shuts
	shut    context.CancelFunc
	changed chan struct{} // closed when a shut gate opens or the lock is lost
	lost    bool
}

func (g *writeGate) ask() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = time.Now()
	g.timer = time.AfterFunc(instanceDoubt, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.shutLate()
	})
}

// shutLate shuts the gate when the running probe has had no answer for too long. The caller holds mu.
func (g *writeGate) shutLate() bool {
	late := !g.asked.IsZero() && time.Since(g.asked) >= instanceDoubt
	if late && g.open != nil {
		g.shut()
		g.open, g.changed = nil, make(chan struct{})
	}
	return late
}

func (g *writeGate) answer(held bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.timer.Stop()
	late := g.shutLate()
	g.asked = time.Time{}
	switch {
	case !held:
		g.lost = true
		if g.open != nil {
			g.shut()
			g.open = nil
		}
	case late || g.open != nil:
		return
	default:
		g.open, g.shut = context.WithCancel(context.Background())
	}
	if g.changed != nil {
		close(g.changed)
		g.changed = nil
	}
}

// pass returns when a write may go on. The returned context ends when the gate shuts, so that a commit
// which is on its way then is given up. A nil gate is open, and so is one whose lock nobody took.
func (g *writeGate) pass(ctx context.Context) (context.Context, error) {
	if g == nil {
		return context.Background(), nil
	}
	for {
		g.mu.Lock()
		g.shutLate()
		open, changed, lost := g.open, g.changed, g.lost
		g.mu.Unlock()
		switch {
		case lost:
			return nil, errInstanceLost
		case open != nil:
			return open, nil
		case changed == nil:
			return context.Background(), nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// recheck accounts for a delayed timer and checks the very opening that admitted the commit.
func (g *writeGate) recheck(open context.Context) error {
	if g != nil {
		g.mu.Lock()
		g.shutLate()
		g.mu.Unlock()
	}
	return open.Err()
}

// AcquireServerInstance opens a dedicated session through the Store's validated connection settings
// and waits at most wait for the server instance lock.
// It returns the context's error when ctx ends, ErrServerInstanceBusy only when the wait expires
// during the lock query, and a fixed acquisition error for every other failure.
func (s *Store) AcquireServerInstance(ctx context.Context, wait time.Duration) (*InstanceLock, error) {
	if s.sqlite != nil {
		return s.sqlite.acquire(ctx, wait)
	}
	admission, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	conn, err := s.connectInstance(admission)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errInstanceAcquire
	}

	// The Store's default statement timeout would end the wait early, so the admission deadline alone bounds it.
	_, err = conn.Exec(admission, "SET statement_timeout = 0")
	if err == nil {
		_, err = conn.Exec(admission, "SELECT pg_advisory_lock($1::bigint)", serverInstanceLockID)
		if err == nil {
			lock := &InstanceLock{conn: conn, gate: &s.gate}
			lock.gate.ask()
			lock.gate.answer(true)
			return lock, nil
		}
	}
	closeInstanceConn(conn, true)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(admission.Err(), context.DeadlineExceeded):
		return nil, ErrServerInstanceBusy
	default:
		return nil, errInstanceAcquire
	}
}

// connectInstance dials one session with the pool's own configuration, hook and dial policy.
// The application name is set before the hook runs, so the hook can recognize this session.
func (s *Store) connectInstance(ctx context.Context) (*pgx.Conn, error) {
	pool := s.pool.Config()
	conn := pool.ConnConfig.Copy()
	if conn.RuntimeParams == nil {
		conn.RuntimeParams = make(map[string]string)
	}
	conn.RuntimeParams["application_name"] = instanceApplicationName
	if pool.BeforeConnect != nil {
		if err := pool.BeforeConnect(ctx, conn); err != nil {
			return nil, err
		}
	}
	return pgx.ConnectConfig(ctx, conn)
}

// closeInstanceConn closes the socket at once, so PostgreSQL releases the lock without waiting for the driver.
// With waitCleanup it also waits briefly for the driver's cleanup. When a query was interrupted, that cleanup
// sends PostgreSQL a cancel request, so a backend that still waits for the lock gives up and exits.
func closeInstanceConn(conn *pgx.Conn, waitCleanup bool) {
	_ = conn.PgConn().Conn().Close()
	ctx, cancel := context.WithTimeout(context.Background(), instanceCleanupWait)
	defer cancel()
	_ = conn.Close(ctx)
	if !waitCleanup {
		return
	}
	select {
	case <-conn.PgConn().CleanupDone():
	case <-ctx.Done():
	}
}

// Check runs one probe on the dedicated session. A failed probe closes the session,
// which releases the lock on the server, and every later call reports the loss. An answer that takes
// longer than instanceDoubt stops the writes of the Store until a later call is answered in time, so
// ctx can leave a busy machine more time without another server writing beside this one.
func (l *InstanceLock) Check(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.local != nil {
		return l.local.check(ctx)
	}
	if l.conn == nil {
		return errInstanceLost
	}
	var one int
	l.gate.ask()
	err := l.conn.QueryRow(ctx, "SELECT 1").Scan(&one)
	held := err == nil && one == 1
	l.gate.answer(held)
	if !held {
		closeInstanceConn(l.conn, false)
		l.conn = nil
		return errInstanceLost
	}
	return nil
}

// Close unlocks on the live session within ctx and then closes the session, even if the unlock failed.
// It is safe to call more than once.
func (l *InstanceLock) Close(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.local != nil {
		return l.local.close()
	}
	if l.conn == nil {
		return nil
	}
	var released bool
	err := l.conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1::bigint)", serverInstanceLockID).Scan(&released)
	closeInstanceConn(l.conn, false)
	l.conn = nil
	if err != nil || !released {
		return errInstanceRelease
	}
	return nil
}
