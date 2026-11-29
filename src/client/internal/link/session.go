package link

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/transport"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

type RunOptions struct {
	Server      enroll.Server
	Credential  *enroll.Credential
	Folder      *state.Folder
	Settings    config.Settings
	ScanOptions harness.ScanOptions
	Version     string
	Logger      *slog.Logger
	// Filter shares known secrets with the process that owns this link.
	Filter *OutgoingFilter

	OnFolderInspectionStart func(context.Context, string, string)
	AfterFolderReport       func(context.Context, uint64) error
	// AfterHistoryAdoption observes durable Welcome reconciliation in tests.
	AfterHistoryAdoption func(context.Context)

	// NewRunner composes the process-lifetime runner after the store and run are known.
	// It is a stub of the test writer for item 9: Run does not call it yet.
	NewRunner func(context.Context, runner.Runtime) (*runner.Runner, error)
	// RunnerCheckpoint observes named points of the repository dispatcher.
	// It is a stub of the test writer for item 9: Run does not read it yet.
	RunnerCheckpoint func(context.Context, string, string, string, uint64) error
	// StoreOptions sizes the outbox that Run opens.
	// It is a stub of the test writer for item 9: Run does not read it yet.
	StoreOptions StoreOptions
}

type RunOutcome uint8

const (
	RunStopped RunOutcome = 1
	RunRestart RunOutcome = 2
	// RunRecoveryStop requires the owner to intervene before running again.
	RunRecoveryStop RunOutcome = 3
)

const (
	reportInterval    = 10 * time.Second
	streamSilence     = 30 * time.Second
	restartSendBudget = 2 * time.Second
	maxPendingReplies = 256
	maxPendingFrames  = 64
	// Leave room in the receive queue for heartbeats and commands.
	maxUnackedEvents = maxPendingFrames / 2
)

var (
	errInvalidFrame     = errors.New("link: invalid response frame")
	errSilentStream     = errors.New("link: the server stopped responding")
	errReceiveQueueFull = errors.New("link: too many pending response frames")
)

var newRunLinkClient = func(server enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
	httpClient, retire, err := transport.NewStreamHTTPClient(server.Address, server.CertificateKeySHA256)
	if err != nil {
		return nil, nil, err
	}
	client := linkv1connect.NewLinkServiceClient(httpClient, server.Address,
		connect.WithReadMaxBytes(linkMessageLimit), connect.WithSendMaxBytes(linkMessageLimit))
	return client, retire, nil
}

var runReportProbes reportProbes

type runSessionIO struct {
	send    func(*linkv1.OpenRequest) error
	receive func() (*linkv1.OpenResponse, error)
}

var wrapRunSessionIO func(context.Context, *session, runSessionIO) runSessionIO

