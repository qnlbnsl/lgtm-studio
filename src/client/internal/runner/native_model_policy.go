package runner

import (
	"context"
	"strings"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// Native observations come from the program's authenticated hooks and status file.
// The first discrepancy is retained for the lifetime of this process.
type nativeModelPolicy struct {
	mu            sync.Mutex
	start         *linkv1.StartAgent
	model, effort string
	observed      *v1.ModelObservedSelection
	blocked       bool
	ready         chan struct{}
	once          sync.Once
}

func newNativeModelPolicy(start *linkv1.StartAgent) *nativeModelPolicy {
	if start.LaunchPolicy == nil {
		return nil
	}
	return &nativeModelPolicy{start: proto.CloneOf(start), ready: make(chan struct{})}
}
func (s *nativeSession) recordModelPolicy(model, effort string) error {
	p := s.policy
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.blocked {
		return acpChoiceRefused
	}
	if model != "" {
		p.model = model
	}
	if effort != "" {
		p.effort = effort
	}
	if p.model == "" || p.effort == "" {
		return nil
	}
	observed, err := observeModelPolicy(p.start, sessionChoices{ModelID: p.model, EffortID: p.effort})
	p.observed, p.blocked = observed, err != nil
	p.once.Do(func() { close(p.ready) })
	return err
}
func (s *nativeSession) checkModelPolicy() error {
	if s == nil || s.policy == nil {
		return nil
	}
	p := s.policy
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.blocked || p.observed == nil {
		return acpChoiceRefused
	}
	return nil
}
func (s *nativeSession) awaitModelPolicy(ctx context.Context) error {
	if s.policy == nil {
		return nil
	}
	select {
	case <-s.policy.ready:
		return s.checkModelPolicy()
	case <-s.exited:
		return errInteractiveEnded
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *nativeSession) modelObservation() *v1.ModelObservedSelection {
	if s == nil || s.policy == nil {
		return nil
	}
	p := s.policy
	p.mu.Lock()
	defer p.mu.Unlock()
	return proto.CloneOf(p.observed)
}
func (l *lead) modelObservation() *v1.ModelObservedSelection {
	if l.native != nil {
		return l.native.modelObservation()
	}
	return l.session.modelObservation()
}

// The program's supported environment controls pin effort and disable fast mode even
// when an owner types a native slash command or a retained profile has other settings.
func nativePolicyEnvironment(source []string, start *linkv1.StartAgent) []string {
	if start.LaunchPolicy == nil {
		return source
	}
	const disabled = "CLAUDE_CODE_DISABLE_FAST_MODE"
	const effort = "CLAUDE_CODE_EFFORT_LEVEL"
	var out []string
	names := disabled + " " + effort
	for _, entry := range source {
		if strings.HasPrefix(entry, AgentEnvironmentVariable+"=") {
			names += " " + strings.TrimPrefix(entry, AgentEnvironmentVariable+"=")
			continue
		}
		if strings.HasPrefix(entry, disabled+"=") || strings.HasPrefix(entry, effort+"=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, AgentEnvironmentVariable+"="+names, disabled+"=1", effort+"="+start.GetEffortId())
}
