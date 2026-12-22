package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperRequest is a permission request of the Claude Code adapter for a shell command.
func keeperRequest(id int, command string) acpFields {
	return acpFields{"id": id, "method": "session/request_permission", "params": acpFields{
		"sessionId": acpFixtureSession,
		"toolCall":  acpFields{"toolCallId": "toolu-" + command, "title": command, "rawInput": acpFields{"command": command}},
		"options":   []acpFields{acpPermissionOption("allow-once", "allow_once"), acpPermissionOption("reject", "reject_once")},
	}}
}

// keeperAnswer answers a request of the fixture's start.
func keeperAnswer(id string, request uint64, decision linkv1.RequestDecision) *linkv1.Command {
	return &linkv1.Command{Id: id, Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
		AgentId: runnerAgent, StartId: runnerStart, Request: request,
		Answer: &linkv1.AnswerRequest_Decision{Decision: decision},
	}}}
}

// An answer to a request of a kept agent reaches the adapter through the keeper. After a handover
// to a keeper of the current build, the start's inventory names the agent alive while the new
// keeper resumes, and the resumed session numbers its requests after the start's earlier ones.
func TestKeeperRequestsAcrossHandover(t *testing.T) {
	t.Parallel()
	older := acpAutoScript().turn(runnerGoal).
		frame(keeperRequest(41, "make test")).permissionReply("allow-once").mark("first-read").wait("go").
		reply(acpFields{"stopReason": "end_turn"}).
		// The handover closes the input. The read then fails, and the agent exits.
		expect("session/prompt", nil)
	f := newKeeperFixture(t, older)
	current := f.build.helper
	f.build.helper = olderBuild(t, current, f.root)
	resumed := acpResumeScript(acpFields{
		"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}},
	}).expect(acpResumeMethod, nil).wait("resume").reply(acpFields{"configOptions": acpFixtureConfig("default", "local", "medium")}).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
		turn(runnerNext).startReport(acpFixtureSession, runnerCleanReport(f.dir)).
		frame(keeperRequest(42, "rm -rf build")).permissionReply("reject").
		frame(runnerText("After the handover.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay")
	resumeLaunch := f.build.launch(t, f.root, "keeper-resumed.json", "fixture", resumed)
	data, err := json.Marshal(struct {
		Manual bool      `json:"manual_start_reports"`
		Steps  acpScript `json:"steps"`
	}{true, resumed})
	if err != nil || os.WriteFile(resumeLaunch.Args[0], data, 0o600) != nil {
		t.Fatal("write the scenario of the resumed session")
	}

	first, cancelFirst := f.open(t, "client-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	asked := f.buffer.wait(t, f.ctx, "the first request", func(e *linkv1.Event) bool { return e.GetRequestAsked() != nil }).GetRequestAsked()
	if asked.GetRequest() != 1 || asked.GetPermission().GetCommand() != "make test" {
		t.Fatalf("the first request was reported as %v", asked)
	}
	if outcome := run(t, f.ctx, first, keeperAnswer("answer-one", 1, linkv1.RequestDecision_REQUEST_DECISION_ALLOW)); outcome != runnerDone {
		t.Fatalf("the answer through the keeper ended with %s", outcome)
	}
	f.marker(t, "first-read")
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the older client did not end: %v", err)
	}
	done()
	cancelFirst()

	f.build.helper, f.launch = current, resumeLaunch
	second, cancelSecond := f.open(t, "client-run-two")
	defer cancelSecond()
	second.InventoryNumbered()
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	// The resumed adapter waits before it answers the resume, so the handover stays open.
	if !guardFixtureWait(f.ctx, func() bool {
		link := keeperOf(second, runnerStart)
		second.mu.Lock()
		defer second.mu.Unlock()
		return link != nil && link.resuming
	}) {
		t.Fatal("no keeper of the current build resumes the session")
	}
	var held []*linkv1.HeldAgentStart
	if err := second.WithInventory(func(starts *linkv1.AgentStarts) error {
		held = starts.GetStarts()
		return nil
	}); err != nil {
		t.Fatalf("the inventory during the handover failed: %v", err)
	}
	if len(held) != 1 || held[0].GetStartId() != runnerStart || !held[0].GetProcessAlive() {
		t.Fatalf("the inventory during the handover is %v, want the start alive", held)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "resume"), nil, 0o600); err != nil {
		t.Fatal("could not release the resume")
	}

	prompt := &linkv1.Command{Id: "prompt-after-update", Action: &linkv1.Command_Prompt{
		Prompt: &linkv1.Prompt{AgentId: runnerAgent, StartId: runnerStart, Turn: 2, Text: runnerNext},
	}}
	if outcome := run(t, f.ctx, second, prompt); outcome != runnerDone {
		t.Fatalf("the message after the handover ended with %s", outcome)
	}
	asked = f.buffer.wait(t, f.ctx, "the request of the resumed session", func(e *linkv1.Event) bool {
		return e.GetRequestAsked().GetTurn() == 2
	}).GetRequestAsked()
	if asked.GetRequest() != 2 || asked.GetRunId() != "client-run-two" || asked.GetPermission().GetCommand() != "rm -rf build" {
		t.Fatalf("the request of the resumed session was reported as %v, want the number 2", asked)
	}
	if outcome := run(t, f.ctx, second, keeperAnswer("answer-two", 2, linkv1.RequestDecision_REQUEST_DECISION_DENY)); outcome != runnerDone {
		t.Fatalf("the denial through the keeper ended with %s", outcome)
	}
	turn := f.buffer.wait(t, f.ctx, "the end of the resumed turn", func(e *linkv1.Event) bool {
		return e.GetTurnEnded().GetTurn() == 2
	}).GetTurnEnded()
	if turn.GetOutcome() != runnerFinished {
		t.Fatalf("the resumed turn ended with %s", turn.GetOutcome())
	}

	stop := &linkv1.Command{Id: "stop-after-update", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, second, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
}
