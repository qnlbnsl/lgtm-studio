package link

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5RequiredActionReportWaits(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, action := range []string{"description", "repository"} {
		t.Run(action, func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			for _, boundary := range []string{"higher_Welcome", "failed_attempt", "full_outbox_ack", "full_outbox_adoption"} {
				t.Run(boundary, func(t *testing.T) {
					// Serial. This case changes the shared commit setting.
					synctest.Test(t, func(t *testing.T) {
						testSprint5RequiredActionReportWaits(t, action, boundary)
					})
				})
			}
		})
	}
}

func testSprint5RequiredActionReportWaits(t *testing.T, action, boundary string) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{MaxEvents: 2})
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the repository fixture root")
	}
	commands := sprint5Commands(root)
	cmd := commands[4]
	if action == "repository" {
		cmd = commands[5]
	}

	var receiptBeforeReport atomic.Bool
	t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		return db.Update(func(tx *bolt.Tx) error {
			receipts := tx.Bucket(receiptsBucket)
			key := []byte(cmd.GetId())
			previous, _, _ := readReceipt(receipts.Get(key), store.opts.MaxResultBytes)
			// Read the last durable event before the receipt transaction writes.
			bounds := tx.Bucket(metaBucket).Get(nextKey)
			next := binary.BigEndian.Uint64(bounds)
			eventKey := numberKey(next - 1)
			latest, _ := decodeNumberedReport(next-1, tx.Bucket(eventsBucket).Get(eventKey[:]))
			if err := write(tx); err != nil {
				return err
			}
			current, _, ok := readReceipt(receipts.Get(key), store.opts.MaxResultBytes)
			if ok && previous.State == receiptStarted && current.State == receiptFinished &&
				bytes.Equal(current.Result, []byte{byte(commandDone)}) &&
				latest.GetHarnessDescribed().GetCommandId() != cmd.GetId() &&
				latest.GetRepositoryMade().GetCommandId() != cmd.GetId() {
				receiptBeforeReport.Store(true)
			}
			return nil
		})
	}))
	f.configure(t, store)

	reached, resume := make(chan struct{}, 1), make(chan struct{})
	barrier := func(ctx context.Context) error {
		reached <- struct{}{}
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		describe: func(ctx context.Context, _ string, _ *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			return &linkv1.HarnessDescribed{Result: &linkv1.HarnessDescribed_Description{
				Description: &linkv1.HarnessDescription{
					AdapterVersion: "fixture-version",
					SignedIn:       true,
					Modes:          []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic review"}},
				},
			}}, barrier(ctx)
		},
		repositoryRoot: root,
		initRepository: func(context.Context, *os.File) error {
			return nil
		},
		checkpoint: func(ctx context.Context, point, agent, id string, number uint64) error {
			if point == "after-repository-created" && agent == "" && id == cmd.GetId() && number == 0 {
				return barrier(ctx)
			}
			return nil
		},
	})

	active := f.approve(t)
	active.send(t, commandFrame(cmd))
	receiveNow(t, reached, "the action did not reach its completion barrier")
	sprint5Receipt(t, store, cmd, receiptStarted, 0)

	var replacement *wireLeg
	var ended <-chan error
	var acknowledge uint64
	full := boundary == "full_outbox_ack" || boundary == "full_outbox_adoption"
	if full {
		for range 2 {
			if _, err := store.Append(fixtureFactsPayload(t, "retained capacity fixture")); err != nil {
				t.Fatal("could not fill the outbox with retained evidence")
			}
		}
		acknowledge = eventOnLeg(t, active).GetNumber()
		if store.Len() != 2 {
			t.Fatal("the outbox was not full before completing the action")
		}
	}
	openReplacement := func() {
		t.Helper()
		active.refuse <- peerError(connect.CodeUnavailable, "", "")
		synctest.Wait()
		if f.run.live != nil {
			t.Fatal("the first attempt did not retire")
		}
		replacement, ended = f.openAttempt(t)
		hello := replacement.hello(t)
		f.peer.prove(t, replacement, hello)
		if hello.GetLastEventNumber()+1 != store.Next() {
			t.Fatal("the replacement Hello did not sample the current event number")
		}
	}
	if !full {
		openReplacement()
	}
	next, retained := store.Next(), store.Len()
	close(resume)
	synctest.Wait()

	if store.Next() != next || store.Len() != retained {
		t.Fatal("the completed action took an event number while Hello held the fence")
	}
	if !sprint5HasReceipt(store, cmd, receiptStarted, 0) {
		t.Fatal("the action settled before its required report took a durable number")
	}

	want := next
	switch boundary {
	case "higher_Welcome":
		mark := next + 3
		replacement.send(t, welcomeFrame(runWelcome(waitingApproval, 2, mark)))
		want = mark + 1
	case "failed_attempt":
		replacement.refuse <- peerError(connect.CodeUnavailable, "", "")
		if err := receiveNow(t, ended, "the replacement attempt did not end"); err == nil {
			t.Fatal("the replacement attempt reported a usable Welcome")
		}
	case "full_outbox_ack":
		active.send(t, ackEvent(acknowledge))
	case "full_outbox_adoption":
		openReplacement()
		mark := next + 3
		replacement.send(t, welcomeFrame(runWelcome(waitingApproval, 2, mark)))
		want = mark + 1
	}
	synctest.Wait()

	if receiptBeforeReport.Load() {
		t.Error("the done receipt committed before its required report was durable")
	}
	requireSprint5DurableActionReport(t, store, cmd, want)
	if boundary == "full_outbox_ack" {
		reply := sprint5ReadResult(t, active)
		wantCommandResult(t, reply.result, cmd, commandDone)
		if reply.result.GetLastEventNumber() != want {
			t.Error("the reply did not cover the durable action report")
		}
	}
}

