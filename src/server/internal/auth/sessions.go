package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// Verifier is the SHA-256 digest of the binary session token.
type Verifier [32]byte

// Sessions issues, checks and revokes web sessions.
type Sessions struct {
	// EndFrames is installed before serving. It closes a departing session's
	// display ports synchronously after commit, without calling back into auth.
	EndFrames      func(Verifier)
	store          *store.Store
	password       Password
	issueSlot      chan struct{}
	verifySlot     chan struct{}
	deriveKey      func(Password, [16]byte) ([32]byte, error)
	websiteEnabled func(context.Context, *store.Tx) (bool, error)

	cacheMu sync.Mutex
	cache   []sessionRecord // The least recently used tuple comes first.

	// endMu orders the start of a watch frame with the removal of a session.
	// A removal takes it after the table lock, before its first deletion, and holds it across its commit. A frame's
	// permit holds it while it checks.
	endMu sync.RWMutex
	ended map[Verifier]time.Time // A removed session, until any permit of it has expired anyway.
}

// SessionLimit is the number of sessions kept after a sign-in.
const SessionLimit = 8

// SessionMaxAgeSeconds is the lifetime of a session in seconds.
const SessionMaxAgeSeconds = 30 * 24 * 60 * 60

// ErrSessionClock indicates that the next creation time would be too far ahead of the database clock.
var ErrSessionClock = store.NewDomainError("The server could not issue a session.")

// ErrNoSession indicates that the session is absent or its binding is invalid.
var ErrNoSession = store.NewDomainError("Sign in to continue.")

// NewSessions binds session operations to the store and the configured password.
func NewSessions(s *store.Store, password Password) *Sessions {
	return &Sessions{
		store:      s,
		password:   password,
		issueSlot:  make(chan struct{}, 1),
		verifySlot: make(chan struct{}, 1),
		deriveKey:  deriveBindingKey,
		ended:      make(map[Verifier]time.Time),
	}
}

// TokenVerifier accepts only the canonical unpadded URL-safe encoding of a 32-byte token.
func TokenVerifier(token string) (Verifier, bool) {
	var raw [32]byte
	if len(token) != base64.RawURLEncoding.EncodedLen(len(raw)) {
		return Verifier{}, false
	}
	n, err := base64.RawURLEncoding.Strict().Decode(raw[:], []byte(token))
	if err != nil || n != len(raw) {
		return Verifier{}, false
	}
	return sha256.Sum256(raw[:]), true
}

// Issue creates a session and returns its token after the store confirms the commit.
func (s *Sessions) Issue(ctx context.Context) (string, error) {
	var raw [32]byte
	var row sessionRecord
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	if _, err := rand.Read(row.salt[:]); err != nil {
		return "", err
	}
	row.verifier = sha256.Sum256(raw[:])
	key, err := s.issueKey(ctx, row.salt)
	if err != nil {
		return "", err
	}
	defer clear(key[:])

	var removed []Verifier
	ending := false
	defer func() {
		if ending {
			s.endMu.Unlock()
		}
	}()
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockSessions(ctx, tx); err != nil {
			return err
		}
		if s.websiteEnabled != nil {
			enabled, err := s.websiteEnabled(ctx, tx)
			if err != nil {
				return err
			}
			if !enabled {
				return ErrNoSession
			}
		}
		// endMu is taken only before the first removal, so a sign-in that ends no session holds
		// back no frame of another session during its write.
		var sample time.Time
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&sample); err != nil {
			return err
		}
		rows, err := listSessions(ctx, tx)
		if err != nil {
			return err
		}
		live := rows[:0]
		for _, existing := range rows {
			if existing.liveAt(sample) {
				live = append(live, existing)
				continue
			}
			s.lockEnding(&ending)
			if err := removeSession(ctx, tx, existing.verifier); err != nil {
				return err
			}
			removed = append(removed, existing.verifier)
		}

		row.createdAt = sample
		if len(live) > 0 {
			next := live[len(live)-1].createdAt.Add(time.Microsecond)
			if next.After(sample.Add(sessionFutureAllowance)) {
				return ErrSessionClock
			}
			if next.After(sample) {
				row.createdAt = next
			}
		}
		row.binding = bindingTag(key, row.verifier, row.createdAt)
		if _, err := tx.Exec(ctx, `
INSERT INTO web_sessions (verifier, created_at, password_salt, password_binding)
VALUES ($1, $2, $3, $4)`, row.verifier[:], row.createdAt, row.salt[:], row.binding[:]); err != nil {
			return err
		}
		if err := recordSessionChange(tx, row.verifier, store.Saved); err != nil {
			return err
		}
		// The new row is strictly newer than every existing row, which is already ordered oldest first.
		for _, existing := range live[:max(0, len(live)+1-SessionLimit)] {
			s.lockEnding(&ending)
			if err := removeSession(ctx, tx, existing.verifier); err != nil {
				return err
			}
			removed = append(removed, existing.verifier)
		}
		return nil
	})
	if ending && (err == nil || unknownOutcome(err)) {
		s.endLocked(removed...)
	}
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func (s *Sessions) issueKey(ctx context.Context, salt [16]byte) ([32]byte, error) {
	if err := acquireDerivation(ctx, s.issueSlot); err != nil {
		return [32]byte{}, err
	}
	defer func() { <-s.issueSlot }()
	return s.deriveKey(s.password, salt)
}