// Run opens or creates the outbox and owns the link until cancellation, a final
// refusal, an accepted restart or a local store fault. The caller owns the folder.
func Run(ctx context.Context, opts RunOptions) (RunOutcome, error) {
	if ctx.Err() != nil {
		return RunStopped, nil
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if opts.Filter == nil {
		opts.Filter = NewOutgoingFilter()
	}
	store, err := CreateStore(opts.Folder, StoreOptions{})
	if err != nil {
		if ctx.Err() != nil {
			return RunStopped, nil
		}
		return stopForStore(logger, err)
	}
	if err := store.checkRunReceipts(); err != nil {
		return stopForStore(logger, errors.Join(err, store.Close()))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if opts.OnFolderInspectionStart != nil || opts.AfterFolderReport != nil {
		ctx = context.WithValue(ctx, folderInspectionHooksKey{}, folderInspectionHooks{
			onStart: opts.OnFolderInspectionStart, afterReport: opts.AfterFolderReport,
		})
	}
	r := clientRun{
		ctx: ctx, cancel: cancel, opts: opts, logger: logger, store: store,
		announcement: newRunIdentity(store.Next()),
	}
	r.reports = newReporterWithEventAppend(opts.Settings, opts.Version, opts.ScanOptions, r.appendEvent, logger, runReportProbes)
	r.commands = newCommandHandler(store, r.reports.scanHarnesses, r.queueResult, nil, logger)
	r.commands.filter = opts.Filter
	r.commands.folderHome = opts.ScanOptions.Home
	linkErr := supervise(ctx, r.attempt)
	revisionStop := isRevisionRefusal(linkErr)
	if revisionStop {
		r.cancel()
	}

	outageErr := r.stopOutage()
	r.commands.stopFolder()
	completion := r.commands.stopScan()
	recoveryErr := errors.Join(r.fault, outageErr)
	interrupted := errors.Is(recoveryErr, errFolderReportInterrupted)
	var scanErr error
	if !revisionStop && !interrupted && recoveryStoreCode(recoveryErr) == "" {
		_, _, scanErr = r.commands.settleScan(completion)
	}
	closeErr := store.Close()
	if revisionStop {
		r.reportFailure(linkFailureCode(linkErr))
		return RunRecoveryStop, nil
	}
	if interrupted {
		return RunStopped, errFolderReportInterrupted
	}
	if err := errors.Join(r.fault, outageErr, scanErr, closeErr); err != nil {
		return stopForStore(logger, err)
	}
	if r.restart {
		return RunRestart, nil
	}
	return RunStopped, nil
}

// clientRun owns process-wide state. During an outage the disconnected worker
// may settle commands. The next session joins it before using commands.
type clientRun struct {
	ctx      context.Context
	cancel   context.CancelFunc
	opts     RunOptions
	logger   *slog.Logger
	store    *Store
	reports  *reporter
	commands *commandHandler

	announcement runIdentity

	live        *liveSession
	endOutage   func() error
	lastReason  string
	sawApproval bool
	restart     bool
	fault       error

	// numbering is the runner numbering gate. helloHeld fences runner appends from the Hello
	// sample until durable reconciliation or the end of the attempt. prepared records that
	// inherited receipts are sealed at the earlier run's boundary.
	numbering sync.Mutex
	helloHeld bool
	prepared  bool
}

func (r *clientRun) attempt(ctx context.Context, welcomed func()) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	client, retire, err := newRunLinkClient(r.opts.Server)
	if err != nil {
		if r.ctx.Err() == nil {
			r.reportFailure("transport_setup")
		}
		return errStream
	}
	if retire != nil {
		retire = sync.OnceFunc(retire)
		defer retire()
	}
	if r.commands != nil && r.commands.required == nil {
		// Every required action report numbers through the fenced emitter of this run.
		r.commands.required = r.appendRequiredEvent
	}
	r.holdNumbering()
	defer r.releaseNumbering()
	bounds := r.store.historyBounds()
	s, err := openSessionWithRevisionFence(ctx, client, r.opts.Server, r.opts.Credential, r.announcement, bounds, r.store.fenceWrites)
	if err != nil {
		if !isRevisionRefusal(err) && r.ctx.Err() == nil {
			r.reportFailure(linkFailureCode(err))
		}
		return err
	}
	defer s.close()
	mark := s.welcome.GetLastEventNumber()
	if mark < bounds.acknowledged || mark > math.MaxInt64 {
		if r.ctx.Err() == nil {
			r.reportFailure(linkFailureCode(errInvalidWelcome))
		}
		return errInvalidWelcome
	}
	r.opts.Filter.AddSecrets(s.welcome.GetConnectionToken())
	welcomed()

	live := &liveSession{run: r}
	r.live = live
	restart, err := live.serve(ctx, s, retire, bounds)
	r.commands.setSession(nil)
	r.live = nil

	var local storeFault
	switch {
	case errors.As(err, &local):
		if r.fault == nil {
			r.stopLocal(local.err)
		}
	case isRevisionRefusal(err):
		// The supervisor returns the verified refusal to Run.
	case restart:
		r.restart = true
		r.cancel()
	case r.ctx.Err() == nil:
		r.reportFailure(linkFailureCode(err))
		var refusal terminalRefusal
		if r.sawApproval && !errors.As(err, &refusal) {
			if err := r.startOutage(); err != nil {
				r.stopLocal(err)
			}
		}
	}
	if err != nil {
		return streamEnd{error: err, at: live.ended}
	}
	return err
}

func (r *clientRun) reconcileWelcome(ctx context.Context, mark uint64, announced historyBounds) (*replay, error) {
	retireCaptures := mark > announced.last
	if retireCaptures {
		r.reports.mu.Lock()
	}
	cursor, err := r.reconcileHistory(ctx, mark)
	if retireCaptures {
		if err == nil {
			r.reports.retireCaptures()
			if scan := r.commands.active; scan != nil {
				scan.cancel()
			}
		} else if recoveryStoreCode(err) != "" {
			// Fence a publisher parked on the report lock before releasing it.
			r.store.fenceWrites()
		}
		r.reports.mu.Unlock()
		if err == nil {
			_, _, err = r.commands.settleScan(r.commands.stopScan())
		}
	}
	return cursor, err
}

func (r *clientRun) reconcileHistory(ctx context.Context, mark uint64) (*replay, error) {
	if mark > r.store.historyBounds().last {
		var inheritedThrough *uint64
		if !r.prepared {
			boundary := r.announcement.firstEventNumber - 1
			inheritedThrough = &boundary
		}
		adopted, err := r.store.adoptWelcomeMark(ctx, mark, r.opts.Filter, inheritedThrough)
		if err != nil {
			return nil, err
		}
		if adopted {
			r.prepared = true
			return &replay{store: r.store, filter: r.opts.Filter, ceiling: mark}, nil
		}
	}
	cursor, err := newReplayWithFilter(r.store, mark, r.opts.Filter)
	if err != nil {
		return nil, err
	}
	if !r.prepared {
		if err := r.store.prepareRun(); err != nil {
			return nil, err
		}
		r.prepared = true
	}
	return cursor, nil
}

func (r *clientRun) stopLocal(err error) {
	if recoveryStoreCode(err) != "" {
		r.store.fenceWrites()
	}
	r.fault = err
	r.cancel()
}

func (r *clientRun) appendReport(ctx context.Context, payload []byte) (uint64, error) {
	event, err := decodeReportCandidate(payload)
	if err != nil {
		return 0, errInvalidReport
	}
	return r.appendEvent(ctx, event)
}

func (r *clientRun) appendEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
	return r.store.appendFilteredReport(ctx, r.opts.Filter, event)
}

