package link

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
)

func revisionFourSteer() *linkv1.Command {
	steer := scanCommand(28, 1, tNow.Add(2*time.Minute))
	steer.Action = &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: sprint5ID(20), StartId: sprint5ID(21), Turn: 2, Item: 5, Text: "  Use the café.\n",
	}}
	return steer
}

func revisionFourStart() *linkv1.Command {
	start := sprint5Commands("/fixture/repo")[0]
	agent := start.GetStartAgent()
	agent.ResumeSessionId = proto.String("fixture-session")
	agent.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	agent.InstructionsSha256 = make([]byte, 32)
	agent.WorktreeBranch = proto.String("feature/worker")
	agent.SharedClaimAgentId = proto.String(sprint5ID(19))
	return start
}

func TestRevisionFourCommandShapes(t *testing.T) {
	t.Parallel()
	if linkRevision != linkrevision.Current {
		t.Fatalf("the client speaks revision %d, want %d", linkRevision, linkrevision.Current)
	}
	if kind, err := runnerCommandKind(revisionFourSteer()); err != nil || kind != runnerSteer {
		t.Fatalf("a valid Steer was kind %d, error %v", kind, err)
	}
	if kind, err := runnerCommandKind(revisionFourStart()); err != nil || kind != runnerStart {
		t.Fatalf("a start with every field of revision 4 was kind %d, error %v", kind, err)
	}
	broken := []struct {
		name   string
		cmd    func() *linkv1.Command
		change func(*linkv1.Command)
	}{
		{"steer without an item", revisionFourSteer, func(c *linkv1.Command) { c.GetSteer().Item = 0 }},
		{"steer without a turn", revisionFourSteer, func(c *linkv1.Command) { c.GetSteer().Turn = 0 }},
		{"blank steer", revisionFourSteer, func(c *linkv1.Command) { c.GetSteer().Text = " \n" }},
		{"oversize steer", revisionFourSteer, func(c *linkv1.Command) { c.GetSteer().Text = strings.Repeat("a", 32768+129) }},
		{"steer for no agent", revisionFourSteer, func(c *linkv1.Command) { c.GetSteer().AgentId = "agent" }},
		{"short instructions hash", revisionFourStart, func(c *linkv1.Command) { c.GetStartAgent().InstructionsSha256 = make([]byte, 31) }},
		{"empty session to resume", revisionFourStart, func(c *linkv1.Command) { c.GetStartAgent().ResumeSessionId = proto.String("") }},
		{"long session to resume", revisionFourStart, func(c *linkv1.Command) {
			c.GetStartAgent().ResumeSessionId = proto.String(strings.Repeat("s", 257))
		}},
		{"long branch", revisionFourStart, func(c *linkv1.Command) { c.GetStartAgent().WorktreeBranch = proto.String(strings.Repeat("b", 256)) }},
		{"shared claim of no agent", revisionFourStart, func(c *linkv1.Command) { c.GetStartAgent().SharedClaimAgentId = proto.String("lead") }},
	}
	for _, test := range broken {
		cmd := test.cmd()
		test.change(cmd)
		if _, err := runnerCommandKind(cmd); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("%s: error %v, want an invalid command", test.name, err)
		}
	}

	filter := NewOutgoingFilter()
	filter.AddSecrets(sprint5ScreeningValue)
	h := &commandHandler{filter: filter}
	unlock := filter.lockSecrets()
	defer unlock()
	start := revisionFourStart()
	start.GetStartAgent().ResumeSessionId = proto.String(sprint5ScreeningValue)
	if !h.runnerKeysUnsafe(start) || h.runnerKeysUnsafe(revisionFourStart()) || h.runnerKeysUnsafe(revisionFourSteer()) {
		t.Fatal("a session to resume that holds a secret was not refused, or a safe command was")
	}
}

func revisionFourReports(run string) map[string]*linkv1.Event {
	at := timestamppb.New(tNow)
	output := func(kind linkv1.ThreadOutputKind) *linkv1.ThreadOutput {
		return &linkv1.ThreadOutput{AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, Turn: 2, ItemId: sprint5ID(30), Kind: kind}
	}
	tool := output(linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS)
	tool.Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: "Run tests", Revision: 3, Status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED,
		Kind: linkv1.ToolKind_TOOL_KIND_EXECUTE, Preview: "go test ./...\nok", OutputBytes: 1 << 20, OutputCut: true,
	}}
	piece := output(linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT)
	piece.Part = &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{
		Position: 1<<20 - 16384, Text: strings.Repeat("o", 16384),
	}}
	failed := func(reason linkv1.AgentReportReason) *linkv1.Event {
		return &linkv1.Event{HappenedAt: at, Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, Reason: reason,
		}}}
	}
	ended := func(reason linkv1.AgentReportReason) *linkv1.Event {
		return &linkv1.Event{HappenedAt: at, Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, Reason: reason,
		}}}
	}
	return map[string]*linkv1.Event{
		"delivered": {HappenedAt: at, Report: &linkv1.Event_MessageDelivered{MessageDelivered: &linkv1.MessageDelivered{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, Item: math.MaxInt64,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD,
		}}},
		"tool":                 {HappenedAt: at, Report: &linkv1.Event_ThreadOutput{ThreadOutput: tool}},
		"tool output":          {HappenedAt: at, Report: &linkv1.Event_ThreadOutput{ThreadOutput: piece}},
		"session missing":      failed(linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING),
		"instructions missing": failed(linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING),
		"worktree refused":     failed(linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED),
		"end folder changed":   ended(linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED),
		"end adapter missing":  ended(linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING),
		"worktree": {HappenedAt: at, Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, SessionId: "fixture-session",
			WorktreePath: proto.String("/fixture/workspace/worker"),
		}}},
	}
}

