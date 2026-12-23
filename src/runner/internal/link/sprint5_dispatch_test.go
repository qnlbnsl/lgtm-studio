package link

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func sprint5ID(n int) string { return scanCommand(n, 1, tNow).GetId() }

type sprint5Peer struct {
	*runPeerFixture
	run     *runnerRun
	elapsed atomic.Int64
}

func newSprint5Peer(t *testing.T) *sprint5Peer {
	t.Helper()
	f := newRunPeerFixture(t, protocols[0])
	return &sprint5Peer{runPeerFixture: f}
}

func (f *sprint5Peer) configure(t *testing.T, store *Store) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	oldClock := readElapsedClock
	readElapsedClock = func() (time.Duration, error) { return 5 * time.Second, nil }
	t.Cleanup(func() { readElapsedClock = oldClock })
	f.opts.Filter = NewOutgoingFilter()
	r := &runnerRun{
		ctx: ctx, cancel: cancel, opts: f.opts, logger: f.opts.Logger, store: store,
		announcement: newRunIdentity(store.Next()),
	}
	r.reports = newReporterWithEventAppend(f.opts.Settings, f.opts.Version, f.opts.ScanOptions, r.appendEvent, r.logger, runReportProbes)
	r.commands = newCommandHandler(store, r.reports.scanHarnesses, r.queueResult, func() (time.Duration, error) {
		return time.Duration(f.elapsed.Load()) + 5*time.Second, nil
	}, r.logger)
	r.commands.filter = f.opts.Filter
	t.Cleanup(func() {
		cancel()
		_ = r.stopOutage()
	})
	f.run = r
}

func (f *sprint5Peer) openAttempt(t *testing.T) (*wireLeg, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(f.run.ctx)
	done := make(chan error, 1)
	finished := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	go func() {
		defer close(finished)
		done <- f.run.attempt(ctx, func() {})
	}()
	return f.next(t, 0), done
}

func (f *sprint5Peer) approve(t *testing.T) *wireLeg {
	t.Helper()
	leg, _ := f.openAttempt(t)
	f.peer.prove(t, leg, leg.hello(t))
	welcome := runWelcome(approvedApproval, 1, f.run.store.Next()-1)
	welcome.ServerTime = timestamppb.New(tNow)
	leg.send(t, welcomeFrame(welcome))
	for range 2 {
		event := eventOnLeg(t, leg)
		if event.GetFacts() == nil && event.GetHarnessesFound() == nil {
			t.Fatal("the stream did not start with the ordinary machine reports")
		}
		leg.send(t, ackEvent(event.GetNumber()))
	}
	synctest.Wait()
	return leg
}

func sprint5Commands(root string) []*linkv1.Command {
	start, prompt, cancel, stop, describe, makeRepo := scanCommand(21, 1, tNow.Add(5*time.Minute)),
		scanCommand(22, 1, tNow.Add(2*time.Minute)), scanCommand(23, 1, tNow.Add(2*time.Minute)),
		scanCommand(24, 1, tNow.Add(2*time.Minute)), scanCommand(25, 1, tNow.Add(5*time.Minute)),
		scanCommand(26, 1, tNow.Add(20*time.Second))
	start.Action = &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
		AgentId: sprint5ID(20), Harness: "claude", ResolvedPath: root,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, Goal: "  Inspect the café.\n",
		// The fixture's folder is not attached, so the start runs there as in a runner's worktree.
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
	}}
	prompt.Action = &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: sprint5ID(20), StartId: start.Id, Turn: 2, Text: "  Check the result.\n",
	}}
	cancel.Action = &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{AgentId: sprint5ID(20), StartId: start.Id, Turn: 2}}
	stop.Action = &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: sprint5ID(20), StartId: start.Id}}
	describe.Action = &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "claude"}}
	makeRepo.Action = &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
		OperationId: sprint5ID(27), Name: "new-repo", ExpectedRoot: root,
	}}
	return []*linkv1.Command{start, prompt, cancel, stop, describe, makeRepo}
}

func sprint5AnotherCommand(cmd *linkv1.Command, n int) *linkv1.Command {
	other := proto.CloneOf(cmd)
	other.Id = sprint5ID(n)
	return other
}

type sprint5Reply struct {
	result *linkv1.CommandResult
	events []*linkv1.Event
}

func sprint5ReadResult(t *testing.T, leg *wireLeg) sprint5Reply {
	t.Helper()
	var observed sprint5Reply
	for {
		frame := historyNextMessage(t, leg)
		if result := frame.GetCommandResult(); result != nil {
			observed.result = result
			return observed
		}
		event := frame.GetEvent()
		if event == nil {
			t.Fatal("the peer received a frame outside the receipt test")
		}
		observed.events = append(observed.events, event)
		leg.send(t, ackEvent(event.GetNumber()))
	}
}