func (r *clientRun) captureFacts() error {
	err := r.reports.captureFacts()
	if errors.Is(err, errReadFacts) {
		return nil
	}
	return err
}

func (r *clientRun) startOutage() error {
	if err := r.captureFacts(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan error, 1)
	ticks := time.NewTicker(reportInterval)
	go func() {
		defer ticks.Stop()
		err := r.watchOutage(ctx, ticks.C)
		if err != nil {
			if recoveryStoreCode(err) != "" {
				r.store.fenceWrites()
			}
			r.cancel()
		}
		done <- err
	}()
	r.endOutage = func() error {
		cancel()
		return <-done
	}
	return nil
}

func (r *clientRun) watchOutage(ctx context.Context, ticks <-chan time.Time) error {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-ticks:
			if err := r.captureFacts(); err != nil {
				return err
			}
		case completion := <-r.commands.completions():
			if err := r.commands.finishScan(ctx, completion); err != nil {
				return err
			}
		case completion := <-r.commands.folderCompleted:
			err := r.commands.finishFolder(r.ctx, completion)
			if errors.Is(err, ErrInvalidCommand) {
				r.logger.Warn("link_disconnected", "code", linkFailureCode(err))
			} else if err != nil {
				return err
			}
		case completion := <-r.commands.runnerCompletions():
			if err := r.commands.finishRunner(r.ctx, completion); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *clientRun) stopOutage() error {
	if r.endOutage == nil {
		return nil
	}
	err := r.endOutage()
	r.endOutage = nil
	return err
}

