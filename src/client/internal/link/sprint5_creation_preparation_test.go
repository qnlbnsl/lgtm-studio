package link

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSprint5RepositoryCreationPreparationTimeout(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newSprint5Peer(t)
		store := mustCreate(t, f.opts.Folder, StoreOptions{})
		f.configure(t, store)
		defer f.run.cancel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal("could not resolve the repository fixture root")
		}

		const lifetime = 2 * time.Second
		const preparationBound = lifetime + 5*time.Second
		cmd := sprint5Commands(root)[5]
		cmd.ExpiresAt = timestamppb.New(tNow.Add(lifetime))
		reached, ended := make(chan struct{}, 1), make(chan error, 1)
		var initializations atomic.Int32
		f.run.commands.setRunnerCommands(runnerCommandOptions{
			repositoryRoot: root,
			initRepository: func(ctx context.Context, _ *os.File) error {
				if initializations.Add(1) != 1 {
					return nil
				}
				reached <- struct{}{}
				<-ctx.Done()
				err := ctx.Err()
				ended <- err
				return err
			},
		})

		leg := f.approve(t)
		base := store.Next() - 1
		startedAt := time.Now()
		leg.send(t, commandFrame(cmd))
		receiveNow(t, reached, "the creation did not start its injected initializer")
		sprint5Receipt(t, store, cmd, receiptStarted, 0)

		time.Sleep(time.Until(startedAt.Add(preparationBound - time.Nanosecond)))
		requireEmpty(t, ended, "the initializer ended before its preparation bound")
		f.elapsed.Store(int64(preparationBound))
		time.Sleep(time.Nanosecond)
		if err := receiveNow(t, ended, "the initializer was still running at the preparation bound"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("the initializer did not end on its preparation deadline")
		}

		reply := sprint5ReadResult(t, leg)
		result := reply.result
		if result.GetCommandId() != cmd.GetId() || result.GetAttempt() != cmd.GetAttempt() {
			t.Fatal("the creation did not settle its exact attempt")
		}
		if result.GetOutcome() != commandExpired {
			t.Errorf("a creation stopped before publication returned %s, want %s", result.GetOutcome(), commandExpired)
		}
		if len(reply.events) != 0 || result.GetLastEventNumber() != base || store.Next() != base+1 {
			t.Error("the expired preparation numbered a repository report")
		}
		// The result can reach the wire before an already numbered report.
		if len(reply.events) == 0 && store.Next() > base+1 {
			leg.send(t, ackEvent(eventOnLeg(t, leg).GetNumber()))
		}
		if _, err := os.Lstat(filepath.Join(root, cmd.GetMakeRepository().GetName())); !errors.Is(err, os.ErrNotExist) {
			t.Error("the expired preparation left a final repository name")
		}
		sprint5Receipt(t, store, cmd, receiptFinished, result.GetLastEventNumber())

		next := sprint5AnotherCommand(cmd, 31)
		next.ExpiresAt = timestamppb.New(tNow.Add(time.Minute))
		next.GetMakeRepository().OperationId = sprint5ID(32)
		next.GetMakeRepository().Name = "next-repo"
		leg.send(t, commandFrame(next))
		nextReply := sprint5ReadResult(t, leg)
		wantCommandResult(t, nextReply.result, next, commandDone)
		if initializations.Load() != 2 {
			t.Fatal("the expired preparation did not free the creation slot")
		}
		events := nextReply.events
		if len(events) == 0 {
			events = append(events, eventOnLeg(t, leg))
		}
		made := events[0].GetRepositoryMade()
		if len(events) != 1 || made.GetCommandId() != next.GetId() || made.GetFacts() == nil ||
			events[0].GetNumber() != nextReply.result.GetLastEventNumber() {
			t.Fatal("the next creation did not publish and number its own repository report")
		}
	})
}