func sprint5RequireResult(t *testing.T, f *sprint5Peer, leg *wireLeg, cmd *linkv1.Command, outcome linkv1.CommandOutcome, watermark uint64) {
	t.Helper()
	reply := sprint5ReadResult(t, leg)
	requireCommandResult(t, reply.result, cmd, outcome, watermark)
	// The sender may hand off the result before the event. Its receipt must
	// still refer to a number already committed on disk.
	if f.run.store.Next() <= watermark {
		t.Fatal("the receipt covered an event that was not durable")
	}
}

func sprint5Receipt(t *testing.T, store *Store, cmd *linkv1.Command, want string, watermark uint64) {
	t.Helper()
	if !sprint5HasReceipt(store, cmd, want, watermark) {
		t.Fatal("the saved receipt did not have the expected state and watermark")
	}
}

func sprint5HasReceipt(store *Store, cmd *linkv1.Command, want string, watermark uint64) bool {
	return store.db.View(func(tx *bolt.Tx) error {
		r, _, ok := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(cmd.Id)), store.opts.MaxResultBytes)
		if !ok || r.State != want || r.watermark() != watermark {
			return errors.New("the saved receipt did not have the expected state and watermark")
		}
		return nil
	}) == nil
}

func sprint5DispatchLocksFree(filter *OutgoingFilter, store *Store) bool {
	if !filter.mu.TryLock() {
		return false
	}
	filter.mu.Unlock()
	if !store.mu.TryLock() {
		return false
	}
	store.mu.Unlock()
	return true
}

func TestSprint5DispatchReceipts(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for i, name := range []string{"start", "prompt", "cancel", "stop", "description", "creation"} {
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) { testSprint5CommandRetry(t, i) })
		})
	}
	t.Run("declines", testSprint5CommandDeclines)
	t.Run("outer frame cap", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5OversizeFrame)
	})
	t.Run("unsafe checkout", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5UnsafeCheckout)
	})
	t.Run("initial goal cancellation", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5InitialCancellation(t, 0) })
	})
	// Review of sprint 6 integration, finding 6: a resumed start opens with a later turn, and the
	// cancellation of that turn still commits its receipt after the start's receipt.
	t.Run("initial goal cancellation of a resumed start", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5InitialCancellation(t, 7) })
	})
	t.Run("occupied background slots", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5OccupiedCommands)
	})
	for _, name := range []string{"expired before publication", "root moved before publication", "ambiguous publication"} {
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) { testSprint5RepositoryBoundary(t, name) })
		})
	}
	t.Run("report survived receipt commit failure", func(t *testing.T) {
		// Serial. This case changes the shared commit setting.
		synctest.Test(t, testSprint5CommandRecovery)
	})
}

func TestSprint5RepositoryCreationExpiry(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, name := range []string{"published_before_expiry", "unpublished_at_expiry", "shutdown_after_publication"} {
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) { testSprint5RepositoryCreationExpiry(t, name) })
		})
	}
}