func (r *clientRun) queueResult(ctx context.Context, _ *session, result *linkv1.CommandResult) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(r.live.results) >= maxPendingReplies {
		return errStream
	}
	r.live.results = append(r.live.results, result)
	return nil
}

func (r *clientRun) reportFailure(code string) {
	if r.lastReason == code {
		return
	}
	r.lastReason = code
	switch code {
	case "unknown_machine":
		r.logger.Warn("link_refused", "code", code, "message", "Enroll this machine again.")
	case "link_revision_mismatch", "invalid_welcome_revision":
		r.logger.Warn("link_refused", "code", code, "message", "Install a compatible client using the saved state.")
	case "server_key_mismatch", "certificate_key_mismatch":
		r.logger.Warn("link_refused", "code", code, "message", "Check the server key and enroll again if it changed.")
	case "aborted":
		r.logger.Warn("link_disconnected", "code", code, "message", "Check for another client process using this enrollment.")
	default:
		r.logger.Warn("link_disconnected", "code", code)
	}
}

func linkFailureCode(err error) string {
	var refusal terminalRefusal
	var status *connect.Error
	switch {
	case errors.As(err, &refusal):
		if refusal.fromWire {
			return refusal.Code
		}
		return "invalid_welcome_revision"
	case errors.Is(err, errServerKeyMismatch):
		return "server_key_mismatch"
	case errors.Is(err, transport.ErrCertificateKeyMismatch):
		return "certificate_key_mismatch"
	case errors.Is(err, errEventGap):
		return "event_gap"
	case errors.Is(err, errSilentStream):
		return "server_silent"
	case errors.Is(err, errReceiveQueueFull):
		return "receive_queue_full"
	case errors.Is(err, errInvalidChallenge), errors.Is(err, errInvalidWelcome), errors.Is(err, errInvalidFrame), errors.Is(err, ErrInvalidCommand):
		return "invalid_frame"
	case errors.Is(err, errInvalidCredentials):
		return "invalid_credentials"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, io.EOF):
		return "stream_closed"
	case errors.As(err, &status):
		return status.Code().String()
	default:
		return "stream_failed"
	}
}

type storeFault struct{ err error }

func (storeFault) Error() string { return "link: client.db operation failed" }

func recoveryStoreCode(err error) string {
	switch {
	case errors.Is(err, ErrStoreDamaged), errors.Is(err, ErrStoreMissing):
		return "store_failed"
	default:
		return ""
	}
}

func stopForStore(logger *slog.Logger, err error) (RunOutcome, error) {
	if code := recoveryStoreCode(err); code != "" {
		logger.Error("link_stopped", "code", code, "message", "Restore the original client.db history or remove this machine and enroll again with fresh state.")
		return RunRecoveryStop, nil
	}
	if errors.Is(err, ErrSequenceExhausted) {
		logger.Error("link_stopped", "code", "sequence_exhausted", "message", "An owner must decide how to recover this machine's saved events before restarting.")
		return RunStopped, nil
	}

	logger.Error("link_stopped", "code", "store_failed", "message", "Could not use client.db.")
	// Keep the public store errors while dropping underlying paths and details.
	for _, known := range []error{ErrStoreFailed, ErrStoreUnsafe, ErrStoreClosed, state.ErrStoreOpen, state.ErrFolderClosed} {
		if errors.Is(err, known) {
			return RunStopped, fmt.Errorf("%s: %w", state.StoreFile, known)
		}
	}
	return RunStopped, fmt.Errorf("%s: %w", state.StoreFile, ErrStoreFailed)
}

