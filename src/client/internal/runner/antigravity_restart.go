package runner

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func (r *Runner) setAntigravityLevel(ctx context.Context, l *lead, s *acpSession, level linkv1.PermissionLevel) bool {
	s.levels.mu.Lock()
	current := s.levels.level
	s.levels.mu.Unlock()
	if current == level {
		return true
	}
	r.mu.Lock()
	if l.agyRestarting || l.session != s || l.endReason != 0 {
		r.mu.Unlock()
		return false
	}
	l.agyRestarting = true
	turn := l.turn
	active := turn != nil && !turn.finished
	r.mu.Unlock()
	defer r.finishAntigravityRestart(l, s)

	if active {
		if level < current {
			deadline, stop := r.opts.NewCancelTimer(cancelGrace)
			defer stop()
			if _, err := r.cancelTurn(ctx, &linkv1.CancelTurn{AgentId: l.agent, StartId: l.id, Turn: turn.number}, nil, deadline); err != nil {
				return false
			}
		}
		if waitTerminal(ctx, turn) != nil {
			return false
		}
	}
	return r.restartAntigravity(ctx, l, s, level, nil) == nil
}

// restartAntigravity reopens the same conversation only after the old group is
// gone. The guard reads the managed settings once for each process.
func (r *Runner) restartAntigravity(ctx context.Context, l *lead, previous *acpSession, level linkv1.PermissionLevel, refresh func() error) error {
	if err := previous.checkModelPolicy(); err != nil {
		return err
	}
	r.mu.Lock()
	if l.endReason != 0 || l.session != previous || l.agyRequest == nil || r.closing {
		r.mu.Unlock()
		return errRunnerStopping
	}
	request := proto.CloneOf(l.agyRequest)
	process := l.process
	r.mu.Unlock()

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
	defer cancel()
	if process.Stop() != nil || process.GroupGone(cleanup) != nil {
		return errGuardUnproved
	}
	_ = process.Input.Close()
	_ = process.Output.Close()
	<-previous.drained
	noteAntigravityChange(previous.setup.agyState, previous.setup.agyHome)
	if refresh != nil {
		if err := refresh(); err != nil {
			return err
		}
	}

	previous.choices.mu.Lock()
	model, effort := previous.choices.current.model, previous.choices.current.effort
	previous.choices.mu.Unlock()
	previous.requests.mu.Lock()
	requestNumber := previous.requests.next
	previous.requests.mu.Unlock()
	request.Goal, request.OpeningTurn = "", 0
	request.ResumeSessionId = proto.String(previous.id)
	request.PermissionLevel = level
	request.ModelId, request.EffortId = r.optionalKey(model, 128), r.optionalKey(effort, 128)

	path := r.journalPath(l.id)
	if err := recoverGuard(cleanup, path, nil); err != nil {
		return err
	}
	r.mu.Lock()
	if l.endReason != 0 || l.session != previous || r.closing {
		r.mu.Unlock()
		return errRunnerStopping
	}
	l.process = nil
	r.revokeToolsLocked(l)
	if err := r.saveJournal(l.record); err != nil {
		r.mu.Unlock()
		return err
	}
	r.mu.Unlock()
	session, _, err := r.openStart(ctx, l, request)
	if err != nil {
		return err
	}
	if err := session.setModelPolicy(request); err != nil {
		return err
	}
	session.requests.continueAfter(requestNumber)
	return nil
}

func (r *Runner) finishAntigravityRestart(l *lead, previous *acpSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l.agyRestarting = false
	if l.endReason != 0 || l.release != nil {
		return
	}
	if l.session != nil && l.session != previous && l.session.ready {
		r.watchSessionLocked(l)
		return
	}
	// If the old group ended during a failed restart, retire the start with
	// the normal release path. A failed change never runs with looser policy.
	select {
	case <-previous.done:
		reason := reasonOther
		if errors.Is(previous.readErr, context.Canceled) {
			reason = reasonStopped
		}
		r.signalEndLocked(l, reason, true)
		r.startReleaseLocked(l, releaseEvidence{Reason: reason})
	default:
	}
}

func (r *Runner) refreshAntigravityBeforePrompt(ctx context.Context, l *lead, s *acpSession) error {
	if s == nil || s.harness != antigravityHarness {
		return nil
	}
	state, home := s.setup.agyState, s.setup.agyHome
	unlock, err := lockAntigravityRevisions(ctx, state)
	if err != nil {
		return err
	}
	record, _, err := newestAntigravityPair(state, home)
	unlock()
	if err != nil || record.Revision == 0 {
		return err
	}
	r.mu.Lock()
	if l.agyRestarting || l.session != s || l.endReason != 0 {
		r.mu.Unlock()
		return errRunnerStopping
	}
	l.agyRestarting = true
	r.mu.Unlock()
	defer r.finishAntigravityRestart(l, s)
	s.levels.mu.Lock()
	level := s.levels.level
	s.levels.mu.Unlock()
	return r.restartAntigravity(ctx, l, s, level, func() error {
		unlock, err := lockAntigravityRevisions(ctx, state)
		if err != nil {
			return err
		}
		defer unlock()
		record, pair, err := newestAntigravityPair(state, home)
		if err != nil || record.Revision == 0 {
			return err
		}
		if s.setup.maskAntigravity != nil {
			values, _ := AntigravitySessionSecrets(pair.document())
			s.setup.maskAntigravity(values...)
		}
		if err := restoreAntigravityPair(home, pair); err != nil {
			return err
		}
		return writeAntigravityRevision(state, home, record)
	})
}