func testSprint5RepositoryCreationExpiry(t *testing.T, name string) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	defer f.run.cancel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the repository fixture root")
	}

	const lifetime = 2 * time.Second
	cmd := sprint5Commands(root)[5]
	cmd.ExpiresAt = timestamppb.New(tNow.Add(lifetime))
	request := cmd.GetMakeRepository()
	child := filepath.Join(root, request.GetName())
	holdAt := "after-repository-created"
	if name == "unpublished_at_expiry" {
		holdAt = "before-repository-root-recheck"
	}
	reached, release := make(chan struct{}, 1), make(chan struct{})
	cancelled := make(chan error, 1)
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		repositoryRoot: root,
		initRepository: func(context.Context, *os.File) error { return nil },
		checkpoint: func(ctx context.Context, point, agent, id string, number uint64) error {
			if point != holdAt {
				return nil
			}
			if agent != "" || id != cmd.GetId() || number != 0 {
				return errors.New("the repository checkpoint had the wrong identity or number")
			}
			reached <- struct{}{}
			select {
			case <-release:
				return ctx.Err()
			case <-ctx.Done():
				cancelled <- ctx.Err()
				return ctx.Err()
			}
		},
	})

	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(cmd))
	receiveNow(t, reached, "the command did not reach the repository checkpoint")
	sprint5Receipt(t, store, cmd, receiptStarted, 0)
	if name != "unpublished_at_expiry" {
		if info, err := os.Stat(child); err != nil || !info.IsDir() {
			t.Fatal("the creation checkpoint was reached before the repository appeared")
		}
	}

	switch name {
	case "published_before_expiry":
		// Advance both fixture clocks across expiry and the existing five-second grace.
		const held = lifetime + 6*time.Second
		f.elapsed.Store(int64(held))
		time.Sleep(held)
		requireEmpty(t, cancelled, "command expiry cancelled the checkpoint after publication")
		sprint5Receipt(t, store, cmd, receiptStarted, 0)
		if store.Next() != base+1 {
			t.Fatal("the creation took an event number while its checkpoint was held")
		}
		close(release)

		reply := sprint5ReadResult(t, leg)
		wantCommandResult(t, reply.result, cmd, commandDone)
		if reply.result.GetLastEventNumber() != base+1 || store.Next() != base+2 {
			t.Fatal("the done result did not cover exactly one durably numbered creation report")
		}
		if len(reply.events) == 0 {
			reply.events = append(reply.events, eventOnLeg(t, leg))
		}
		if len(reply.events) != 1 || reply.events[0].GetNumber() != base+1 {
			t.Fatal("the peer did not receive exactly the numbered creation report")
		}
		made := reply.events[0].GetRepositoryMade()
		facts := made.GetFacts()
		if facts == nil || made.GetCommandId() != cmd.GetId() || made.GetOperationId() != request.GetOperationId() ||
			facts.GetName() != request.GetName() || facts.GetResolvedPath() != child ||
			facts.GetMainBranch() != "main" || facts.GetCheckedOutBranch() != "main" || !facts.GetClean() ||
			facts.FirstCommit != nil || facts.Remote != nil || facts.GetRemoteOmitted() {
			t.Fatal("the peer did not receive the verified unborn repository facts")
		}
		sprint5Receipt(t, store, cmd, receiptFinished, base+1)
	case "unpublished_at_expiry":
		f.elapsed.Store(int64(lifetime))
		close(release)

		reply := sprint5ReadResult(t, leg)
		wantCommandResult(t, reply.result, cmd, commandExpired)
		if len(reply.events) != 0 || reply.result.GetLastEventNumber() != base || store.Next() != base+1 {
			t.Fatal("expiry before publication produced a creation report")
		}
		if _, err := os.Lstat(child); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("expiry before publication left a named repository")
		}
		sprint5Receipt(t, store, cmd, receiptFinished, base)
	case "shutdown_after_publication":
		f.run.cancel()
		if err := receiveNow(t, cancelled, "runner shutdown left the creation checkpoint running"); !errors.Is(err, context.Canceled) {
			t.Fatal("the creation checkpoint did not end with runner cancellation")
		}
		if store.Next() != base+1 {
			t.Fatal("shutdown produced a creation report")
		}
		sprint5Receipt(t, store, cmd, receiptStarted, 0)
	}
}

