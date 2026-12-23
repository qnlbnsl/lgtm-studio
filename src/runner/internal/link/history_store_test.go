package link

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"math"
	"os"
	"slices"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func historyFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("could not read the saved history bytes")
	}
	return data
}

func historySeedStore(t *testing.T, s *Store, reports [][]byte, ack uint64) {
	t.Helper()
	for i, report := range reports {
		if n, err := s.Append(report); err != nil || n != uint64(i+1) {
			t.Fatal("could not append the numbered history fixture")
		}
	}
	if s.Ack(ack) != nil || s.Close() != nil {
		t.Fatal("could not close the history fixture after acknowledging the prefix")
	}
}

func TestHistoryStoreAdoptsHigherMark(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	folder, _ := newState(t)
	path := folder.Paths().Store
	payload := fixtureFactsPayload(t, "old")
	historySeedStore(t, mustCreate(t, folder, StoreOptions{}), [][]byte{payload, payload, payload, payload}, 2)
	putReceipts(t, path, map[string]string{
		uid(1): revisionTwoReceiptJSON(tNow, receiptFinished, `,"last_event_number":3,"result":"AQ=="`),
	})
	before := readReceipts(t, path)
	s := mustOpen(t, folder, StoreOptions{})
	calls := 0
	restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		calls++
		return db.Update(write)
	})
	defer restore()

	adopted, err := s.adoptWelcomeMark(t.Context(), 9, NewOutgoingFilter(), nil)
	if err != nil || !adopted {
		t.Fatal("the store did not adopt mark nine")
	}
	if calls != 1 || s.Next() != 10 || s.Len() != 0 || s.Bytes() != 0 {
		t.Fatal("adoption did not empty the events and advance next in one commit")
	}
	if s.Close() != nil || !maps.Equal(before, readReceipts(t, path)) {
		t.Fatal("adoption changed the saved terminal receipt bytes")
	}
	s = mustOpen(t, folder, StoreOptions{})
	if s.Next() != 10 || s.Len() != 0 || s.Bytes() != 0 {
		t.Fatal("the reopened history did not retain the adopted next number and empty outbox")
	}
	if bounds := s.historyBounds(); bounds.acknowledged != 9 || bounds.last != 9 {
		t.Fatal("the reopened history did not announce both bounds at the adopted mark")
	}
	if n, err := s.Append(payload); err != nil || n != 10 {
		t.Fatal("the first appended event did not receive the number after the adopted mark")
	}
}

func TestHistoryStoreAdoptionRollsBack(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, durable := range []bool{false, true} {
		name := "aborted commit"
		if durable {
			name = "uncertain return after commit"
		}
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			folder, _ := newState(t)
			path := folder.Paths().Store
			payload := fixtureFactsPayload(t, "old")
			historySeedStore(t, mustCreate(t, folder, StoreOptions{}), [][]byte{payload, payload, payload, payload}, 2)
			putReceipts(t, path, map[string]string{
				uid(1): revisionTwoReceiptJSON(tNow, receiptStarted, `,"last_event_number":null`),
				uid(2): revisionTwoReceiptJSON(tNow, receiptFinished, `,"last_event_number":3,"result":"AQ=="`),
			})
			original := readReceipts(t, path)
			s := mustOpen(t, folder, StoreOptions{})
			cached := s.events
			injected := errors.New("injected adoption commit failure")
			var calls int
			var erased, advanced, sealed bool
			restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
				calls++
				err := db.Update(func(tx *bolt.Tx) error {
					if err := write(tx); err != nil {
						return err
					}
					first, _ := tx.Bucket(eventsBucket).Cursor().First()
					erased = first == nil
					advanced = bytes.Equal(tx.Bucket(metaBucket).Get(nextKey), be(10))
					r, _, ok := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(uid(1))), s.opts.MaxResultBytes)
					sealed = ok && r.State == receiptInterrupted && r.watermark() == 4
					if !durable {
						return injected
					}
					return nil
				})
				if err == nil {
					return injected
				}
				return err
			})
			through := uint64(4)
			adopted, err := s.adoptWelcomeMark(t.Context(), 9, NewOutgoingFilter(), &through)
			restore()
			if adopted || !errors.Is(err, ErrStoreFailed) {
				t.Fatal("a failed adoption did not report a store failure")
			}
			if calls != 1 || !erased || !advanced || !sealed {
				t.Fatal("one adoption transaction did not delete the rows, advance next, and seal the inherited receipt at four")
			}
			if s.events != cached {
				t.Fatal("a failed write published a new event snapshot")
			}
			if _, err := s.Append(payload); !errors.Is(err, ErrStoreFailed) {
				t.Fatal("the store allowed a write after an uncertain or failed commit")
			}

			if s.Close() != nil {
				t.Fatal("could not close the failed store before reopening")
			}
			saved := readReceipts(t, path)
			s = mustOpen(t, folder, StoreOptions{})
			if durable {
				r, _, ok := readReceipt([]byte(saved[uid(1)]), s.opts.MaxResultBytes)
				if s.Next() != 10 || s.Len() != 0 || s.Bytes() != 0 ||
					!ok || r.State != receiptInterrupted || r.watermark() != 4 || saved[uid(2)] != original[uid(2)] {
					t.Fatal("reopening after a committed write did not show the complete adoption")
				}
				return
			}
			rows, err := s.Read(1, 4)
			if s.events != cached || err != nil || len(rows) != 2 ||
				rows[0].Seq != 3 || rows[1].Seq != 4 ||
				!bytes.Equal(rows[0].Payload, payload) || !bytes.Equal(rows[1].Payload, payload) ||
				!maps.Equal(saved, original) {
				t.Fatal("reopening after rollback did not show the original counter, event rows and receipt bytes")
			}
		})
	}
}

