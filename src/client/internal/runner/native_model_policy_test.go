package runner

import (
	"context"
	"os"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func nativePolicyStart() *linkv1.StartAgent {
	s := interactiveRequest()
	p := policyStart().LaunchPolicy
	s.ModelId, s.EffortId = proto.String("opus"), proto.String("high")
	p.CanonicalModel = "claude-opus-5-5"
	p.ApprovedModel.Model = &v1.ModelSelection{Harness: "claude", ModelId: "opus", CanonicalModel: p.CanonicalModel}
	p.ApprovedModel.VerifiedAliases = []string{"claude-opus-5-5"}
	p.Placement.RunMode = "interactive"
	p.Placement.SignInId = "local:machine:claude"
	s.LaunchPolicy = p
	return s
}

func TestGovernedNativeStartVerifiesBeforeGoal(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("The native adapter is proven on Linux.")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.MachineID = "machine"
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := nativePolicyStart()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "Say hello"
	start := f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil)
	start.require(t, runnerDone)
	got := waitRow(t, f, "the verified native start", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }).GetAgentStarted()
	if got.GetObservedSelection().GetSelection().GetCanonicalModel() != request.LaunchPolicy.CanonicalModel {
		t.Fatalf("The native launch lacks observed identity: %v", got)
	}
	ended := waitRow(t, f, "the governed native goal", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 }).GetTurnEnded()
	if ended.GetObservedSelection().GetSelection().GetEffort() != v1.ModelEffort_MODEL_EFFORT_HIGH {
		t.Fatal("The native completion lost its observed effort.")
	}

	f.runner.mu.Lock()
	session := f.runner.leads[runnerStart].native
	f.runner.mu.Unlock()
	data := []byte(`{"session_id":"` + session.id + `","model":{"id":"haiku"},"effort":{"level":"high"}}`)
	if err := os.WriteFile(session.transcript.status, data, 0600); err != nil {
		t.Fatal(err)
	}
	stopped := waitRow(t, f, "native drift to stop the process", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if stopped.ObservedSelection.GetSelection().GetModelId() != "haiku" {
		t.Fatal("The native drift stop lost the discrepant observation.")
	}
}

func TestNativePolicyRequiresObservationsAndRetainsDrift(t *testing.T) {
	t.Parallel()
	s := &nativeSession{policy: newNativeModelPolicy(nativePolicyStart())}
	if s.checkModelPolicy() == nil {
		t.Fatal("Requested values were treated as observations.")
	}
	if err := s.recordModelPolicy("opus", ""); err != nil {
		t.Fatal(err)
	}
	if s.checkModelPolicy() == nil {
		t.Fatal("Missing observed effort was accepted.")
	}
	if err := s.recordModelPolicy("", "high"); err != nil {
		t.Fatal(err)
	}
	if err := s.checkModelPolicy(); err != nil {
		t.Fatal(err)
	}
	if err := s.recordModelPolicy("haiku", ""); err == nil {
		t.Fatal("Native model drift was accepted.")
	}
	_ = s.recordModelPolicy("opus", "high")
	if s.checkModelPolicy() == nil || s.modelObservation().GetSelection().GetModelId() != "haiku" {
		t.Fatal("A matching later report erased the first discrepancy.")
	}
}