func testSprint5CommandRetry(t *testing.T, index int) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not open the fixture repository root")
	}
	cmd := sprint5Commands(root)[index]
	if start := cmd.GetStartAgent(); start != nil {
		start.Goal = " " + strings.Repeat("é", 16383) + "\n"
	}
	if prompt := cmd.GetPrompt(); prompt != nil {
		prompt.Text = " " + strings.Repeat("é", 16383) + "\n"
	}
	started, release := make(chan struct{}, 2), make(chan struct{})
	barrier := func(ctx context.Context) error {
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	report := sprint5ActionReport(f.run.announcement.id, cmd)
	var admitted atomic.Int32
	var inputChanged atomic.Bool
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		admit: func(got *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			admitted.Add(1)
			if !proto.Equal(got, cmd) {
				inputChanged.Store(true)
			}
			if !sprint5DispatchLocksFree(f.opts.Filter, store) {
				inputChanged.Store(true)
			}
			if !sprint5HasReceipt(store, cmd, receiptStarted, 0) {
				inputChanged.Store(true)
			}
			return func(ctx context.Context) (linkv1.CommandOutcome, error) {
				if err := barrier(ctx); err != nil {
					return commandFailed, err
				}
				if !canStart() {
					return commandExpired, nil
				}
				if report != nil {
					_, err := f.run.appendEvent(ctx, report)
					return commandDone, err
				}
				return commandDone, nil
			}, nil
		},
		describe: func(ctx context.Context, id string, request *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			if id != cmd.Id || !proto.Equal(request, cmd.GetDescribeHarness()) {
				inputChanged.Store(true)
			}
			return report.GetHarnessDescribed(), barrier(ctx)
		},
		repositoryRoot: root,
		initRepository: func(ctx context.Context, _ *os.File) error { return barrier(ctx) },
	})
	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(cmd))
	receiveNow(t, started, "the command did not reach its worker")
	sprint5Receipt(t, store, cmd, receiptStarted, 0)
	newest := attemptCommand(cmd, 3)
	for _, attempt := range []*linkv1.Command{newest, newest, attemptCommand(cmd, 2)} {
		leg.send(t, commandFrame(attempt))
	}
	during, err := f.run.appendReport(t.Context(), fixtureFactsPayload(t, "while the command is running"))
	if err != nil || during != base+1 || eventOnLeg(t, leg).GetNumber() != during {
		t.Fatal("the running action blocked an unrelated report or produced a premature result")
	}
	leg.send(t, ackEvent(during))
	base = during
	pending := leg.read()
	requireEmpty(t, pending, "a running command produced a premature result")
	close(release)

	want := base
	if index != 1 && index != 2 {
		want++
	}
	read := receiveNow(t, pending, "the completed command did not reach the peer")
	if read.err != nil {
		t.Fatal("the stream ended during command execution")
	}
	var gotEvent *linkv1.Event
	var gotResult *linkv1.CommandResult
	for frame := read.frame; gotResult == nil || want > base && gotEvent == nil; frame = leg.next(t) {
		switch {
		case frame.GetEvent() != nil && gotEvent == nil && want > base:
			gotEvent = frame.GetEvent()
		case frame.GetCommandResult() != nil && gotResult == nil:
			gotResult = frame.GetCommandResult()
			if store.Next()-1 != want {
				t.Fatal("the command result was sent before its required report committed")
			}
		case frame.GetHeartbeat() != nil:
			leg.send(t, ackHeartbeat())
		default:
			t.Fatal("the active attempt produced an extra or unexpected frame")
		}
		if gotResult != nil && (want == base || gotEvent != nil) {
			break
		}
	}
	requireCommandResult(t, gotResult, newest, commandDone, want)
	if gotEvent != nil {
		if gotEvent.GetNumber() != want {
			t.Fatal("the report did not take the expected number")
		}
		if index == 5 {
			made := gotEvent.GetRepositoryMade()
			facts := made.GetFacts()
			if facts == nil || made.GetCommandId() != cmd.Id || made.GetOperationId() != cmd.GetMakeRepository().GetOperationId() ||
				facts.GetName() != cmd.GetMakeRepository().GetName() || facts.GetResolvedPath() != filepath.Join(root, facts.GetName()) ||
				facts.GetMainBranch() != "main" || facts.GetCheckedOutBranch() != "main" || !facts.GetClean() ||
				facts.FirstCommit != nil || facts.Remote != nil || facts.RemoteOmitted {
				t.Fatal("the creation report did not preserve the command and empty repository evidence")
			}
		} else {
			expected := proto.CloneOf(report)
			expected.HappenedAt = gotEvent.HappenedAt
			expected.Number = want
			if !proto.Equal(gotEvent, expected) {
				t.Fatal("the action report changed on the way to the peer")
			}
		}
		leg.send(t, ackEvent(want))
	}
	unrelated, err := f.run.appendReport(t.Context(), fixtureFactsPayload(t, "unrelated"))
	if err != nil || unrelated != want+1 {
		t.Fatal("could not append the unrelated report after completion")
	}
	// A saved receipt wins even after expiry, and preserves the original watermark.
	f.elapsed.Store(int64(10 * time.Minute))
	retry := attemptCommand(cmd, 4)
	leg.send(t, commandFrame(retry))
	sprint5RequireResult(t, f, leg, retry, commandDone, want)
	requireEmpty(t, started, "a duplicate command executed more than once")
	if admitted.Load() > 1 || inputChanged.Load() {
		t.Fatal("dispatch admitted a duplicate or changed the exact action input")
	}
}

func sprint5ActionReport(run string, cmd *linkv1.Command) *linkv1.Event {
	event := &linkv1.Event{HappenedAt: timestamppb.New(tNow)}
	switch {
	case cmd.GetStartAgent() != nil:
		event.Report = &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: cmd.GetStartAgent().AgentId, StartId: cmd.Id, RunId: run, SessionId: "fixture-session",
		}}
	case cmd.GetStopAgent() != nil:
		stop := cmd.GetStopAgent()
		event.Report = &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: stop.AgentId, StartId: stop.StartId, RunId: run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}
	case cmd.GetDescribeHarness() != nil:
		event.Report = &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
			CommandId: cmd.Id, Harness: "claude", Result: &linkv1.HarnessDescribed_Failure{
				Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING,
			},
		}}
	default:
		return nil
	}
	return event
}