func TestHistoryStoreWelcomeBoundaries(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	t.Run("inclusive bounds and rejected marks make no writes", func(t *testing.T) {
		// Serial. This case changes the shared commit setting.
		for _, empty := range []bool{false, true} {
			folder, _ := newState(t)
			payload := fixtureFactsPayload(t, "old")
			floor := uint64(2)
			if empty {
				floor = 4
			}
			historySeedStore(t, mustCreate(t, folder, StoreOptions{}), [][]byte{payload, payload, payload, payload}, floor)
			s := mustOpen(t, folder, StoreOptions{})
			cached := s.events
			calls := 0
			restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
				calls++
				return db.Update(write)
			})
			func() {
				defer restore()
				for _, mark := range []uint64{floor, 4} {
					if adopted, err := s.adoptWelcomeMark(t.Context(), mark, NewOutgoingFilter(), nil); adopted || err != nil {
						t.Errorf("an inclusive endpoint %d was not a successful no-op", mark)
					}
				}
				for _, mark := range []uint64{floor - 1, uint64(math.MaxInt64) + 1, math.MaxUint64} {
					if adopted, err := s.adoptWelcomeMark(t.Context(), mark, NewOutgoingFilter(), nil); adopted || err == nil {
						t.Errorf("invalid mark %d was not rejected", mark)
					}
				}
				unwritten := uint64(5)
				if adopted, err := s.adoptWelcomeMark(t.Context(), 9, NewOutgoingFilter(), &unwritten); adopted || err == nil {
					t.Error("an inherited seal beyond the original last number was accepted")
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if adopted, err := s.adoptWelcomeMark(ctx, 9, NewOutgoingFilter(), nil); adopted || !errors.Is(err, context.Canceled) {
					t.Error("a canceled adoption did not report cancellation")
				}
			}()
			if calls != 0 || s.events != cached {
				t.Fatal("an in-range or invalid mark changed the history")
			}
		}
	})

	for _, tc := range []struct {
		name       string
		damagedRow int
		mark       uint64
	}{
		{"damage below the mark leaves the file alone", 2, 9},
		{"damage in the second validation batch leaves the file alone", 33, 43},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			folder, _ := newState(t)
			path := folder.Paths().Store
			payload := fixtureFactsPayload(t, "valid retained row")
			rows := append(slices.Repeat([][]byte{payload}, tc.damagedRow-1), []byte{0xff})
			historySeedStore(t, mustCreate(t, folder, StoreOptions{}), rows, 0)
			before := historyFileBytes(t, path)
			s := mustOpen(t, folder, StoreOptions{})
			cached := s.events
			calls := 0
			restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
				calls++
				return db.Update(write)
			})
			defer restore()
			adopted, err := s.adoptWelcomeMark(t.Context(), tc.mark, NewOutgoingFilter(), nil)
			if adopted || !errors.Is(err, ErrStoreDamaged) {
				t.Fatal("the higher mark did not reject the malformed retained row as damage")
			}
			if calls != 0 || s.events != cached || s.Close() != nil || !bytes.Equal(before, historyFileBytes(t, path)) {
				t.Fatal("adoption changed a damaged history")
			}
		})
	}

	t.Run("last legal mark remains exhausted after reopen", func(t *testing.T) {
		t.Parallel()
		folder, _ := newState(t)
		s := mustCreate(t, folder, StoreOptions{})
		if adopted, err := s.adoptWelcomeMark(t.Context(), math.MaxInt64, NewOutgoingFilter(), nil); !adopted || err != nil {
			t.Fatal("could not adopt the last legal mark")
		}
		s = reopen(t, folder, s, StoreOptions{})
		if s.Next() != uint64(math.MaxInt64)+1 || s.Len() != 0 {
			t.Fatal("the last legal mark did not reopen with the exhausted counter")
		}
		payload := fixtureFactsPayload(t, "too late")
		if n, err := s.Append(payload); n != 0 || !errors.Is(err, ErrSequenceExhausted) {
			t.Fatal("an append allocated an event after the last legal mark")
		}
	})
}

func historyTransactionNext(tx *bolt.Tx) uint64 {
	return binary.BigEndian.Uint64(tx.Bucket(metaBucket).Get(nextKey))
}
