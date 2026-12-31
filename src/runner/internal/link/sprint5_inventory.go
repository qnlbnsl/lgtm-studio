package link

import (
	"context"
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// approvedReports belongs to one approval generation of one stream. The numbering
// gate protects its inventory reservation, the number of its Facts and whether the
// inventory committed.
type approvedReports struct {
	ctx      context.Context
	cancel   context.CancelFunc
	facts    uint64
	numbered bool
}

func (r *runnerRun) publishApprovedReports(generation *approvedReports) error {
	ctx := generation.ctx
	var facts *linkv1.Event
	for facts == nil {
		var err error
		facts, err = r.reports.factsEvent(ctx)
		if errors.Is(err, errReadFacts) {
			if err := waitForReportRetry(ctx); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if err := r.publishApprovedReport(generation, facts, 0); err != nil {
		return err
	}
	for {
		// The inventory takes its observation order before its probe, as a requested scan does.
		order := r.reports.order.Add(1)
		err := r.publishApprovedReport(generation, r.reports.harnessEvent(ctx), order)
		if !errors.Is(err, errInventoryOvertaken) {
			if err != nil {
				return err
			}
			break
		}
	}
	return r.publishApprovedReport(generation, nil, 0)
}

// errInventoryOvertaken says that a newer inventory committed while the approved one was
// captured, and that this inventory cannot stand for the generation. The approved
// generation then captures a newer inventory of its own.
//
// A newer inventory that this stream numbered after the generation's Facts stands as the
// generation's HarnessesFound, so one overtake ends the capture. Its observation began
// after the approved one, which began after Facts committed, so it always qualifies while
// the generation lives. Only retired captures raise the committed order without a number,
// and they are retired before a later stream's generation begins.
var errInventoryOvertaken = errors.New("link: a newer inventory committed first")

func (r *runnerRun) publishApprovedReport(generation *approvedReports, event *linkv1.Event, order uint64) error {
	ctx := generation.ctx
	for ctx.Err() == nil {
		// Subscribe before attempting the append so a concurrent acknowledgement cannot be missed.
		space := r.store.spaceAvailable()
		number, err := r.tryApprovedReport(generation, event, order)
		switch {
		case errors.Is(err, ErrCredentialScreening):
			if err := waitForReportRetry(ctx); err != nil {
				return err
			}
		case err != nil:
			return err
		case number != 0:
			if event != nil && number != noNumber {
				r.logger.Info("link_event_buffered", "sequence", number)
			}
			return nil
		default:
			select {
			case <-space:
			case <-ctx.Done():
			}
		}
	}
	return ctx.Err()
}

func waitForReportRetry(ctx context.Context) error {
	timer := time.NewTimer(reportInterval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// tryApprovedReport commits one approved report. The approved HarnessesFound carries its
// observation order and commits under the publication lock of the reporter, so that it takes
// part in the committed order of requested and periodic scans. The publication lock comes
// before the numbering gate, as in (*reporter).publish.
func (r *runnerRun) tryApprovedReport(generation *approvedReports, event *linkv1.Event, order uint64) (uint64, error) {
	if err := r.opts.Filter.Refresh(); err != nil {
		return 0, err
	}
	ctx := generation.ctx
	inventory := event.GetHarnessesFound() != nil
	var queue *reportQueue
	if inventory {
		r.reports.mu.Lock()
		defer r.reports.mu.Unlock()
		queue = &r.reports.queues[harnessReport]
	}
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if inventory && order <= queue.committed {
		if generation.facts == 0 || queue.number <= generation.facts {
			return 0, errInventoryOvertaken
		}
		// The newer committed inventory stands, and AgentStarts follows it.
		r.priority = generation
		return noNumber, nil
	}
	if event != nil {
		number, err := r.tryScreenedReport(ctx, event)
		if number != 0 && inventory {
			r.priority = generation
			queue.committed, queue.number = order, number
			if queue.pending.order <= order {
				queue.pending = snapshot{}
			}
		} else if number != 0 && event.GetFacts() != nil {
			generation.facts = number
		}
		return number, err
	}
	if r.priority != generation {
		return 0, nil
	}
	var number uint64
	err := r.runner.WithInventory(func(starts *linkv1.AgentStarts) error {
		var err error
		number, err = r.tryScreenedReport(ctx, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStarts{AgentStarts: starts},
		})
		return err
	})
	if number != 0 {
		generation.numbered = true
		r.clearInventoryPriority(generation)
	}
	return number, err
}

// noNumber tells publishApprovedReport that an approved report is settled without a
// number of its own, because a newer committed inventory stands for it.
const noNumber = ^uint64(0)

func (r *runnerRun) retireApprovedReports(generation *approvedReports) {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	generation.cancel()
	r.clearInventoryPriority(generation)
}

// clearInventoryPriority wakes ordinary writers that yielded to the inventory.
// The caller holds the numbering gate.
func (r *runnerRun) clearInventoryPriority(generation *approvedReports) {
	if r.priority == generation {
		r.priority = nil
		r.store.notifySpace()
	}
}

func (r *runnerRun) emitRunner(ctx context.Context, event *linkv1.Event) (uint64, error) {
	if linkRevision < 3 {
		return 0, ctx.Err()
	}
	number, err := r.tryRunnerReport(ctx, event)
	if ended := event.GetAgentEnded(); number != 0 && ended != nil && r.opts.OnAgentEnded != nil {
		r.opts.OnAgentEnded(ended.GetAgentId())
	}
	if errors.Is(err, ErrCredentialScreening) && event.GetThreadOutput() == nil {
		// The worker keeps its unnumbered evidence and retries on the space broadcast.
		return 0, nil
	}
	if recoveryStoreCode(err) != "" || errors.Is(err, ErrStoreFailed) || errors.Is(err, ErrSequenceExhausted) {
		if recoveryStoreCode(err) != "" {
			r.store.fenceWrites()
		}
		select {
		case r.runnerFault <- err:
		default:
		}
		r.cancel()
	}
	return number, err
}

func (r *runnerRun) appendRunnerRequired(ctx context.Context, event *linkv1.Event) (uint64, error) {
	for ctx.Err() == nil {
		space := r.store.spaceAvailable()
		number, err := r.tryRunnerReport(ctx, event)
		if number != 0 || err != nil {
			return number, err
		}
		select {
		case <-space:
		case <-ctx.Done():
		}
	}
	return 0, ctx.Err()
}

func (r *runnerRun) tryRunnerReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := r.opts.Filter.Refresh(); err != nil {
		return 0, err
	}
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if r.helloHeld || r.priority != nil {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !r.prepared {
		// A failed first attempt may have ended the fence without reconciling a Welcome.
		filter, unlock := r.lockRegisteredFilter()
		err := r.store.sealInheritedAt(r.announcement.firstEventNumber-1, filter)
		unlock()
		if err != nil {
			return 0, err
		}
		r.prepared = true
	}
	switch event.GetReport().(type) {
	case *linkv1.Event_AgentStartFailed, *linkv1.Event_AgentEnded:
		return r.runner.CommitRelease(event, func() (uint64, error) {
			return r.tryScreenedReport(ctx, event)
		})
	default:
		return r.tryScreenedReport(ctx, event)
	}
}

func (r *runnerRun) tryScreenedReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
	number, err := r.appendScreenedReport(ctx, event)
	if errors.Is(err, ErrOutboxFull) {
		return 0, nil
	}
	return number, err
}

// appendScreenedReport uses the latest registered credentials through the commit.
// Its caller refreshes the external source before acquiring the numbering gate.
func (r *runnerRun) appendScreenedReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
	filter, unlock := r.lockRegisteredFilter()
	defer unlock()
	return r.store.appendFilteredReport(ctx, filter, event)
}

// lockRegisteredFilter borrows the registrations without rereading the external source.
func (r *runnerRun) lockRegisteredFilter() (*OutgoingFilter, func()) {
	filter := r.opts.Filter
	filter.mu.Lock()
	return &OutgoingFilter{secrets: filter.secrets, refreshErr: filter.refreshErr}, filter.mu.Unlock
}