func testSprint5CommandDeclines(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, name := range []string{"waiting", "expired", "wrong exact target", "malformed and oversize"} {
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newSprint5Peer(t)
				store := mustCreate(t, f.opts.Folder, StoreOptions{})
				f.configure(t, store)
				cmd := sprint5Commands("/fixture/repo")[1]
				var calls atomic.Int32
				f.run.commands.setRunnerCommands(runnerCommandOptions{
					admit: func(got *linkv1.Command, _ func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
						calls.Add(1)
						if !proto.Equal(cmd, got) {
							return nil, errors.New("dispatch retargeted a prompt")
						}
						return func(context.Context) (linkv1.CommandOutcome, error) { return commandFailed, nil }, nil
					},
				})
				if name == "waiting" || name == "malformed and oversize" {
					fixture := newCommandFixture(t, store, nil, nil, nil)
					handler := f.run.commands
					handler.send = fixture.handler.send
					handler.setSession(fixture.stream)
					if name == "waiting" {
						handler.applyState(&linkv1.MachineState{Approval: waitingApproval, Revision: fixture.stream.welcome.GetState().GetRevision() + 1})
						if _, err := handler.handle(t.Context(), cmd); !errors.Is(err, errCommandWhileWaiting) {
							t.Fatal("a waiting stream accepted an agent command")
						}
					} else {
						for _, change := range []func(*linkv1.Command){
							func(c *linkv1.Command) { c.Id = uid(22) },
							func(c *linkv1.Command) { c.Attempt = 0 },
							func(c *linkv1.Command) { c.GetPrompt().StartId = uid(21) },
							func(c *linkv1.Command) { c.GetPrompt().Turn = 0 },
							func(c *linkv1.Command) { c.GetPrompt().Text = " \n" },
							func(c *linkv1.Command) { c.GetPrompt().Text = strings.Repeat("a", 32768+129) },
							func(c *linkv1.Command) { c.GetPrompt().Text = strings.Repeat("a", 49152) },
						} {
							bad := proto.CloneOf(cmd)
							change(bad)
							if _, err := handler.handle(t.Context(), bad); !errors.Is(err, ErrInvalidCommand) {
								t.Error("dispatch accepted an invalid command envelope or prompt")
							}
						}
					}
					if store.Next() != 1 || calls.Load() != 0 {
						t.Fatal("invalid input ran work or allocated a number")
					}
					return
				}

				leg := f.approve(t)
				base := store.Next() - 1
				if name == "expired" {
					f.elapsed.Store(int64(2 * time.Minute))
					leg.send(t, commandFrame(cmd))
					sprint5RequireResult(t, f, leg, cmd, commandExpired, base)
					if calls.Load() != 0 {
						t.Fatal("an expired prompt reached runner admission")
					}
					return
				}
				cmd.GetPrompt().StartId = sprint5ID(99)
				leg.send(t, commandFrame(cmd))
				sprint5RequireResult(t, f, leg, cmd, commandFailed, base)
				if calls.Load() != 1 || store.Next()-1 != base {
					t.Fatal("a prompt to the wrong start changed the active lead or produced a report")
				}
			})
		})
	}
}

func testSprint5OversizeFrame(t *testing.T) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	var delivered atomic.Bool
	useSessionIO(t, func(_ context.Context, _ *session, wire runSessionIO) runSessionIO {
		receive := wire.receive
		wire.receive = func() (*linkv1.OpenResponse, error) {
			frame, err := receive()
			if frame.GetCommand() != nil {
				delivered.Store(true)
			}
			return frame, err
		}
		return wire
	})
	leg := f.approve(t)
	cmd := sprint5Commands("/fixture/repo")[1]
	const oversize = 65537
	cmd.GetPrompt().Text = strings.Repeat("x", oversize)
	frame := commandFrame(cmd)
	cmd.GetPrompt().Text = cmd.GetPrompt().Text[:oversize-(proto.Size(frame)-oversize)]
	if proto.Size(frame) != oversize {
		t.Fatal("the fixture did not exceed the outer cap by one byte")
	}
	leg.send(t, frame)
	receiveNow(t, leg.closed, "the oversized frame did not close the stream")
	if delivered.Load() {
		t.Fatal("the transport delivered an oversized frame to the owner")
	}
}