// Check verifies a current live session using the primary store.
func (s *Sessions) Check(ctx context.Context, verifier Verifier) error {
	_, err := s.readVerifiedSession(ctx, verifier)
	return err
}

// CheckInRead verifies a session in the caller's read snapshot.
// Inside the authorization of a watch frame it grants the frame a permit, which refuses once the session
// is removed or expires.
func (s *Sessions) CheckInRead(ctx context.Context, tx *store.ReadTx, verifier Verifier) error {
	permit, err := s.readPermit(ctx, tx, verifier)
	if err != nil {
		return err
	}
	watch.Grant(ctx, permit)
	return nil
}

// StreamPermit applies the same expiration and sign-out checks as a watch
// to each frame of a bidirectional connection without a query per sample.
func (s *Sessions) StreamPermit(ctx context.Context, verifier Verifier) (watch.Permit, error) {
	var permit watch.Permit
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		permit, err = s.readPermit(ctx, tx, verifier)
		return err
	})
	if err != nil {
		return nil, err
	}
	return permit, nil
}

func (s *Sessions) readPermit(ctx context.Context, tx *store.ReadTx, verifier Verifier) (*framePermit, error) {
	// The local clock is read before the database samples its own, so the permit never outlives the session.
	checked := time.Now()
	row, sample, err := s.lookupLiveSessionAt(ctx, tx, verifier)
	if err != nil {
		return nil, err
	}
	if err := s.verifyBinding(ctx, row); err != nil {
		return nil, err
	}
	expires := checked.Add(row.createdAt.Add(SessionMaxAgeSeconds * time.Second).Sub(sample))
	return &framePermit{sessions: s, verifier: verifier, expires: expires}, nil
}

// CheckInWrite serializes a settings action with session revocation and expiry.
func (s *Sessions) CheckInWrite(ctx context.Context, tx *store.Tx, verifier Verifier) error {
	if err := lockSessions(ctx, tx); err != nil {
		return err
	}
	row, _, err := s.lookupLiveSessionAt(ctx, tx, verifier)
	if err != nil {
		return err
	}
	return s.verifyBinding(ctx, row)
}

// framePermit admits a watch frame of one session.
type framePermit struct {
	sessions *Sessions
	verifier Verifier
	expires  time.Time
}

// Admit refuses once the session is removed or past its expiry.
// A removal holds endMu across its commit, so an Admit that succeeds comes before the removal.
func (p *framePermit) Admit() error {
	p.sessions.endMu.RLock()
	defer p.sessions.endMu.RUnlock()
	if _, ended := p.sessions.ended[p.verifier]; ended || !time.Now().Before(p.expires) {
		return ErrNoSession
	}
	return nil
}

// lockEnding takes endMu for a removal that holds the table lock of the sessions, and keeps it until the caller
// returns. Removals wait for each other on the table lock first, and a permit never holds a database lock.
func (s *Sessions) lockEnding(ending *bool) {
	if !*ending {
		s.endMu.Lock()
		*ending = true
	}
}

// endLocked records removed sessions, so that their permits refuse from now on.
// An entry is dropped once every permit of its session has expired anyway. The caller holds endMu.
func (s *Sessions) endLocked(verifiers ...Verifier) {
	now := time.Now()
	for verifier, until := range s.ended {
		if now.After(until) {
			delete(s.ended, verifier)
		}
	}
	for _, verifier := range verifiers {
		s.ended[verifier] = now.Add(SessionMaxAgeSeconds*time.Second + sessionFutureAllowance)
		if s.EndFrames != nil {
			s.EndFrames(verifier)
		}
	}
}

// unknownOutcome reports a write whose commit the database did not confirm.
func unknownOutcome(err error) bool {
	var storeErr *store.Error
	return errors.As(err, &storeErr) && storeErr.Outcome() == store.OutcomeUnknown
}

// Revoke deletes the verified session when the same live tuple still exists under the write lock.
func (s *Sessions) Revoke(ctx context.Context, verifier Verifier) error {
	verified, err := s.readVerifiedSession(ctx, verifier)
	if err != nil {
		return err
	}

	ending := false
	defer func() {
		if ending {
			s.endMu.Unlock()
		}
	}()
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockSessions(ctx, tx); err != nil {
			return err
		}
		s.lockEnding(&ending)
		current, err := s.lookupLiveSession(ctx, tx, verifier)
		if err != nil {
			return err
		}
		if !sameSession(current, verified) {
			return ErrNoSession
		}
		return removeSession(ctx, tx, verifier)
	})
	if err == nil || err == ErrNoSession {
		s.dropCachedSession(verifier)
	}
	if ending && (err == nil || err == ErrNoSession || unknownOutcome(err)) {
		s.endLocked(verifier)
	}
	return err
}

