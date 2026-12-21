package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// interactiveGateRecord mirrors native-gate-<session>.json of the stand-in
// (testdata/stand-in/native_hooks.go).
type interactiveGateRecord struct {
	Decisions []struct {
		Command  string `json:"command"`
		Behavior string `json:"behavior"`
		Message  string `json:"message"`
	} `json:"decisions"`
	Context   []string `json:"context"`
	Continued []string `json:"continued"`
}

// Item X2 of docs/specs/2026-12-04-interactive-parity-design.md, rules 11, 13, 21 and 25. An
// interactive agent's tool calls open requests on the server through the hook of its program, which
// runs the client's own program. The owner allows the first call and keeps a rule for its command;
// the rule answers the second call; the owner denies the third. A message sent to the agent while
// the third request waits arrives during the same turn, through the hook at the end of the turn,
// and the turn continues. The stand-in plays Claude Code's own program and records each decision.
//
// The agent is a lead, which the server starts in the interactive mode when the owner saved that
// mode for Claude Code. The case starts a server, a client and the stand-in, and waits for no limit
// of the product.
func TestInteractiveRequestsAndSteering(t *testing.T) {
	t.Parallel()
	const goal = "ASK make check; ASK make check; ASK git push"
	const message = "Write the release notes too."
	f := newInteractiveFixture(t)
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	interactive := &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
		Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
		InteractiveSupport: webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE,
	}}}
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: interactive})); err != nil {
		t.Fatalf("Saving Interactive for Claude Code on the fixture machine failed: %v.", err)
	}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := requests.SetPermissionSettings(t.Context(), keyed(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
		LeadLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, WorkerLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		RulesAnswer: true,
	}})); err != nil {
		t.Fatalf("The server refused the permission settings (%s).", connect.CodeOf(err))
	}

	lead, _, _ := f.createLead(t, goal)
	makeCheck := stageOneCommand(lead, "make check")
	first := stageOneWaitRequest(t, requests, "the interactive lead's first request", stageOneOpen(makeCheck))
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: first.GetId(),
		Answer:     &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_ALLOW},
		RuleOption: stageOneRuleOption(t, first, func(m *webv1.RuleMatch) bool { return m.GetCommand() == "make check" }),
	}); err != nil {
		t.Fatalf("The server refused the owner's answer with a rule (%s: %v).", connect.CodeOf(err), err)
	}
	stageOneWaitRequest(t, requests, "the rule's answer to the second request", func(request *webv1.Request) bool {
		return request.GetId() != first.GetId() &&
			stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE, makeCheck)(request)
	})

	push := stageOneWaitRequest(t, requests, "the interactive lead's third request", stageOneOpen(stageOneCommand(lead, "git push")))
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: lead, Text: message})); err != nil {
		t.Fatalf("The server refused a message to the working interactive lead: %v.", err)
	}
	// The message waits in the client's keeper before the owner answers, so that it can only arrive
	// through a hook of the running turn.
	time.Sleep(time.Second)
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: push.GetId(),
		Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_DENY},
	}); err != nil {
		t.Fatalf("The server refused the owner's denial (%s: %v).", connect.CodeOf(err), err)
	}

	var record interactiveGateRecord
	deadline := time.Now().Add(fixtureWait(t, 45*time.Second))
	for len(record.Decisions) < 3 || len(record.Continued) < 1 {
		if time.Now().After(deadline) {
			agent := f.log.latest(lead)
			t.Fatalf("The stand-in recorded %+v; the lead is %v with the failure %v.", record, agent.GetState(), agent.GetFailure())
		}
		time.Sleep(100 * time.Millisecond)
		found, _ := filepath.Glob(filepath.Join(f.scripts, "native-gate-*.json"))
		if len(found) == 1 {
			if seen, err := os.ReadFile(found[0]); err == nil {
				_ = json.Unmarshal(seen, &record)
			}
		}
	}
	got := make([]string, 0, len(record.Decisions))
	for _, decision := range record.Decisions {
		got = append(got, decision.Command+" "+decision.Behavior)
	}
	if strings.Join(got, ", ") != "make check allow, make check allow, git push deny" || record.Decisions[2].Message == "" {
		t.Fatalf("The stand-in's program received the decisions %q (%+v), want the owner's allow, the rule's allow and the owner's denial with its reason.",
			got, record.Decisions)
	}
	if len(record.Continued) != 1 || !strings.Contains(record.Continued[0], message) {
		t.Fatalf("The turn continued with %q, want the message %q.", record.Continued, message)
	}

	f.stopAgent(t, lead)
	f.log.wait(t, 30*time.Second, "the interactive lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
}
