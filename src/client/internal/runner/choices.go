package runner

import (
	"context"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// The runner changes the model and the effort of a living session when the command SetChoices
// arrives. The server sends it to an idle agent, and holds it for a working agent until its turn
// ends, so that a change applies from the next turn. The design of the extras of a conversation of
// 2026-12-02 describes it in "A change of model and effort".
//
// Both pinned adapters change an option of a living session through session/set_config_option and
// answer with every option's current value: the Claude Code adapter 0.113.0 serializes the change
// with the session's other changes of its configuration (setSessionConfigOption), and the Codex
// adapter 2.12.1 applies it to the session's state, which its next turn reads.

// acpChoices holds the session's model and effort and the options that carry them. Its own lock
// guards it. A caller that also holds acpSession.mu takes that lock first.
type acpChoices struct {
	mu sync.Mutex
	// configured says that the session's configuration applied the start's choices. model and
	// effort are the options of the configuration then.
	configured    bool
	model, effort acpConfig
	// current is the model and the effort that the adapter last confirmed.
	current       acpCurrentChoices
	policy        *linkv1.StartAgent
	observation   *v1.ModelObservedSelection
	policyBlocked bool
}

// configure records the session's model and effort options after its configuration.
func (c *acpChoices) configure(model, effort acpConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.configured, c.model, c.effort = true, model, effort
	c.current = acpCurrentChoices{model: model.Current, effort: effort.Current}
}

// setChoices sets the session's model, then its effort when one is named. It reports true once the
// adapter confirmed both values. A model that the session's configuration does not offer is refused
// without a call. When the adapter applied the model but not the effort, the model is set back, so
// that a change that the server records as failed changes nothing.
func (s *acpSession) setChoices(ctx context.Context, model string, effort *string) bool {
	if !s.safeKey(model) || effort != nil && !s.safeKey(*effort) {
		return false
	}
	// One change of the configuration runs at a time, also beside a change of the level.
	leave, entered := s.levels.enter(ctx, s.done)
	if !entered {
		return false
	}
	defer leave()
	c := &s.choices
	c.mu.Lock()
	configured, modelOption, effortOption, previous := c.configured, c.model, c.effort, c.current
	c.mu.Unlock()
	if !configured || !modelOption.offers(model) ||
		s.harness != antigravityHarness && effort != nil && !acpIdentifier(effortOption.ID, 128) {
		return false
	}
	current, err := s.changeOption(ctx, modelOption.ID, model)
	if err != nil || current.model != model {
		if err == nil && current.model != previous.model {
			s.restoreModel(ctx, modelOption.ID, previous.model)
		}
		return false
	}
	s.recordChoices(current)
	if effort == nil {
		return true
	}
	if s.harness == antigravityHarness {
		c.mu.Lock()
		effortOption = c.effort
		c.mu.Unlock()
		if !effortOption.offers(*effort) {
			s.restoreModel(ctx, modelOption.ID, previous.model)
			return false
		}
	}
	current, err = s.changeOption(ctx, effortOption.ID, *effort)
	if err != nil || current.model != model || current.effort != *effort {
		if model != previous.model {
			s.restoreModel(ctx, modelOption.ID, previous.model)
		}
		return false
	}
	s.recordChoices(current)
	return true
}

// restoreModel sets the session's model back to the one that the adapter confirmed before. The
// caller holds the lane.
func (s *acpSession) restoreModel(ctx context.Context, option, model string) {
	if model == "" {
		return
	}
	if current, err := s.changeOption(ctx, option, model); err == nil {
		s.recordChoices(current)
	}
}

// recordChoices records the model and the effort of an answer of the adapter.
func (s *acpSession) recordChoices(current acpCurrentChoices) {
	c := &s.choices
	c.mu.Lock()
	defer c.mu.Unlock()
	if current.model != "" {
		c.current.model = current.model
	}
	c.current.effort = current.effort
}

// validChoices checks the command SetChoices as Admit checks it.
func validChoices(request *linkv1.SetChoices) bool {
	return validTarget(request.GetAgentId(), request.GetStartId()) && acpIdentifier(request.GetModelId(), 128) &&
		(request.EffortId == nil || acpIdentifier(request.GetEffortId(), 128))
}

// admitSetChoices admits the command SetChoices. It is done once the adapter confirmed the model
// and the effort, and it fails when the start has no configured session or the adapter refused a
// value.
func (r *Runner) admitSetChoices(request *linkv1.SetChoices, canStart func() bool) (action, error) {
	if !validChoices(request) {
		return nil, errRunnerCommand
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		r.mu.Lock()
		if !allowed(canStart) {
			r.mu.Unlock()
			return actionExpired, nil
		}
		var session *acpSession
		if l := r.leads[request.GetStartId()]; l != nil && l.agent == request.GetAgentId() && l.endReason == 0 && !l.preparing {
			session = l.session
		}
		r.mu.Unlock()
		if session == nil || !session.setChoices(ctx, request.GetModelId(), request.EffortId) {
			return actionFailed, nil
		}
		return actionDone, nil
	}), nil
}

// keepStartChoices writes a model and an effort that a keeper's session applied into the start's
// saved request, so that a keeper that resumes the session after a handover applies the same
// choices. A change without an effort leaves the model's default.
func (r *Runner) keepStartChoices(start string, choices *linkv1.SetChoices) error {
	request, err := r.readStartRequest(start)
	if err != nil {
		return err
	}
	request.ModelId = proto.String(choices.GetModelId())
	request.EffortId = nil
	if choices.EffortId != nil {
		request.EffortId = proto.String(choices.GetEffortId())
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return errGuardJournal
	}
	return r.writeStartRequest(start, encoded)
}
