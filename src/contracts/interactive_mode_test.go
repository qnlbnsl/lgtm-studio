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
	terminal := "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, message := range []proto.Message{
		&lgtmv1.Agent{Id: "agent", RunMode: lgtmv1.RunMode_RUN_MODE_INTERACTIVE,
			Control: lgtmv1.AgentControl_AGENT_CONTROL_GIVE_BACK_FAILED, ControlRevision: 9007199254740993},
		&lgtmv1.HarnessChoice{Id: "pair", Harness: "claude",
			InteractiveSupport: lgtmv1.InteractiveSupport_INTERACTIVE_SUPPORT_MACHINE_UNSUPPORTED},
		&lgtmv1.HarnessDefault{Harness: "codex", RunMode: lgtmv1.RunMode_RUN_MODE_ACP,
			InteractiveSupport: lgtmv1.InteractiveSupport_INTERACTIVE_SUPPORT_HARNESS_UNPROVEN},
		&lgtmv1.Terminal{Id: terminal, AgentId: proto.String("agent")},
		&lgtmv1.TakeOverAgentRequest{AgentId: "agent", ControlRevision: 4},
		&lgtmv1.TakeOverAgentResponse{ControlRevision: 5},
		&lgtmv1.GiveBackAgentRequest{AgentId: "agent", ControlRevision: 5, RunMode: lgtmv1.RunMode_RUN_MODE_INTERACTIVE},
		&lgtmv1.GiveBackAgentResponse{ControlRevision: 6},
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
// as ACP held by the agent, a terminal as the owner's, and a start as ACP without a fence.
func TestInteractiveModeKeepsStoredMeanings(t *testing.T) {
	agent := decodeAs(t, &lgtmv1.Agent{Id: "agent", Harness: "claude", State: lgtmv1.AgentState_AGENT_STATE_IDLE}, &lgtmv1.Agent{})
	if agent.GetRunMode() != lgtmv1.RunMode_RUN_MODE_UNSPECIFIED || agent.GetControl() != lgtmv1.AgentControl_AGENT_CONTROL_UNSPECIFIED ||
		agent.GetControlRevision() != 0 {
		t.Errorf("an earlier agent decodes as %v, %v, %d", agent.GetRunMode(), agent.GetControl(), agent.GetControlRevision())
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

// TestInteractiveModeWrittenRules holds the rules that the server, the client and the website
// build on: keyed calls with a revision, held messages, one writer, and the read-only terminal.
func TestInteractiveModeWrittenRules(t *testing.T) {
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
		{"the actions include the two calls", agents, "TakeOverAgent and GiveBackAgent."},
		{"a take-over requires a request key", agents, "TakeOverAgent requires Lgtm-Request-Key."},
		{"a give-back requires a request key", agents, "GiveBackAgent requires Lgtm-Request-Key."},
		{"a stale revision is refused", agents, `"The agent changed."`},
		{"an unsupported machine is refused with a reason", agents, `"Interactive is not available on this machine."`},
		{"messages wait while the owner holds the agent", agents, "AGENT_CONTROL_AGENT waits, under the same limit of eight"},
		{"the give-back waits for the program to be idle", agents, "waits until the keeper reports the program idle"},
		{"the give-back resumes idle without a turn", agents, "idle and without a turn"},
		{"one writer holds a session", agents, "Exactly one writer holds a session at a time"},
		{"a failed handoff keeps the session and fence", agents, "A failed handoff keeps the revision and the session."},
		{"the terminal names the agent, set by the server", terminals, "Set only by the server."},
		{"the agent's terminal is read-only while the agent holds it", terminals, `"The agent holds this terminal."`},
		{"an unproven harness is refused in settings", settings, `"Interactive is not available for this harness."`},
		{"a start fences earlier writers", link, "closes the writer of an earlier start of the same agent before the new writer opens the session"},
	} {
		if !strings.Contains(rule.text, rule.want) {
			t.Errorf("the contract does not say that %s: missing %q", rule.name, rule.want)
		}
	}
}