func requireSprint5DurableActionReport(t *testing.T, store *Store, cmd *linkv1.Command, number uint64) {
	t.Helper()
	rows, err := store.Read(number, 1)
	if err != nil || len(rows) != 1 || rows[0].Seq != number || store.Next() != number+1 {
		t.Fatal("the action did not get exactly one durable report after numbering resumed")
	}
	report, err := decodeNumberedReport(number, rows[0].Payload)
	if err != nil {
		t.Fatal("the durable action report did not decode")
	}
	if request := cmd.GetDescribeHarness(); request != nil {
		described := report.GetHarnessDescribed()
		if described.GetCommandId() != cmd.GetId() || described.GetHarness() != request.GetHarness() ||
			!described.GetDescription().GetSignedIn() {
			t.Fatal("the retained description did not match the completed action")
		}
	} else {
		request := cmd.GetMakeRepository()
		made := report.GetRepositoryMade()
		facts := made.GetFacts()
		if made.GetCommandId() != cmd.GetId() || made.GetOperationId() != request.GetOperationId() ||
			facts.GetName() != request.GetName() || facts.GetResolvedPath() != filepath.Join(request.GetExpectedRoot(), request.GetName()) ||
			facts.GetMainBranch() != "main" || facts.FirstCommit != nil {
			t.Fatal("the retained creation evidence did not match the completed action")
		}
	}
	sprint5Receipt(t, store, cmd, receiptFinished, number)
	if err := store.db.View(func(tx *bolt.Tx) error {
		r, _, ok := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(cmd.GetId())), store.opts.MaxResultBytes)
		if !ok || !bytes.Equal(r.Result, []byte{byte(commandDone)}) {
			return errors.New("the saved receipt did not have the done outcome")
		}
		return nil
	}); err != nil {
		t.Fatal("the action did not save a done result after numbering its report")
	}
}