func (s *Sessions) readVerifiedSession(ctx context.Context, verifier Verifier) (sessionRecord, error) {
	var row sessionRecord
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		row, err = s.lookupLiveSession(ctx, tx, verifier)
		return err
	})
	if err != nil {
		return sessionRecord{}, err
	}
	return row, s.verifyBinding(ctx, row)
}

type sessionQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Sessions) lookupLiveSession(ctx context.Context, tx sessionQuerier, verifier Verifier) (sessionRecord, error) {
	row, _, err := s.lookupLiveSessionAt(ctx, tx, verifier)
	return row, err
}

// lookupLiveSessionAt also returns the database clock at which it found the session live.
func (s *Sessions) lookupLiveSessionAt(
	ctx context.Context, tx sessionQuerier, verifier Verifier,
) (sessionRecord, time.Time, error) {
	var createdAt, sample time.Time
	var salt, binding []byte
	err := tx.QueryRow(ctx, `
SELECT created_at, password_salt, password_binding, clock_timestamp()
FROM web_sessions WHERE verifier = $1`, verifier[:]).Scan(&createdAt, &salt, &binding, &sample)
	if err == pgx.ErrNoRows {
		s.dropCachedSession(verifier)
		return sessionRecord{}, time.Time{}, ErrNoSession
	}
	if err != nil {
		return sessionRecord{}, time.Time{}, err
	}
	row := sessionRecord{verifier: verifier, createdAt: createdAt, salt: [16]byte(salt), binding: [32]byte(binding)}
	if !row.liveAt(sample) {
		s.dropCachedSession(verifier)
		return sessionRecord{}, time.Time{}, ErrNoSession
	}
	return row, sample, nil
}

func (s *Sessions) verifyBinding(ctx context.Context, row sessionRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.useCachedSession(row) {
		return nil
	}
	if err := acquireDerivation(ctx, s.verifySlot); err != nil {
		return err
	}
	defer func() { <-s.verifySlot }()
	if s.useCachedSession(row) {
		return nil
	}

	key, err := s.deriveKey(s.password, row.salt)
	if err != nil {
		return err
	}
	defer clear(key[:])
	if err := ctx.Err(); err != nil {
		return err
	}
	if !equalDigest(bindingTag(key, row.verifier, row.createdAt), row.binding) {
		return ErrNoSession
	}
	s.cacheSession(row)
	return nil
}

func acquireDerivation(ctx context.Context, slot chan struct{}) error {
	select {
	case slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-slot
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func sameSession(a, b sessionRecord) bool {
	return a.verifier == b.verifier && a.createdAt.Equal(b.createdAt) &&
		a.salt == b.salt && equalDigest(a.binding, b.binding)
}

func (s *Sessions) cachedSessionIndex(verifier Verifier) int {
	return slices.IndexFunc(s.cache, func(row sessionRecord) bool { return row.verifier == verifier })
}

func (s *Sessions) useCachedSession(row sessionRecord) bool {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	i := s.cachedSessionIndex(row.verifier)
	if i < 0 {
		return false
	}
	if !sameSession(s.cache[i], row) {
		s.cache = slices.Delete(s.cache, i, i+1)
		return false
	}
	copy(s.cache[i:], s.cache[i+1:])
	s.cache[len(s.cache)-1] = row
	return true
}

func (s *Sessions) cacheSession(row sessionRecord) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if len(s.cache) == SessionLimit {
		s.cache = slices.Delete(s.cache, 0, 1)
	}
	s.cache = append(s.cache, row)
}

func (s *Sessions) dropCachedSession(verifier Verifier) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if i := s.cachedSessionIndex(verifier); i >= 0 {
		s.cache = slices.Delete(s.cache, i, i+1)
	}
}

// cachedVerifiers returns a test snapshot of the cache, least recently used first.
func (s *Sessions) cachedVerifiers() []Verifier {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	verifiers := make([]Verifier, len(s.cache))
	for i, row := range s.cache {
		verifiers[i] = row.verifier
	}
	return verifiers
}

// WatchFrame binds an independent display port to a verified session.
// Subscribe before checking the snapshot so reconciliation by another server
// cannot fall between the check and the subscription. Fail closed on feed loss.
func (s *Sessions) WatchFrame(ctx, life context.Context, feed *store.Follower, verifier Verifier, end func()) error {
	sub, err := feed.Subscribe(life)
	if err != nil {
		return err
	}
	var permit *framePermit
	head, err := s.store.Snapshot(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		permit, err = s.readPermit(ctx, tx, verifier)
		return err
	})
	if err == nil {
		err = permit.Admit()
	}
	if err == nil {
		err = sub.Start(head)
	}
	if err != nil {
		sub.Close()
		return err
	}
	key := sessionFeedKey(verifier)
	expiry := time.AfterFunc(time.Until(permit.expires), end)
	go func() {
		defer expiry.Stop()
		defer sub.Close()
		defer end()
		for {
			row, err := sub.Next()
			if err != nil || row.Topic == "web_sessions" && row.Key == key && row.Change == store.Removed {
				return
			}
			if sub.Ack(row.Position) != nil {
				return
			}
		}
	}()
	return nil
}