func testSprint5UnsafeCheckout(t *testing.T) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	credential := sprint5ScreeningValue
	f.opts.Filter.AddSecrets(credential)
	cmd := sprint5Commands(filepath.Join("/fixture", credential))[0]
	r, err := runnerForSprint5(t, f, nil, nil)
	if err != nil {
		t.Fatal("could not initialize the offline runner")
	}
	f.run.commands.setRunnerCommands(runnerCommandOptions{admit: r.Admit})
	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(cmd))
	reply := sprint5ReadResult(t, leg)
	requireCommandResult(t, reply.result, cmd, commandFailed, base+1)
	if len(reply.events) == 0 {
		reply.events = append(reply.events, eventOnLeg(t, leg))
	}
	failure := reply.events[0].GetAgentStartFailed()
	if failure.GetAgentId() != cmd.GetStartAgent().AgentId || failure.GetStartId() != cmd.Id ||
		failure.GetRunId() != f.run.announcement.id ||
		failure.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
		t.Fatal("the unsafe checkout did not produce a correlated folder-change report")
	}
	checkSprint5Diagnostics(t, f)
}

// testSprint5InitialCancellation cancels the opening turn of a start before its goal. An opening
// turn of zero leaves StartAgent.opening_turn empty, which names turn 1.
func testSprint5InitialCancellation(t *testing.T, opening uint64) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	actions := sprint5Commands("/fixture/repo")
	start, cancel := actions[0], actions[2]
	start.GetStartAgent().OpeningTurn = opening
	cancel.GetCancelTurn().Turn = max(opening, 1)
	entered, canceled, finishStart := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		admit: func(cmd *linkv1.Command, _ func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			switch {
			case proto.Equal(cmd, start):
				return func(ctx context.Context) (linkv1.CommandOutcome, error) {
					close(entered)
					select {
					case <-finishStart:
						<-canceled
						return commandInterrupted, nil
					case <-ctx.Done():
						return commandFailed, ctx.Err()
					}
				}, nil
			case proto.Equal(cmd, cancel):
				return func(context.Context) (linkv1.CommandOutcome, error) {
					close(canceled)
					return commandDone, nil
				}, nil
			default:
				return nil, errors.New("dispatch changed the exact initial turn control")
			}
		},
	})
	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(start))
	receiveNow(t, entered, "the start did not reach the pre-goal barrier")
	leg.send(t, commandFrame(cancel))
	receiveNow(t, canceled, "the exact turn control did not reach the held goal")
	pending := leg.read()
	requireEmpty(t, pending, "the cancel result went out before the interrupted start receipt")
	close(finishStart)
	first := receiveNow(t, pending, "the start did not send its interrupted result")
	requireCommandResult(t, first.frame.GetCommandResult(), start, commandInterrupted, base)
	sprint5Receipt(t, store, start, receiptFinished, base)
	sprint5RequireResult(t, f, leg, cancel, commandDone, base)
	sprint5Receipt(t, store, cancel, receiptFinished, base)
	unrelated, err := f.run.appendReport(t.Context(), fixtureFactsPayload(t, "unrelated"))
	if err != nil || unrelated != base+1 {
		t.Fatal("canceling before the first goal numbered an agent report")
	}
	for _, item := range []struct {
		cmd     *linkv1.Command
		outcome linkv1.CommandOutcome
	}{{start, commandInterrupted}, {cancel, commandDone}} {
		leg.send(t, commandFrame(item.cmd))
		sprint5RequireResult(t, f, leg, item.cmd, item.outcome, base)
	}
}

