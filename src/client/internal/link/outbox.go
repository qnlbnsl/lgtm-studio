package link

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
)

// Event is one numbered event waiting to be sent.
type Event struct {
	Seq     uint64
	Payload []byte
}

var errSaveCheckout = errors.New("link: could not save the checkout in client state")

// Append stores a payload and returns its number after the commit.
func (s *Store) Append(payload []byte) (uint64, error) {
	return s.appendContext(context.Background(), payload)
}

func (s *Store) appendFilteredReport(ctx context.Context, filter *OutgoingFilter, event *linkv1.Event) (uint64, error) {
	return s.appendReport(ctx, filter, event, false)
}

func (s *Store) appendReport(ctx context.Context, filter *OutgoingFilter, event *linkv1.Event, saveCheckout bool) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	unlock := filter.lockSecrets()
	defer unlock()
	payload, err := filter.encodeFilteredReport(event)
	if err != nil {
		return 0, err
	}
	report, err := decodeReportCandidate(payload)
	if err != nil {
		return 0, errInvalidReport
	}
	number, err := s.appendAtNext(ctx, func(number uint64) ([]byte, string, error) {
		report.Number = number
		if proto.Size(report) <= reportWireLimit(report) {
			var checkoutPath string
			if saveCheckout {
				checkoutPath = report.GetFolderSeen().GetFacts().GetResolvedPath()
			}
			return payload, checkoutPath, nil
		}
		seen := report.GetFolderSeen()
		if seen.GetFacts() == nil {
			return nil, "", ErrEventTooLarge
		}
		seen.Result = &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE}
		if proto.Size(report) > eventWireLimit {
			return nil, "", ErrEventTooLarge
		}
		report.Number = 0
		refusal, err := encodeReport(report)
		return refusal, "", err
	})
	if errors.Is(err, ErrSequenceExhausted) && s.Len() != 0 {
		// Let the last legal event drain before stopping for exhaustion.
		return 0, ErrOutboxFull
	}
	return number, err
}

func (s *Store) appendContext(ctx context.Context, payload []byte) (uint64, error) {
	return s.appendAtNext(ctx, func(uint64) ([]byte, string, error) { return payload, "", nil })
}

// appendAtNext prepares and commits a payload using the same proposed number.
// A nonempty checkout path is saved before the report can reach the server.
func (s *Store) appendAtNext(ctx context.Context, prepare func(uint64) (payload []byte, checkoutPath string, err error)) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n := s.events.next
	payload, checkoutPath, err := prepare(n)
	if err != nil {
		return 0, err
	}
	if len(payload) > s.opts.MaxEventBytes {
		return 0, ErrEventTooLarge
	}
	if n > math.MaxInt64 {
		return 0, ErrSequenceExhausted
	}
	size := int64(len(payload))
	if s.events.count >= s.opts.MaxEvents || size > s.opts.MaxBytes-s.events.bytes {
		return 0, ErrOutboxFull
	}
	if checkoutPath != "" {
		if s.fenced {
			return 0, context.Canceled
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := state.RememberRepository(s.stateDir, checkoutPath); err != nil {
			return 0, errSaveCheckout
		}
	}
	key, next := numberKey(n), numberKey(n+1)
	if err := s.updateContext(ctx, func(tx *bolt.Tx) error {
		if err := tx.Bucket(eventsBucket).Put(key[:], payload); err != nil {
			return err
		}
		// A report of a keeper carries the keeper's sequence, which goes into the same write.
		if err := putKeeperTaken(ctx, tx); err != nil {
			return err
		}
		return tx.Bucket(metaBucket).Put(nextKey, next[:])
	}); err != nil {
		return 0, err
	}
	s.events.next++
	s.events.count++
	s.events.bytes += size
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return n, nil
}

// Read returns, in order, at most limit events whose number is at least from.
func (s *Store) Read(from uint64, limit int) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 || from >= s.events.next || s.events.count == 0 {
		return nil, nil
	}
	out := make([]Event, 0, min(limit, s.events.count))
	start := numberKey(from)
	err := s.db.View(func(tx *bolt.Tx) error {
		cursor := tx.Bucket(eventsBucket).Cursor()
		for key, payload := cursor.Seek(start[:]); key != nil && len(out) < limit; key, payload = cursor.Next() {
			out = append(out, Event{Seq: binary.BigEndian.Uint64(key), Payload: bytes.Clone(payload)})
		}
		return nil
	})
	return out, err
}