func TestSprint5RunnerEvidenceFaultStopsOwner(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, phase := range []string{"admission", "execution"} {
		t.Run(phase, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newSprint5Peer(t)
				store := mustCreate(t, f.opts.Folder, StoreOptions{})
				f.configure(t, store)
				stop := sprint5Commands("/fixture/repo")[3]
				refused := sprint5AnotherCommand(stop, 31)
				evidenceFault := errors.New("fixture could not persist required runner evidence")
				handedOff := make(chan struct{}, 1)
				useSessionIO(t, func(_ context.Context, _ *session, wire runSessionIO) runSessionIO {
					send := wire.send
					wire.send = func(frame *linkv1.OpenRequest) error {
						if frame.GetCommandResult().GetCommandId() == stop.GetId() {
							select {
							case handedOff <- struct{}{}:
							default:
							}
						}
						return send(frame)
					}
					return wire
				})
				f.run.commands.setRunnerCommands(runnerCommandOptions{
					admit: func(cmd *linkv1.Command, _ func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
						if cmd.GetId() == refused.GetId() {
							return func(context.Context) (linkv1.CommandOutcome, error) {
								return commandFailed, nil
							}, nil
						}
						if phase == "admission" {
							return nil, evidenceFault
						}
						return func(context.Context) (linkv1.CommandOutcome, error) {
							return commandFailed, evidenceFault
						}, nil
					},
				})
				leg := f.approve(t)
				watermark := store.Next() - 1
				leg.send(t, commandFrame(refused))
				refusal := sprint5ReadResult(t, leg).result
				wantCommandResult(t, refusal, refused, commandFailed)
				if refusal.GetLastEventNumber() != watermark {
					t.Error("the fixed refusal changed the durable watermark")
				}

				leg.send(t, commandFrame(stop))
				synctest.Wait()
				if f.run.ctx.Err() == nil || !errors.Is(f.run.fault, evidenceFault) {
					t.Error("the owner did not stop on the runner's local evidence failure")
				}
				if !sprint5HasReceipt(store, stop, receiptStarted, 0) {
					t.Error("the runner's local evidence failure settled the started receipt")
				}
				requireEmpty(t, handedOff, "the runner's local evidence failure sent a command result")
			})
		})
	}
}

func TestSprint5DescriptionRechecksClockBeforeStarting(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, state := range []string{"unavailable", "expired"} {
		t.Run(state, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newSprint5Peer(t)
				store := mustCreate(t, f.opts.Folder, StoreOptions{})
				f.configure(t, store)
				var armed atomic.Bool
				var reads atomic.Int32
				f.run.commands.elapsed = func() (time.Duration, error) {
					// The first two reads cover receipt admission and the common
					// command check. The next read can no longer authorize work.
					if !armed.Load() || reads.Add(1) <= 2 {
						return 5 * time.Second, nil
					}
					if state == "unavailable" {
						return 0, errors.New("fixture elapsed clock became unavailable")
					}
					return 10 * time.Minute, nil
				}

				cmd := sprint5Commands("/fixture/repo")[4]
				var launches atomic.Int32
				f.run.commands.setRunnerCommands(runnerCommandOptions{
					describe: func(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
						launches.Add(1)
						return sprint5ActionReport("", cmd).GetHarnessDescribed(), nil
					},
				})
				leg := f.approve(t)
				watermark := store.Next() - 1
				armed.Store(true)
				leg.send(t, commandFrame(cmd))
				synctest.Wait()
				if launches.Load() != 0 {
					t.Error("the describer started after the conservative clock stopped authorizing it")
				}
				if store.Next() != watermark+1 {
					t.Error("an expired description took an event number")
				}
				result := sprint5ReadResult(t, leg).result
				wantCommandResult(t, result, cmd, commandExpired)
				if result.GetLastEventNumber() != watermark {
					t.Error("the expired description changed the result watermark")
				}
			})
		})
	}
	t.Run("clock_lost_after_dispatch", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, testSprint5DescriptionClockAfterDispatch)
	})
}