func TestRevisionFourReportShapes(t *testing.T) {
	t.Parallel()
	valid := revisionFourReports(sprint5ID(12))
	for name, event := range valid {
		if !isUnnumberedReport(event) {
			t.Errorf("the valid report %q was refused", name)
		}
	}
	broken := []struct {
		name, base string
		change     func(*linkv1.Event)
	}{
		{"unknown delivery", "delivered", func(e *linkv1.Event) { e.GetMessageDelivered().Outcome = 4 }},
		{"no delivery", "delivered", func(e *linkv1.Event) { e.GetMessageDelivered().Outcome = 0 }},
		{"delivery of no item", "delivered", func(e *linkv1.Event) { e.GetMessageDelivered().Item = 0 }},
		{"delivery of no run", "delivered", func(e *linkv1.Event) { e.GetMessageDelivered().RunId = "" }},
		{"tool without a kind", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Kind = 0 }},
		{"unknown tool kind", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Kind = 10 }},
		{"long preview", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Preview = strings.Repeat("p", 2049) }},
		{"output too large", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().OutputBytes = 1<<20 + 1 }},
		{"piece past the limit", "tool output", func(e *linkv1.Event) { e.GetThreadOutput().GetToolOutput().Position++ }},
		{"long piece", "tool output", func(e *linkv1.Event) {
			e.GetThreadOutput().GetToolOutput().Position, e.GetThreadOutput().GetToolOutput().Text = 0, strings.Repeat("o", 16385)
		}},
		{"empty piece", "tool output", func(e *linkv1.Event) { e.GetThreadOutput().GetToolOutput().Text = "" }},
		{"piece of another kind", "tool output", func(e *linkv1.Event) {
			e.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
		}},
		{"session missing ends no agent", "end folder changed", func(e *linkv1.Event) {
			e.GetAgentEnded().Reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING
		}},
		{"long worktree path", "worktree", func(e *linkv1.Event) {
			e.GetAgentStarted().WorktreePath = proto.String(strings.Repeat("w", 8193))
		}},
	}
	for _, test := range broken {
		event := proto.CloneOf(valid[test.base])
		test.change(event)
		if isUnnumberedReport(event) {
			t.Errorf("the broken report %q was accepted", test.name)
		}
	}
}

func TestRevisionFourFilter(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets(sprint5ScreeningValue)
	reports := revisionFourReports(sprint5ID(12))
	for _, name := range []string{"delivered", "worktree", "tool output"} {
		screened, err := filter.screenRunnerReport(reports[name])
		if err != nil || !proto.Equal(screened, reports[name]) {
			t.Fatalf("the safe report %q changed or was refused: %v", name, err)
		}
	}
	piece := proto.CloneOf(reports["tool output"])
	piece.GetThreadOutput().GetToolOutput().Text = "token " + sprint5ScreeningValue
	if _, err := filter.screenRunnerReport(piece); !errors.Is(err, errStaleOutputFilter) {
		t.Fatalf("a piece of output with a secret got %v, want the stale-filter refusal", err)
	}
	tool := proto.CloneOf(reports["tool"])
	tool.GetThreadOutput().GetTool().Preview = "env\nTOKEN=" + sprint5ScreeningValue
	screened, err := filter.screenRunnerReport(tool)
	if err != nil || strings.Contains(screened.GetThreadOutput().GetTool().GetPreview(), sprint5ScreeningValue) ||
		!strings.HasPrefix(screened.GetThreadOutput().GetTool().GetPreview(), "env\nTOKEN=") {
		t.Fatalf("the preview %q was not masked: %v", screened.GetThreadOutput().GetTool().GetPreview(), err)
	}
	started := proto.CloneOf(reports["worktree"])
	started.GetAgentStarted().WorktreePath = proto.String("/fixture/" + sprint5ScreeningValue)
	if screened, err := filter.screenRunnerReport(started); err != nil || screened.GetAgentStarted().WorktreePath != nil {
		t.Fatalf("a worktree path with a secret was not omitted: %v", err)
	}
}

// A Steer reaches the runner like a prompt, and its MessageDelivered is numbered before the
// command's result.
func TestRevisionFourSteerDispatch(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newSprint5Peer(t)
		store := mustCreate(t, f.opts.Folder, StoreOptions{})
		f.configure(t, store)
		cmd := revisionFourSteer()
		delivered := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_MessageDelivered{
			MessageDelivered: &linkv1.MessageDelivered{
				AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: f.run.announcement.id, Item: 5,
				Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED,
			},
		}}
		var admitted *linkv1.Command
		f.run.commands.setRunnerCommands(runnerCommandOptions{
			admit: func(got *linkv1.Command, _ func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
				admitted = proto.CloneOf(got)
				return func(ctx context.Context) (linkv1.CommandOutcome, error) {
					_, err := f.run.appendEvent(ctx, delivered)
					return commandDone, err
				}, nil
			},
		})
		leg := f.approve(t)
		want := store.Next()
		leg.send(t, commandFrame(cmd))
		reply := sprint5ReadResult(t, leg)
		requireCommandResult(t, reply.result, cmd, commandDone, want)
		if !proto.Equal(admitted, cmd) {
			t.Fatal("the runner did not receive the Steer unchanged")
		}
		if len(reply.events) == 0 {
			// The sender may hand off the result before the event it covers.
			reply.events = append(reply.events, eventOnLeg(t, leg))
		}
		if len(reply.events) != 1 || reply.events[0].GetMessageDelivered().GetItem() != 5 || reply.events[0].GetNumber() != want {
			t.Fatalf("events %v, want MessageDelivered numbered %d", reply.events, want)
		}
	})
}