// Ack removes every stored event up to and including n.
func (s *Store) Ack(n uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	if n >= s.events.next {
		return ErrAckAhead
	}
	first := s.events.next - uint64(s.events.count)
	if n < first {
		return nil
	}
	var size int64
	if err := s.update(func(tx *bolt.Tx) error {
		events := tx.Bucket(eventsBucket)
		for seq := first; seq <= n; seq++ {
			key := numberKey(seq)
			size += int64(len(events.Get(key[:])))
			if err := events.Delete(key[:]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.events.count -= int(n - first + 1)
	s.events.bytes -= size
	s.notifySpaceLocked()
	return nil
}

// spaceAvailable returns the current broadcast. A caller takes it before trying a
// nonblocking append, so room freed after the refusal still wakes it.
func (s *Store) spaceAvailable() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.space == nil {
		s.space = make(chan struct{})
	}
	return s.space
}

func (s *Store) notifySpace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifySpaceLocked()
}

// notifySpaceLocked closes the current broadcast. The caller holds the store lock.
func (s *Store) notifySpaceLocked() {
	if s.space != nil {
		close(s.space)
		s.space = nil
	}
}

// Next is the number the next event gets.
func (s *Store) Next() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events.next
}

// Len is the number of stored events.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events.count
}

// Bytes is the sum of the lengths of the stored payloads.
func (s *Store) Bytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events.bytes
}

// Changed signals appends without blocking and is closed by Close.
func (s *Store) Changed() <-chan struct{} { return s.changed }

// historyBounds describes the committed event numbers at the start of an attempt.
type historyBounds struct {
	acknowledged uint64
	last         uint64
}

func (s *Store) historyBounds() historyBounds {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.events.next - 1
	return historyBounds{acknowledged: last - uint64(s.events.count), last: last}
}

// adoptWelcomeMark validates retained reports before advancing an older history.
func (s *Store) adoptWelcomeMark(ctx context.Context, mark uint64, filter *OutgoingFilter, inheritedThrough *uint64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	unlock := filter.lockSecrets()
	defer unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	last := s.events.next - 1
	first := s.events.next - uint64(s.events.count)
	if mark < first-1 || mark > math.MaxInt64 {
		return false, errInvalidWelcome
	}
	if mark <= last {
		return false, nil
	}
	for number := first; number <= last; number += maxUnackedEvents {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := s.validateReplayBatch(number, maxUnackedEvents, filter); err != nil {
			return false, err
		}
	}

	var seals []receiptSeal
	if inheritedThrough != nil {
		var err error
		seals, err = s.inheritedReceiptSeals(*inheritedThrough, last)
		if err != nil {
			return false, err
		}
	}
	next := numberKey(mark + 1)
	if err := s.updateContext(ctx, func(tx *bolt.Tx) error {
		events := tx.Bucket(eventsBucket)
		for number := first; number <= last; number++ {
			key := numberKey(number)
			if err := events.Delete(key[:]); err != nil {
				return err
			}
		}
		if err := tx.Bucket(metaBucket).Put(nextKey, next[:]); err != nil {
			return err
		}
		return writeReceiptSeals(tx, seals)
	}); err != nil {
		return false, err
	}
	s.events = eventSnapshot{next: mark + 1}
	s.notifySpaceLocked()
	return true, nil
}

// sealInheritedAt validates retained history and seals the earlier process's
// unfinished receipts at its own boundary, before this run numbers recovery work.
func (s *Store) sealInheritedAt(boundary uint64, filter *OutgoingFilter) error {
	unlock := filter.lockSecrets()
	defer unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	last := s.events.next - 1
	first := s.events.next - uint64(s.events.count)
	for number := first; number <= last; number += maxUnackedEvents {
		if err := s.validateReplayBatch(number, maxUnackedEvents, filter); err != nil {
			return err
		}
	}
	seals, err := s.inheritedReceiptSeals(boundary, last)
	if err != nil || len(seals) == 0 {
		return err
	}
	return s.update(func(tx *bolt.Tx) error { return writeReceiptSeals(tx, seals) })
}