func testSprint5DescriptionClockAfterDispatch(t *testing.T) {
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	f := newCommandFixture(t, store, nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sampleRequested, allowSample := make(chan struct{}, 1), make(chan struct{})
	var reads atomic.Int32
	var unavailable atomic.Bool
	f.handler.elapsed = func() (time.Duration, error) {
		if !unavailable.Load() && reads.Add(1) > 2 {
			sampleRequested <- struct{}{}
			select {
			case <-allowSample:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		if unavailable.Load() {
			return 0, errors.New("fixture elapsed clock became unavailable")
		}
		return 5 * time.Second, nil
	}
	f.handler.setSession(f.stream)
	cmd := sprint5Commands("/fixture/repo")[4]
	var launches atomic.Int32
	f.handler.setRunnerCommands(runnerCommandOptions{
		describe: func(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			launches.Add(1)
			return sprint5ActionReport("", cmd).GetHarnessDescribed(), nil
		},
	})
	dispatched := make(chan error, 1)
	go func() {
		_, err := f.handler.handle(ctx, cmd)
		dispatched <- err
	}()
	for {
		synctest.Wait()
		select {
		case err := <-dispatched:
			if err != nil {
				t.Fatal("the command owner failed to dispatch the description")
			}
			// Invalidate the first clock sample that can finish only in the worker.
			unavailable.Store(true)
			close(allowSample)
		default:
			receiveNow(t, sampleRequested, "dispatch stalled away from the clock")
			allowSample <- struct{}{}
			continue
		}
		break
	}
	completion := receiveNow(t, f.handler.runnerCompletions(), "description did not complete after the clock check")
	if launches.Load() != 0 {
		t.Error("the describer started using only a clock sample from the command owner")
	}
	if err := f.handler.finishRunner(ctx, completion); err != nil {
		t.Fatal("the command owner could not settle the description")
	}
	result := receiveNow(t, f.replies, "the owner did not reply to the expired description").result
	wantCommandResult(t, result, cmd, commandExpired)
	if store.Next() != 1 || result.GetLastEventNumber() != 0 {
		t.Error("the expired description advanced the event number or watermark")
	}
}

func TestSprint5HeldReportWarnsOncePerPause(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newSprint5Peer(t)
		store := mustCreate(t, f.opts.Folder, StoreOptions{})
		first := sprint5TextEvent(sprint5ID(12))
		second := sprint5TextEvent(sprint5ID(12))
		second.GetThreadOutput().GetText().Text = sprint5ScreeningValue
		blocked := sprint5RawReport(t, second)
		for i, payload := range [][]byte{sprint5RawReport(t, first), blocked} {
			if n, err := store.Append(payload); err != nil || n != uint64(i+1) {
				t.Fatal("could not seed retained output for the screening pauses")
			}
		}
		f.configure(t, store)
		var unavailable atomic.Bool
		unavailable.Store(true)
		filter := NewCheckedOutgoingFilter(func() ([]string, error) {
			if unavailable.Load() {
				return nil, errors.New("fixture credential refresh unavailable")
			}
			return []string{sprint5ScreeningValue}, nil
		})
		f.run.opts.Filter = filter
		f.run.commands.filter = filter

		leg, _ := f.openAttempt(t)
		f.welcome(t, leg, runWelcome(waitingApproval, 1, 0))
		requireRevisionTwoBareHeartbeat(t, leg, 0)
		countWarnings := func() int {
			t.Helper()
			checkSprint5Diagnostics(t, f)
			warnings := 0
			for _, log := range f.diagnostics(t) {
				if log.Msg == "link_event_held" {
					warnings++
					if log.Code != "credential_screening" || log.Level != "WARN" {
						t.Error("the held report did not use the fixed screening warning")
					}
				}
			}
			return warnings
		}
		synctest.Wait()
		firstWarnings := countWarnings()
		if firstWarnings != 1 {
			t.Fatalf("the first pause logged %d screening warnings, want 1", firstWarnings)
		}
		for range 3 {
			requireRevisionTwoBareHeartbeat(t, leg, reportInterval)
		}
		synctest.Wait()
		beforeSecondPause := countWarnings()
		if beforeSecondPause != firstWarnings {
			t.Errorf("one paused row logged %d screening warnings across heartbeats, want 1", beforeSecondPause)
		}

		unavailable.Store(false)
		requireRevisionTwoBareHeartbeat(t, leg, reportInterval)
		if eventOnLeg(t, leg).GetNumber() != 1 {
			t.Fatal("refresh did not hand off the first row with its original number")
		}
		leg.send(t, ackEvent(1))
		synctest.Wait()
		if countWarnings() != beforeSecondPause+1 {
			t.Error("advancing to a second held row did not log its new pause")
		}
		for range 3 {
			requireRevisionTwoBareHeartbeat(t, leg, reportInterval)
		}
		synctest.Wait()
		if countWarnings() != beforeSecondPause+1 {
			t.Error("the second pause logged again while the same row stayed held")
		}
		rows, err := store.Read(2, 1)
		if err != nil || len(rows) != 1 || rows[0].Seq != 2 || !bytes.Equal(rows[0].Payload, blocked) || store.Next() != 3 {
			t.Fatal("screening changed the second retained row's bytes or number")
		}
	})
}

// TestSprint5RequiredReportKeepsSignalDuringRefusal fixes the order of the required emitter
// (issue 1790). It takes the signal for freed room before each attempt to append. Room freed
// while an attempt is refused must wake it, so that the report and the done receipt still land.
// An emitter that appends first and subscribes afterwards misses that signal and waits for good.
// No seam lies after the refusal, so the fixture acts inside the refused attempt itself: the
// filter's refresh runs under the numbering lock, after the emitter subscribed and before the
// store checks its room.
func TestSprint5RequiredReportKeepsSignalDuringRefusal(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, action := range []string{"description", "repository"} {
		t.Run(action, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				testSprint5RequiredReportKeepsSignalDuringRefusal(t, action)
			})
		})
	}
}

