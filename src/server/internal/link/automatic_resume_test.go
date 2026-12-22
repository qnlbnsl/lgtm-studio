package link

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The Link edits of the automatic resume of stage 1, part 1 (s1-surv-S2, made in s1-repo-L1).

const (
	resumeAgent = "019abcde-0007-7000-8000-000000000007"
	resumeStart = "019abcde-0008-7000-8000-000000000008"
	resumeRun   = "019abcde-0009-7000-8000-000000000009"
)

func TestAutomaticResumeReasons(t *testing.T) {
	t.Parallel()
	ended := func(reason linkv1.AgentReportReason) bool {
		return validAgentEnded(&linkv1.AgentEnded{AgentId: resumeAgent, StartId: resumeStart, RunId: resumeRun, Reason: reason})
	}
	failed := func(reason linkv1.AgentReportReason) bool {
		return validAgentStartFailed(&linkv1.AgentStartFailed{AgentId: resumeAgent, StartId: resumeStart, RunId: resumeRun, Reason: reason})
	}
	if !ended(linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED) {
		t.Error("The inbox refused an agent that ended with a restart of the machine.")
	}
	if !ended(linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_UPDATED) {
		t.Error("The inbox refused an agent that ended with an update of the client.")
	}
	if !failed(linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED) {
		t.Error("The inbox refused a start that failed with a restart of the machine.")
	}
	if failed(linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_UPDATED) {
		t.Error("The inbox accepted a start that failed with an update of the client, which only ends an agent.")
	}
	if ended(linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED + 1) {
		t.Error("The inbox accepted an unknown reason.")
	}
}

func resumeWithoutMessage() *linkv1.Command {
	return &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
		AgentId: resumeAgent, Harness: "claude", ResolvedPath: "/fixture/checkout",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		ResumeSessionId: proto.String("session-fixture"),
	}}}
}

func TestResumeWithoutMessage(t *testing.T) {
	t.Parallel()
	if _, clean, err := commandAction(resumeWithoutMessage()); err != nil || clean.GetStartAgent().GetGoal() != "" ||
		clean.GetStartAgent().GetResumeSessionId() != "session-fixture" {
		t.Errorf("The outbox refused a resume that writes no message: %v.", err)
	}
	change := func(edit func(*linkv1.StartAgent)) *linkv1.Command {
		command := resumeWithoutMessage()
		edit(command.GetStartAgent())
		return command
	}
	broken := map[string]*linkv1.Command{
		"a new session without a goal":       change(func(s *linkv1.StartAgent) { s.ResumeSessionId = nil }),
		"a resume without a goal at turn 1":  change(func(s *linkv1.StartAgent) { s.OpeningTurn = 1 }),
		"a resume with a blank goal":         change(func(s *linkv1.StartAgent) { s.Goal = "  " }),
		"a new session with a blank goal":    change(func(s *linkv1.StartAgent) { s.ResumeSessionId = nil; s.Goal = "\n" }),
		"a resume with a blank goal, turn 1": change(func(s *linkv1.StartAgent) { s.Goal = " "; s.OpeningTurn = 1 }),
	}
	for name, command := range broken {
		if _, _, err := commandAction(command); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("The outbox accepted %s.", name)
		}
	}
}

// TestInventoryOpensGateBeforeHooks enqueues an automatic resume from the Agents inventory hook,
// in the write that applies the inventory, and sees the start reach the client.
func TestInventoryOpensGateBeforeHooks(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	f.svc.streaming.options.Commands = f.state
	var mu sync.Mutex
	var enqueueErr error
	var resumeID string
	hooks := 0
	agents := PartHooks{
		CommandSettled:  map[CommandKind]func(context.Context, *store.Tx, Settlement) error{},
		AllowAgentStart: sprintFiveCleanupClear,
		InventoryRole:   InventoryAgents,
		AgentStartsApplied: func(ctx context.Context, tx *store.Tx, machineID string, _ *linkv1.AgentStarts) error {
			id, err := f.state.EnqueueCommand(ctx, tx, machineID, resumeWithoutMessage(), 5*time.Minute)
			mu.Lock()
			defer mu.Unlock()
			hooks++
			resumeID, enqueueErr = id, err
			return nil
		},
	}
	registerFolderPart(t, f, agents)
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: sprintFiveProjectsInventory})
	_, peer := openSprintFiveActionPeer(t, f)
	mu.Lock()
	defer mu.Unlock()
	if hooks != 1 {
		t.Fatalf("The Agents inventory hook ran %d times. Want once.", hooks)
	}
	if enqueueErr != nil {
		t.Fatalf("The inventory hook could not enqueue a resume: %v. Gate closed: %t.", enqueueErr,
			errors.Is(enqueueErr, ErrAgentStartsNotReady))
	}
	frame, err := peer.Receive()
	start := frame.GetCommand().GetStartAgent()
	if err != nil || frame.GetCommand().GetId() != resumeID || start == nil || start.Goal != "" ||
		start.GetResumeSessionId() != "session-fixture" {
		t.Fatal("The client did not receive the resume that the inventory hook enqueued.")
	}
}

func TestDefinitiveModelRefusalReportsReachTheOwner(t *testing.T) {
	t.Parallel()
	for _, reason := range []linkv1.AgentReportReason{linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED, linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_BLOCKED} {
		event := &linkv1.Event{Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{AgentId: resumeAgent, StartId: resumeStart, RunId: resumeRun, Reason: reason}}}
		if ordinaryReportKind(event) != ReportAgentStartFailed {
			t.Fatalf("definitive refusal %v was discarded before the agent owner", reason)
		}
	}
}