type liveSession struct {
	run     *clientRun
	replay  *replay
	results []*linkv1.CommandResult
	ended   time.Time
}

type streamReply struct {
	frame      *linkv1.OpenResponse
	err        error
	ackCeiling uint64
	receivedAt time.Time
}

func (l *liveSession) approved() bool {
	return l.run.commands.state.GetApproval() == linkv1.Approval_APPROVAL_APPROVED
}

func (l *liveSession) serve(ctx context.Context, s *session, retire func(), announced historyBounds) (restart bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	wire := runSessionIO{send: s.send, receive: s.receive}
	if wrapRunSessionIO != nil {
		wire = wrapRunSessionIO(ctx, s, wire)
	}

	var workers sync.WaitGroup
	reportFailed := make(chan error, 1)
	var sendErr error
	var timingMu sync.Mutex
	deadline := s.welcomedAt.Add(streamSilence)
	handedThrough := s.welcome.GetLastEventNumber()
	ackedThrough := handedThrough
	var transportEnded time.Time
	var receiveStop error
	var silence *time.Timer
	timingMu.Lock()
	silence = time.AfterFunc(time.Until(deadline), func() {
		timingMu.Lock()
		defer timingMu.Unlock()
		if ctx.Err() != nil || !transportEnded.IsZero() {
			return
		}
		if remaining := time.Until(deadline); remaining > 0 {
			silence.Reset(remaining)
			return
		}
		transportEnded, receiveStop = deadline, errSilentStream
		cancel()
		s.cancel()
	})
	timingMu.Unlock()

	defer func() {
		var local storeFault
		localFault := errors.As(err, &local)
		recovering := localFault && recoveryStoreCode(local.err) != ""
		interrupted := localFault && errors.Is(local.err, errFolderReportInterrupted)
		if recovering {
			l.run.stopLocal(local.err)
		} else if isRevisionRefusal(err) {
			l.run.store.fenceWrites()
		}
		if l.ended.IsZero() {
			l.ended = time.Now()
		}
		timingMu.Lock()
		if !transportEnded.IsZero() && transportEnded.Before(l.ended) {
			l.ended = transportEnded
		}
		if receiveStop != nil && errors.Is(err, context.Canceled) {
			err = receiveStop
			if receiveStop == errSilentStream && sendErr != nil {
				err = sendErr
			}
		}
		cancel()
		silence.Stop()
		timingMu.Unlock()
		if restart && retire != nil {
			// Close the connection before joining workers because the peer
			// can leave a transport write blocked after request cancellation.
			s.cancel()
			retire()
		}
		_ = s.close()
		workers.Wait()
		s.welcome.ConnectionToken = ""
		select {
		case reportErr := <-reportFailed:
			if !recovering && !interrupted && !isRevisionRefusal(err) {
				err = storeFault{reportErr}
			}
		default:
		}
	}()

	send := make(chan *linkv1.OpenRequest, 1)
	sent := make(chan error, 1)
	replies := make(chan streamReply, maxPendingFrames)
	workers.Go(func() {
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case frame := <-send:
				err := wire.send(frame)
				sent <- err
				if err != nil {
					return
				}
			}
		}
	})
	workers.Go(func() {
		for ctx.Err() == nil {
			frame, err := wire.receive()
			receivedAt := time.Now()
			// Account for the frame before handing it to the owner, who may
			// be blocked on a local read or write.
			timingMu.Lock()
			if ctx.Err() != nil || !receivedAt.Before(deadline) {
				timingMu.Unlock()
				return
			}
			if err != nil {
				transportEnded = receivedAt
				timingMu.Unlock()
				// Preserve a terminal reply behind the queued frames.
				select {
				case replies <- streamReply{err: err}:
				case <-ctx.Done():
				}
				return
			}
			deadline = receivedAt.Add(streamSilence)
			select {
			case replies <- streamReply{frame: frame, ackCeiling: handedThrough, receivedAt: receivedAt}:
			default:
				transportEnded, receiveStop = receivedAt, errReceiveQueueFull
				cancel()
				s.cancel()
			}
			timingMu.Unlock()
		}
	})

	if err := l.run.stopOutage(); err != nil {
		return false, storeFault{err}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	cursor, err := l.run.reconcileWelcome(ctx, handedThrough, announced)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return false, ctx.Err()
		}
		return false, storeFault{err}
	}
	l.run.releaseNumbering()
	if l.run.opts.AfterHistoryAdoption != nil {
		l.run.opts.AfterHistoryAdoption(ctx)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	l.replay = cursor
	if l.run.lastReason != "" {
		l.run.logger.Info("link_recovered")
		l.run.lastReason = ""
	}
	l.run.commands.setSession(s)

	var cancelInventory context.CancelFunc
	freshReports := func() {
		l.run.sawApproval = true
		scanCtx, stop := context.WithCancel(ctx)
		cancelInventory = stop
		workers.Go(func() {
			defer stop()
			err := l.run.captureFacts()
			if err == nil {
				_, err = l.run.reports.scanHarnesses(scanCtx, false)
			}
			if err != nil {
				select {
				case reportFailed <- err:
				default:
				}
			}
		})
	}
	if l.approved() {
		freshReports()
	}
	if err := l.run.reports.flush(); err != nil {
		return false, storeFault{err}
	}

	filter := l.run.opts.Filter
	nextBeat := time.Now()
	heartbeats := time.NewTicker(reportInterval)
	defer heartbeats.Stop()
	ready := make(chan struct{})
	close(ready)
	var restartDeadline <-chan time.Time
	requestClosed := false

	// held makes a paused retained row eligible for another try. warned records that its pause
	// has the one fixed warning. It resets only when a row advances or the stream ends.
	busy, haveEvents, held, warned := false, true, false, false
	canSendEvent := func() bool {
		retained := handedThrough+1 < l.run.announcement.firstEventNumber
		return (l.approved() || retained) && haveEvents && handedThrough-ackedThrough < maxUnackedEvents
	}
	sendEvent := func(event *linkv1.Event) {
		timingMu.Lock()
		send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}
		handedThrough = event.GetNumber()
		timingMu.Unlock()
	}
	handle := func(reply streamReply) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reply.err != nil {
			return reply.err
		}
		if sendErr != nil || restartDeadline != nil {
			return nil
		}
		// A queued acknowledgement can only cover handoffs made before it arrived.
		ack := reply.frame.GetEventAck()
		if ack != nil && ack.GetThrough() > reply.ackCeiling {
			l.ended = reply.receivedAt
			return errInvalidFrame
		}
		wasApproved := l.approved()
		restart, err := l.receive(reply.frame)
		if err != nil {
			l.ended = reply.receivedAt
			return err
		}
		if ack != nil {
			ackedThrough = max(ackedThrough, ack.GetThrough())
			if err := l.run.reports.flush(); err != nil {
				return storeFault{err}
			}
		}
		if restart {
			restartDeadline = time.After(restartSendBudget)
		}
		if !wasApproved && l.approved() {
			freshReports()
		}
		if wasApproved && !l.approved() && cancelInventory != nil {
			cancelInventory()
			cancelInventory = nil
		}
		return nil
	}
	for ctx.Err() == nil {
		restarting := restartDeadline != nil
		if restarting && !busy && len(l.results) == 0 && !requestClosed {
			// Send hands bytes to the local request pipe. Close the request
			// side and let the peer finish before canceling, within the same
			// restart deadline.
			if err := s.closeRequest(); err != nil {
				return true, nil
			}
			requestClosed = true
		}
		var dispatch <-chan struct{}
		if !busy && sendErr == nil && (len(l.results) != 0 ||
			!restarting && (!time.Now().Before(nextBeat) || canSendEvent())) {
			dispatch = ready
		}
		select {
		case <-ctx.Done():
			return restarting, ctx.Err()
		case <-restartDeadline:
			return true, nil
		case <-heartbeats.C:
			// A held retained event is checked again at each heartbeat.
			if held {
				held, haveEvents = false, true
			}
		case <-l.run.store.Changed():
			haveEvents = true
		case err := <-reportFailed:
			return false, storeFault{err}
		case completion := <-l.run.commands.completions():
			if err := l.run.commands.finishScan(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case completion := <-l.run.commands.folderCompleted:
			if err := l.run.commands.finishFolder(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case completion := <-l.run.commands.runnerCompletions():
			if err := l.run.commands.finishRunner(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case err := <-sent:
			busy = false
			if err != nil {
				if restarting {
					return true, nil
				}
				// A peer may have ended the RPC with a refusal. Close the
				// request and give the receiver the rest of its silence budget.
				sendErr = err
				_ = s.closeRequest()
			}
		case reply := <-replies:
			if err := handle(reply); err != nil {
				return restarting, err
			}
		case <-dispatch:
			// Give an already received command or refusal a turn before
			// handing another event to the sender.
			select {
			case reply := <-replies:
				if err := handle(reply); err != nil {
					return restarting, err
				}
			default:
			}
			now := time.Now()
			switch {
			case len(l.results) != 0:
				result := l.results[0]
				unlock := filter.lockSecrets()
				if filter.containsSecret(result.GetCommandId()) {
					unlock()
					return false, errInvalidFrame
				}
				send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: result}}
				unlock()
				l.results[0] = nil
				l.results = l.results[1:]
			case restartDeadline != nil:
				continue
			case !now.Before(nextBeat):
				beat := l.run.reports.heartbeat(l.approved())
				unlock := filter.lockSecrets()
				nextBeat = nextBeat.Add((time.Since(nextBeat)/reportInterval + 1) * reportInterval)
				send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: beat}}
				unlock()
			case canSendEvent():
				event, err := cursor.next(sendEvent)
				if errors.Is(err, errReplayHeld) {
					// Keep the number and bytes. Screening or an authoritative mark unblocks it.
					if !warned {
						l.run.logger.Warn("link_event_held", "code", "credential_screening")
						warned = true
					}
					held, haveEvents = true, false
					continue
				}
				if err != nil {
					return false, storeFault{err}
				}
				if event == nil {
					haveEvents = false
					continue
				}
				warned = false
			default:
				continue
			}
			busy = true
		}
	}
	return restartDeadline != nil, ctx.Err()
}