func testSprint5OccupiedCommands(t *testing.T) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not open the configured repository root")
	}
	actions := sprint5Commands(root)
	stop, describe, makeRepo := actions[3], actions[4], actions[5]
	creating, describing := make(chan struct{}, 2), make(chan struct{}, 2)
	release := make(chan struct{})
	park := func(ctx context.Context, entered chan<- struct{}) error {
		entered <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		admit: func(cmd *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			if !proto.Equal(cmd, stop) {
				return nil, errors.New("the exact stop changed")
			}
			return func(ctx context.Context) (linkv1.CommandOutcome, error) {
				if !canStart() {
					return commandExpired, nil
				}
				_, err := f.run.appendEvent(ctx, sprint5ActionReport(f.run.announcement.id, stop))
				return commandDone, err
			}, nil
		},
		describe: func(ctx context.Context, _ string, _ *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			return sprint5ActionReport(f.run.announcement.id, describe).GetHarnessDescribed(), park(ctx, describing)
		},
		repositoryRoot: root,
		initRepository: func(ctx context.Context, _ *os.File) error { return park(ctx, creating) },
	})
	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(describe))
	receiveNow(t, describing, "the description slot was not occupied")
	leg.send(t, commandFrame(makeRepo))
	receiveNow(t, creating, "the creation slot was not occupied")
	extraDescribe := sprint5AnotherCommand(describe, 31)
	extraRepo := sprint5AnotherCommand(makeRepo, 32)
	extraRepo.GetMakeRepository().Name = "excess-repo"
	extraRepo.GetMakeRepository().OperationId = sprint5ID(33)
	// A second description waits for the running one instead of failing, because one inventory
	// write asks for the description of every harness at once.
	leg.send(t, commandFrame(extraDescribe))
	for i, cmd := range []*linkv1.Command{extraDescribe, extraRepo} {
		if cmd != extraDescribe {
			leg.send(t, commandFrame(cmd))
			sprint5RequireResult(t, f, leg, cmd, commandFailed, base)
			sprint5Receipt(t, store, cmd, receiptFinished, base)
		}
		expired := sprint5AnotherCommand(cmd, 40+i)
		expired.ExpiresAt = timestamppb.New(tNow)
		leg.send(t, commandFrame(expired))
		sprint5RequireResult(t, f, leg, expired, commandExpired, base)
	}
	for i := 1; i <= 33; i++ {
		if _, err := f.run.appendReport(t.Context(), fixtureFactsPayload(t, "acknowledgement progress")); err != nil {
			t.Fatal("could not fill the stream acknowledgement window")
		}
	}
	for i := uint64(1); i <= 32; i++ {
		if eventOnLeg(t, leg).GetNumber() != base+i {
			t.Fatal("the stream handed off an event out of number order")
		}
	}
	leg.send(t, commandFrame(stop))
	frame := historyNextMessage(t, leg)
	requireCommandResult(t, frame.GetCommandResult(), stop, commandDone, base+34)
	leg.send(t, ackEvent(base+32))
	for i := uint64(33); i <= 34; i++ {
		event := eventOnLeg(t, leg)
		if event.GetNumber() != base+i || (i == 34 && !proto.Equal(event.GetAgentEnded(), sprint5ActionReport(f.run.announcement.id, stop).GetAgentEnded())) {
			t.Fatal("the stream did not resume through the exact stop report after acknowledgement")
		}
		leg.send(t, ackEvent(event.GetNumber()))
	}
	synctest.Wait()
	if store.historyBounds().acknowledged != base+34 {
		t.Fatal("the occupied stream did not durably acknowledge the stop report")
	}
	requireEmpty(t, creating, "the excess creation ran despite the occupied slot")
	requireEmpty(t, describing, "the waiting description ran beside the running one")
	close(release)
	synctest.Wait()
	receiveNow(t, describing, "the waiting description did not run after the running one ended")
	f.run.cancel()
}

func testSprint5RepositoryBoundary(t *testing.T, name string) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not open the fixture parent")
	}
	root := filepath.Join(parent, "repos")
	if os.Mkdir(root, 0o700) != nil {
		t.Fatal("could not create the configured root")
	}
	cmd := sprint5Commands(root)[5]
	before, after := make(chan struct{}, 1), make(chan struct{}, 1)
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		repositoryRoot: root,
		initRepository: func(context.Context, *os.File) error { return nil },
		checkpoint: func(_ context.Context, point, agent, id string, n uint64) error {
			if agent != "" || id != cmd.Id || n != 0 {
				return errors.New("repository checkpoint had the wrong identity or number")
			}
			switch point {
			case "before-repository-root-recheck":
				if !sprint5DispatchLocksFree(f.opts.Filter, store) {
					return errors.New("the repository checkpoint ran under a production lock")
				}
				before <- struct{}{}
				switch name {
				case "expired before publication":
					f.elapsed.Store(int64(20 * time.Second))
				case "root moved before publication":
					if os.Rename(root, root+"-old") != nil || os.Mkdir(root, 0o700) != nil {
						return errors.New("could not replace the configured root")
					}
				}
			case "after-repository-created":
				after <- struct{}{}
				return errors.New("test lost the creation response after publication")
			}
			return nil
		},
	})
	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(cmd))
	receiveNow(t, before, "the command did not reach its exact prepublication checkpoint")
	switch name {
	case "expired before publication":
		sprint5RequireResult(t, f, leg, cmd, commandExpired, base)
	case "root moved before publication":
		reply := sprint5ReadResult(t, leg)
		requireCommandResult(t, reply.result, cmd, commandDone, base+1)
		if len(reply.events) == 0 {
			reply.events = append(reply.events, eventOnLeg(t, leg))
		}
		refused := reply.events[0].GetRepositoryMade()
		if refused.GetRefusal() != linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE ||
			refused.GetCommandId() != cmd.Id || refused.GetOperationId() != cmd.GetMakeRepository().GetOperationId() {
			t.Fatal("the moved root did not give the correlated fixed refusal")
		}
	case "ambiguous publication":
		receiveNow(t, after, "creation did not reach the exact postpublication checkpoint")
		sprint5RequireResult(t, f, leg, cmd, commandFailed, base)
		sprint5Receipt(t, store, cmd, receiptFinished, base)
		retry := attemptCommand(cmd, 2)
		leg.send(t, commandFrame(retry))
		sprint5RequireResult(t, f, leg, retry, commandFailed, base)
		requireEmpty(t, before, "retry started another publication")
	}
	child := cmd.GetMakeRepository().GetName()
	_, statErr := os.Stat(filepath.Join(root, child))
	if name == "ambiguous publication" {
		if statErr != nil || store.Next() != base+1 {
			t.Fatal("ambiguous publication did not preserve the directory without numbering a report")
		}
		return
	}
	for _, dir := range []string{root, root + "-old"} {
		if _, err := os.Stat(filepath.Join(dir, child)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("prepublication rejection left a named repository")
		}
	}
	requireEmpty(t, after, "creation reached publication after its last check should have declined it")
}

