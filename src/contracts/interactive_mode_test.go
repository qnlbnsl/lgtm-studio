package contracts_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// The contract of the interactive run mode, item K2 of docs/specs/2026-12-04-final-gaps-design.md.

func TestInteractiveModeRoundTrips(t *testing.T) {
	t.Parallel()
	terminal := "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, message := range []proto.Message{
		&lgtmv1.Agent{Id: "agent", RunMode: lgtmv1.RunMode_RUN_MODE_INTERACTIVE,
			RunModeChange: lgtmv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_FAILED, RunModeChangeCause: proto.String("The program did not become idle.")},
		&lgtmv1.HarnessChoice{Id: "pair", Harness: "claude",
			InteractiveSupport: lgtmv1.InteractiveSupport_INTERACTIVE_SUPPORT_MACHINE_UNSUPPORTED},
		&lgtmv1.HarnessDefault{Harness: "codex", RunMode: lgtmv1.RunMode_RUN_MODE_ACP,
			InteractiveSupport: lgtmv1.InteractiveSupport_INTERACTIVE_SUPPORT_HARNESS_UNPROVEN},
		&lgtmv1.Terminal{Id: terminal, AgentId: proto.String("agent")},
		&lgtmv1.ChangeAgentRunModeRequest{AgentId: "agent", RunMode: lgtmv1.RunMode_RUN_MODE_ACP},
		&lgtmv1.ChangeAgentRunModeResponse{},
		&lgtmv1.CreateProjectRequest{RunnerId: "machine", Goal: "goal", Harness: "claude", RunMode: lgtmv1.RunMode_RUN_MODE_INTERACTIVE.Enum()},
		&linkv1.StopAgent{AgentId: "agent", StartId: "start", KeepCheckout: true},
		&linkv1.Command{Id: "command", Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{AgentId: "agent", StartId: "start"}}},
		&linkv1.Event{Number: 4, Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
			AgentId: "agent", StartId: "start", RunId: "run", WriterFence: 6, Outcome: linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE,
		}}},
		&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "claude", Version: proto.String("2.1.331"), Interactive: true}}},
		&linkv1.StartAgent{AgentId: "agent", Harness: "claude", RunMode: linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE,
			TerminalId: proto.String(terminal), WriterFence: 6, ResumeSessionId: proto.String("session")},
		&linkv1.Event{Number: 3, Report: &linkv1.Event_AgentTerminal{AgentTerminal: &linkv1.AgentTerminalReport{
			AgentId: "agent", StartId: "start", RunId: "run", TerminalId: terminal, WriterFence: 6,
			State: linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE,
		}}},
	} {
		wireRoundTrip(t, message.ProtoReflect())
	}
}

// TestInteractiveModeKeepsStoredMeanings decodes records written before the slice: an agent reads
// as ACP with no change of run mode, a terminal as the owner's, a start as ACP without a fence, and
// a stop as one that may remove the checkout.
func TestInteractiveModeKeepsStoredMeanings(t *testing.T) {
	t.Parallel()
	agent := decodeAs(t, &lgtmv1.Agent{Id: "agent", Harness: "claude", State: lgtmv1.AgentState_AGENT_STATE_IDLE}, &lgtmv1.Agent{})
	if agent.GetRunMode() != lgtmv1.RunMode_RUN_MODE_UNSPECIFIED || agent.GetRunModeChange() != lgtmv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED ||
		agent.RunModeChangeCause != nil {
		t.Errorf("an earlier agent decodes as %v, %v, %v", agent.GetRunMode(), agent.GetRunModeChange(), agent.RunModeChangeCause)
	}
	stop := decodeAs(t, &linkv1.StopAgent{AgentId: "agent", StartId: "start"}, &linkv1.StopAgent{})
	if stop.GetKeepCheckout() {
		t.Error("an earlier stop keeps the checkout")
	}
	terminal := decodeAs(t, &lgtmv1.Terminal{Id: "terminal", Name: "Builder 1"}, &lgtmv1.Terminal{})
	if terminal.AgentId != nil {
		t.Error("an earlier terminal names an agent")
	}
	start := decodeAs(t, &linkv1.StartAgent{AgentId: "agent", Harness: "claude"}, &linkv1.StartAgent{})
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_UNSPECIFIED || start.TerminalId != nil || start.GetWriterFence() != 0 {
		t.Errorf("an earlier start decodes as %v, %v, %d", start.GetRunMode(), start.TerminalId, start.GetWriterFence())
	}
}

var commentMarks = regexp.MustCompile(`\n\s*//`)

func decodeAs[T proto.Message](t *testing.T, earlier proto.Message, into T) T {
	t.Helper()
	raw, err := proto.Marshal(earlier)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
	return into
}

// TestInteractiveModeWrittenRules holds the rules that the server, the runner and the website
// build on: one keyed call changes the run mode, nothing is held for a holder, a change keeps the
// checkout, and the keeper closes the program only when it is idle.
func TestInteractiveModeWrittenRules(t *testing.T) {
	t.Parallel()
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// Comments wrap across lines, so the markers at the line starts are removed first.
		return spaces.ReplaceAllString(commentMarks.ReplaceAllString(string(raw), " "), " ")
	}
	agents := read("proto/lgtm/v1/agents.proto")
	terminals := read("proto/lgtm/v1/terminals.proto")
	settings := read("proto/lgtm/v1/harness_settings.proto")
	link := read("proto/lgtm/link/v1/agents.proto")
	for _, rule := range []struct{ name, text, want string }{
		{"the actions include the one call", agents, "ChangeAgentRunMode."},
		{"a change requires a request key", agents, "ChangeAgentRunMode requires Lgtm-Request-Key."},
		{"a change to the other mode during a change is refused", agents, `"The agent's run mode is changing."`},
		{"an unsupported machine is refused with a reason", agents, `"Interactive is not available on this machine."`},
		{"messages reach an interactive agent as an ACP agent", agents, "a message reaches an interactive agent as it reaches an ACP agent"},
		{"the keeper waits for the program to be idle", agents, "waits until the program is idle, closes it"},
		{"the change to ACP resumes idle without a turn", agents, "idle and without a turn"},
		{"a change keeps the checkout", agents, "Neither change removes the checkout."},
		{"a failed change keeps the earlier mode when it can run", agents, "leaves the agent in its earlier mode when that mode can run again"},
		{"nobody holds the conversation", agents, "nobody holds its conversation"},
		{"a lead's mode comes with its request", read("proto/lgtm/v1/projects.proto"), "Absent for the saved run mode of the harness."},
		{"a stop of a change keeps the checkout", link, "The release then keeps the checkout as it is"},
		{"the keeper refuses keys before it waits", link, "the keeper refuses every further key of a page"},
		{"the terminal names the agent, set by the server", terminals, "Set only by the server."},
		{"nobody holds the agent's terminal", terminals, "Nobody else holds an agent's terminal"},
		{"the terminal of a stopped agent refuses keys", terminals, `"The agent's terminal no longer takes keys."`},
		{"an unproven harness is refused in settings", settings, `"Interactive is not available for this harness."`},
		{"a start fences earlier writers", link, "closes the writer of an earlier start of the same agent before the new writer opens the session"},
	} {
		if !strings.Contains(rule.text, rule.want) {
			t.Errorf("the contract does not say that %s: missing %q", rule.name, rule.want)
		}
	}
}