func testSprint5RequiredReportKeepsSignalDuringRefusal(t *testing.T, action string) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{MaxEvents: 2})
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the repository fixture root")
	}
	commands := sprint5Commands(root)
	cmd := commands[4]
	if action == "repository" {
		cmd = commands[5]
	}
	f.configure(t, store)

	reached, resume := make(chan struct{}, 1), make(chan struct{})
	barrier := func(ctx context.Context) error {
		reached <- struct{}{}
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		describe: func(ctx context.Context, _ string, _ *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			return &linkv1.HarnessDescribed{Result: &linkv1.HarnessDescribed_Description{
				Description: &linkv1.HarnessDescription{
					AdapterVersion: "fixture-version",
					SignedIn:       true,
					Modes:          []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic review"}},
				},
			}}, barrier(ctx)
		},
		repositoryRoot: root,
		initRepository: func(context.Context, *os.File) error {
			return nil
		},
		checkpoint: func(ctx context.Context, point, agent, id string, number uint64) error {
			if point == "after-repository-created" && agent == "" && id == cmd.GetId() && number == 0 {
				return barrier(ctx)
			}
			return nil
		},
	})

	active := f.approve(t)
	active.send(t, commandFrame(cmd))
	receiveNow(t, reached, "the action did not reach its completion barrier")
	sprint5Receipt(t, store, cmd, receiptStarted, 0)
	for range 2 {
		if _, err := store.Append(fixtureFactsPayload(t, "retained capacity fixture")); err != nil {
			t.Fatal("could not fill the outbox with retained evidence")
		}
	}
	if store.Len() != 2 {
		t.Fatal("the outbox was not full before completing the action")
	}
	// Retire the attempt, so that the emitter is the only writer that refreshes the filter.
	active.refuse <- peerError(connect.CodeUnavailable, "", "")
	synctest.Wait()
	if f.run.live != nil {
		t.Fatal("the attempt did not retire")
	}

	// The first numbered attempt frees room, which closes the broadcast, and other retained
	// evidence takes that room again before the store checks it, so the attempt is refused.
	// The next attempt, which only the signal can start, frees room for good.
	var attempts atomic.Int32
	ackOldest := func() {
		if err := store.Ack(store.Next() - uint64(store.Len())); err != nil {
			t.Error("could not acknowledge the oldest retained event")
		}
	}
	f.run.opts.Filter.mu.Lock()
	f.run.opts.Filter.refresh = func() ([]string, error) {
		// Only a numbered append holds the numbering lock while it refreshes.
		if f.run.numbering.TryLock() {
			f.run.numbering.Unlock()
			return nil, nil
		}
		switch attempts.Add(1) {
		case 1:
			ackOldest()
			if _, err := store.Append(fixtureFactsPayload(t, "retained capacity fixture")); err != nil {
				t.Error("could not take the freed room with retained evidence")
			}
		case 2:
			ackOldest()
		}
		return nil, nil
	}
	f.run.opts.Filter.mu.Unlock()

	refill := store.Next()
	close(resume)
	synctest.Wait()

	if got := attempts.Load(); got != 2 {
		t.Errorf("the emitter made %d numbered attempts, want 2: the signal sent during the refused attempt was lost", got)
	}
	requireSprint5DurableActionReport(t, store, cmd, refill+1)
}