func (l *liveSession) receive(frame *linkv1.OpenResponse) (bool, error) {
	switch msg := frame.GetKind().(type) {
	case *linkv1.OpenResponse_HeartbeatAck:
		if msg.HeartbeatAck != nil {
			return false, nil
		}
	case *linkv1.OpenResponse_EventAck:
		if msg.EventAck != nil {
			if err := l.replay.ack(msg.EventAck.GetThrough()); err != nil {
				if errors.Is(err, ErrAckAhead) {
					return false, errInvalidFrame
				}
				return false, storeFault{err}
			}
			return false, nil
		}
	case *linkv1.OpenResponse_Command:
		restart, err := l.run.commands.handle(l.run.ctx, msg.Command)
		return restart, commandError(err)
	case nil:
		if frame != nil && len(frame.ProtoReflect().GetUnknown()) != 0 {
			return false, nil
		}
	}
	return false, errInvalidFrame
}

func commandError(err error) error {
	switch {
	case err == nil, errors.Is(err, ErrInvalidCommand), errors.Is(err, errScanBusy), errors.Is(err, errFolderBusy),
		errors.Is(err, errCommandWhileWaiting), errors.Is(err, errStream), errors.Is(err, context.Canceled):
		return err
	default:
		return storeFault{err}
	}
}
