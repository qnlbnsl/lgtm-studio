package link

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func seedHistoryBounds(t *testing.T, f *runPeerFixture) {
	t.Helper()
	payload := fixtureFactsPayload(t, "retained")
	f.seed(t, payload, payload, payload, payload)
	s := mustOpen(t, f.opts.Folder, StoreOptions{})
	if s.Ack(2) != nil || s.Close() != nil {
		t.Fatal("could not seed the acknowledged history prefix")
	}
}

func requireHistoryHello(t *testing.T, f *runPeerFixture, leg *wireLeg, first, ack, last uint64) *linkv1.Hello {
	t.Helper()
	hello := requireRevisionTwoAnnouncement(t, f, leg, first)
	if hello.GetAcknowledgedEventNumber() != ack || hello.GetLastEventNumber() != last {
		t.Errorf("Hello announced acknowledged %d and last %d, want %d and %d",
			hello.GetAcknowledgedEventNumber(), hello.GetLastEventNumber(), ack, last)
	}
	return hello
}

func watchHistoryDeletion(t *testing.T, number uint64) <-chan struct{} {
	t.Helper()
	deleted := make(chan struct{}, 1)
	t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		key := numberKey(number)
		removed := false
		err := db.Update(func(tx *bolt.Tx) error {
			before := tx.Bucket(eventsBucket).Get(key[:]) != nil
			if err := write(tx); err != nil {
				return err
			}
			removed = before && tx.Bucket(eventsBucket).Get(key[:]) == nil
			return nil
		})
		if err == nil && removed {
			deleted <- struct{}{}
		}
		return err
	}))
	return deleted
}

func TestHistoryHelloUsesCommittedBounds(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		seedHistoryBounds(t, f)
		acked := watchHistoryDeletion(t, 4)
		cancel, done := f.start(t)
		defer cancel()

		first := f.next(t, 0)
		hello := requireHistoryHello(t, f, first, 5, 2, 4)
		first.send(t, welcomeFrame(runWelcome(waitingApproval, 1, 2)))
		for n := uint64(3); n <= 4; n++ {
			if eventOnLeg(t, first).GetNumber() != n {
				t.Fatalf("the first stream did not replay event %d", n)
			}
			first.send(t, ackEvent(n))
		}
		receiveNow(t, acked, "the final acknowledgement did not remove event four")
		first.refuse <- peerError(connect.CodeUnavailable, "", "")

		second := f.next(t, 15*time.Second)
		retry := requireHistoryHello(t, f, second, 5, 4, 4)
		if retry.GetRunId() != hello.GetRunId() {
			t.Fatal("acknowledging the outbox changed the process identifier")
		}
		cancel()
		f.stop(t, done, nil)
	})
}

func TestHistoryHelloRepeatsAfterLostWelcome(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		seedHistoryBounds(t, f)
		cancel, done := f.start(t)
		defer cancel()

		first := f.next(t, 0)
		hello := requireHistoryHello(t, f, first, 5, 2, 4)
		first.refuse <- peerError(connect.CodeUnavailable, "", "")
		retry := requireHistoryHello(t, f, f.next(t, 15*time.Second), 5, 2, 4)
		if retry.GetRunId() != hello.GetRunId() {
			t.Fatal("losing Welcome changed the process identifier on a retry")
		}
		cancel()
		f.stop(t, done, nil)

		cancelNew, newDone := f.start(t)
		defer cancelNew()
		newHello := requireHistoryHello(t, f, f.next(t, 0), 5, 2, 4)
		if newHello.GetRunId() == hello.GetRunId() {
			t.Fatal("a new invocation repeated the previous process identifier")
		}
		cancelNew()
		f.stop(t, newDone, nil)
	})
}

func TestHistoryHelloSamplesAcrossAppend(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		seedHistoryBounds(t, f)
		store := mustOpen(t, f.opts.Folder, StoreOptions{})
		payload := fixtureFactsPayload(t, "concurrent")
		writing, release := make(chan struct{}), make(chan struct{})
		t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
			close(writing)
			<-release
			return db.Update(write)
		}))
		written := make(chan error, 1)
		go func() {
			_, err := store.Append(payload)
			written <- err
		}()
		<-writing

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := &clientRun{
			ctx: ctx, cancel: cancel, opts: f.opts, store: store, logger: f.log.logger(),
			announcement: newRunIdentity(5),
		}
		done := make(chan error, 1)
		attempting := make(chan struct{})
		go func() {
			close(attempting)
			done <- r.attempt(ctx, func() {})
		}()
		<-attempting
		close(release)
		if <-written != nil {
			t.Fatal("could not append the overlapping event")
		}
		leg := f.next(t, 0)
		hello := requireRevisionTwoAnnouncement(t, f, leg, 5)
		ack, last := hello.GetAcknowledgedEventNumber(), hello.GetLastEventNumber()
		if ack != 2 || (last != 4 && last != 5) {
			t.Fatalf("overlapping Hello announced acknowledged %d and last %d", ack, last)
		}
		cancel()
		receiveNow(t, done, "the canceled attempt did not return")
	})
}
