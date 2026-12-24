package link

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/actions"
)

const testActionRunID = "0190a1b2-c3d4-7e5f-8a9b-0000000000a1"

// fakeActionRunner keeps the action commands that reach it.
type fakeActionRunner struct {
	runs    []*linkv1.RunAction
	cancels []*linkv1.CancelActionRun
}

func (f *fakeActionRunner) Run(run *linkv1.RunAction, emit actions.Emit) linkv1.CommandOutcome {
	f.runs = append(f.runs, run)
	return outcomeDone
}

func (f *fakeActionRunner) Cancel(cancel *linkv1.CancelActionRun) linkv1.CommandOutcome {
	f.cancels = append(f.cancels, cancel)
	return outcomeDone
}

// The shape of RunAction and CancelActionRun is checked, and each reaches the agent supervisor of actions; a
// runner without one answers them unsupported (stage 2, part 9, sprint F).
func TestActionCommandsReachTheRunner(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	run := func(change func(*linkv1.RunAction)) *linkv1.Command {
		request := &linkv1.RunAction{RunId: testActionRunID, CheckoutPath: "/work/repo", Commit: commit,
			File: ".github/workflows/check.yml", Branch: "feature/x"}
		if change != nil {
			change(request)
		}
		return &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: request}}
	}
	if kind, err := runnerCommandKind(run(nil)); err != nil || kind != runnerActionRun {
		t.Fatalf("a valid run: %v, %v", kind, err)
	}
	for name, change := range map[string]func(*linkv1.RunAction){
		"no identifier":      func(r *linkv1.RunAction) { r.RunId = "run" },
		"relative folder":    func(r *linkv1.RunAction) { r.CheckoutPath = "work/repo" },
		"unclean folder":     func(r *linkv1.RunAction) { r.CheckoutPath = "/work/../repo" },
		"short commit":       func(r *linkv1.RunAction) { r.Commit = "abc123" },
		"commit as a name":   func(r *linkv1.RunAction) { r.Commit = "main" },
		"file outside":       func(r *linkv1.RunAction) { r.File = "../check.yml" },
		"file not an action": func(r *linkv1.RunAction) { r.File = ".github/workflows/check.txt" },
		"long branch":        func(r *linkv1.RunAction) { r.Branch = strings.Repeat("b", 256) },
	} {
		if _, err := runnerCommandKind(run(change)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	cancel := &linkv1.Command{Action: &linkv1.Command_CancelActionRun{CancelActionRun: &linkv1.CancelActionRun{RunId: testActionRunID}}}
	if kind, err := runnerCommandKind(cancel); err != nil || kind != runnerActionCancel {
		t.Fatalf("a valid cancellation: %v, %v", kind, err)
	}

	held := &fakeActionRunner{}
	h := &commandHandler{runner: runnerCommandOptions{actions: held}}
	if outcome := h.actionOutcome(run(nil), runnerActionRun); outcome != outcomeUnsupported {
		t.Fatalf("a handler without required reports answered %v", outcome)
	}
	h.required = func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil }
	if h.actionOutcome(run(nil), runnerActionRun) != outcomeDone || h.actionOutcome(cancel, runnerActionCancel) != outcomeDone ||
		len(held.runs) != 1 || len(held.cancels) != 1 || held.runs[0].GetBranch() != "feature/x" {
		t.Fatalf("runs %v, cancellations %v", held.runs, held.cancels)
	}
	var none *actions.Runner
	h.runner.actions = none
	if outcome := h.actionOutcome(run(nil), runnerActionRun); outcome != outcomeUnsupported {
		t.Fatalf("a runner without actions answered %v", outcome)
	}
}

// The names of a run's plan and the texts of its failed tests leave the machine masked, a report
// that breaks its rules is refused, and a numbered report is valid on replay.
func TestActionReportsAreScreened(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("sk-action-secret-value")
	event := func(report any) *linkv1.Event {
		out := &linkv1.Event{HappenedAt: timestamppb.Now()}
		switch report := report.(type) {
		case *linkv1.Event_ActionRunStarted:
			out.Report = report
		case *linkv1.Event_ActionStepChanged:
			out.Report = report
		case *linkv1.Event_ActionRunEnded:
			out.Report = report
		}
		return out
	}
	started := event(&linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{RunId: testActionRunID,
		Jobs: []*linkv1.ActionJobPlan{{Id: "check", Name: "Check", Steps: []string{"Run echo sk-action-secret-value"}}}}})
	ended := event(&linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{RunId: testActionRunID,
		Outcome: linkv1.RunState_RUN_STATE_FAILED, Reason: "The job Check errored.",
		Tests: &linkv1.TestCounts{Passed: 3, Failed: 1, Failures: []*linkv1.TestFailure{{Name: "pkg.TestBad", File: "bad_test.go",
			Message: "got sk-action-secret-value"}}}}})
	for _, report := range []*linkv1.Event{started, ended} {
		screened, err := filter.screenRunnerReport(report)
		if err != nil {
			t.Fatal(err)
		}
		text := screened.String()
		if strings.Contains(text, "sk-action-secret-value") {
			t.Errorf("a secret left the machine: %s", text)
		}
		data, err := encodeReport(report)
		if err != nil {
			t.Fatalf("a report of a run is not stored: %v", err)
		}
		if _, err := decodeNumberedReport(7, data); err != nil {
			t.Fatalf("a stored report of a run is refused on replay: %v", err)
		}
	}
	manyJobs := make([]*linkv1.ActionJobPlan, 65)
	for i := range manyJobs {
		manyJobs[i] = &linkv1.ActionJobPlan{Id: "j", Name: "j"}
	}
	manyFailures := make([]*linkv1.TestFailure, 51)
	for i := range manyFailures {
		manyFailures[i] = &linkv1.TestFailure{Name: "t"}
	}
	for name, report := range map[string]*linkv1.Event{
		"65 jobs": event(&linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{RunId: testActionRunID, Jobs: manyJobs}}),
		"a step past 64": event(&linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{RunId: testActionRunID,
			Step: 64, State: linkv1.RunState_RUN_STATE_RUNNING}}),
		"no state": event(&linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{RunId: testActionRunID}}),
		"an end that runs": event(&linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{RunId: testActionRunID,
			Outcome: linkv1.RunState_RUN_STATE_RUNNING}}),
		"51 failures": event(&linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{RunId: testActionRunID,
			Outcome: linkv1.RunState_RUN_STATE_FAILED, Tests: &linkv1.TestCounts{Failed: 51, Failures: manyFailures}}}),
		"no run": event(&linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{RunId: "run",
			Outcome: linkv1.RunState_RUN_STATE_PASSED}}),
	} {
		if _, err := filter.screenRunnerReport(report); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
