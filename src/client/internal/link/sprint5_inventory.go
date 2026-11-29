package link

import (
	"context"
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// approvedReports belongs to one approval generation of one stream. The numbering
// gate protects its inventory reservation and records whether the inventory committed.
type approvedReports struct {
	ctx      context.Context
	cancel   context.CancelFunc
	numbered bool
}

func (r *clientRun) publishApprovedReports(generation *approvedReports) error {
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
	if err := r.publishApprovedReport(generation, facts); err != nil {
		return err
	}
	if err := r.publishApprovedReport(generation, r.reports.harnessEvent(ctx)); err != nil {
		return err
	}
	return r.publishApprovedReport(generation, nil)
}

func (r *clientRun) publishApprovedReport(generation *approvedReports, event *linkv1.Event) error {
	ctx := generation.ctx
	for ctx.Err() == nil {
		// Subscribe before attempting the append so a concurrent acknowledgement cannot be missed.
		space := r.store.spaceAvailable()
		number, err := r.tryApprovedReport(generation, event)
		switch {
		case errors.Is(err, ErrCredentialScreening):
			if err := waitForReportRetry(ctx); err != nil {
				return err
			}
		case err != nil:
			return err
		case number != 0:
			if event != nil {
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

func (r *clientRun) tryApprovedReport(generation *approvedReports, event *linkv1.Event) (uint64, error) {
	if err := r.opts.Filter.Refresh(); err != nil {
		return 0, err
	}
	ctx := generation.ctx
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if event != nil {
		number, err := r.tryScreenedReport(ctx, event)
		if number != 0 && event.GetHarnessesFound() != nil {
			r.priority = generation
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

func (r *clientRun) retireApprovedReports(generation *approvedReports) {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	generation.cancel()
	r.clearInventoryPriority(generation)
}

// clearInventoryPriority wakes ordinary writers that yielded to the inventory.
// The caller holds the numbering gate.
func (r *clientRun) clearInventoryPriority(generation *approvedReports) {
	if r.priority == generation {
		r.priority = nil
		r.store.notifySpace()
	}
}

func (r *clientRun) emitRunner(ctx context.Context, event *linkv1.Event) (uint64, error) {
	if linkRevision < 3 {
		return 0, ctx.Err()
	}
	number, err := r.tryRunnerReport(ctx, event)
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

func (r *clientRun) appendRunnerRequired(ctx context.Context, event *linkv1.Event) (uint64, error) {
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

func (r *clientRun) tryRunnerReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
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

func (r *clientRun) tryScreenedReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
	number, err := r.appendScreenedReport(ctx, event)
	if errors.Is(err, ErrOutboxFull) {
		return 0, nil
	}
	return number, err
}

// appendScreenedReport uses the latest registered credentials through the commit.
// Its caller refreshes the external source before acquiring the numbering gate.
func (r *clientRun) appendScreenedReport(ctx context.Context, event *linkv1.Event) (uint64, error) {
	filter, unlock := r.lockRegisteredFilter()
	defer unlock()
	return r.store.appendFilteredReport(ctx, filter, event)
}

// lockRegisteredFilter borrows the registrations without rereading the external source.
func (r *clientRun) lockRegisteredFilter() (*OutgoingFilter, func()) {
	filter := r.opts.Filter
	filter.mu.Lock()
	return &OutgoingFilter{secrets: filter.secrets, refreshErr: filter.refreshErr}, filter.mu.Unlock
}