func testSprint5CommandRecovery(t *testing.T) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	f.configure(t, store)
	cmd := sprint5Commands("/fixture/repo")[4]
	var issued atomic.Int32
	var interrupted atomic.Bool
	describe := func(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
		issued.Add(1)
		return sprint5ActionReport(f.run.announcement.id, cmd).GetHarnessDescribed(), nil
	}
	f.run.commands.setRunnerCommands(runnerCommandOptions{describe: describe})
	restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		return db.Update(func(tx *bolt.Tx) error {
			if err := write(tx); err != nil {
				return err
			}
			r, _, ok := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(cmd.Id)), store.opts.MaxResultBytes)
			if ok && r.State == receiptFinished {
				interrupted.Store(true)
				return errors.New("fixture interruption before receipt finish")
			}
			return nil
		})
	})
	defer restore()

	leg := f.approve(t)
	base := store.Next() - 1
	leg.send(t, commandFrame(cmd))
	synctest.Wait()
	if !interrupted.Load() || store.Next() != base+2 || issued.Load() != 1 {
		t.Fatal("the report did not commit before the interrupted receipt finish")
	}
	for {
		read := receiveNow(t, leg.read(), "the receipt failure did not terminate the stream")
		if read.err != nil {
			break
		}
		if read.frame.GetCommandResult() != nil {
			t.Fatal("the owner sent a result after receipt commit failed")
		}
	}
	restore()
	store = reopen(t, f.opts.Folder, store, StoreOptions{})
	rows, err := store.Read(base+1, 1)
	if err != nil || len(rows) != 1 {
		t.Fatal("the report did not survive reopening the store")
	}
	saved, err := decodeNumberedReport(base+1, rows[0].Payload)
	if err != nil || saved.GetHarnessDescribed().GetCommandId() != cmd.Id {
		t.Fatal("reopening recovered the wrong numbered report")
	}

	f.configure(t, store)
	f.run.commands.setRunnerCommands(runnerCommandOptions{describe: describe})
	leg = f.approve(t)
	retry := attemptCommand(cmd, 2)
	leg.send(t, commandFrame(retry))
	sprint5RequireResult(t, f, leg, retry, commandInterrupted, base+1)
	if issued.Load() != 1 {
		t.Fatal("the inherited command ran again after the store reopened")
	}
}

func TestDescriptionsRunAcrossHarnesses(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, testDescriptionsRunAcrossHarnesses)
}

func testDescriptionsRunAcrossHarnesses(t *testing.T) {
	f := newSprint5Peer(t)
	f.configure(t, mustCreate(t, f.opts.Folder, StoreOptions{}))
	entered := make(chan string, 3)
	release := make(chan struct{})
	f.run.commands.setRunnerCommands(runnerCommandOptions{
		describe: func(ctx context.Context, id string, req *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
			entered <- id
			select {
			case <-release:
				return nil, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	leg := f.approve(t)
	first := sprint5Commands(t.TempDir())[4]
	second := sprint5AnotherCommand(first, 31)
	other := sprint5AnotherCommand(first, 32)
	other.GetDescribeHarness().Harness = "codex"
	leg.send(t, commandFrame(first))
	if receiveNow(t, entered, "first description stalled") != first.Id {
		t.Fatal("first command changed")
	}
	leg.send(t, commandFrame(second))
	leg.send(t, commandFrame(other))
	if receiveNow(t, entered, "unrelated harness blocked") != other.Id {
		t.Fatal("concurrent probes for the same harness")
	}
	close(release)
	if receiveNow(t, entered, "queued description never started") != second.Id {
		t.Fatal("queued command changed")
	}
}
