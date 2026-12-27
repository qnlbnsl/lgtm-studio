package linktest

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// The owner resumes an agent with a message, and a new token replaces the sign-in before the start has
// it. The start fails and says that the sign-in changed. A Resume without a text then opens a new
// conversation, because the sign-in is another one, and the agent reads the owner's message in it.
func TestResumeAfterANewTokenKeepsTheOwnersMessage(t *testing.T) {
	t.Parallel()
	const message = "Read the new report first."
	f := newSignInFixture(t)
	desk := f.addMachine(t, "Desk", false)
	f.setAccepted(t, signInTokenA, signInTokenB)
	account := f.addSignIn(t, "Main", signInTokenA)
	desk.rescan(t)
	desk.waitChoiceWithSignIn(t, true, account)
	lead := desk.createLead(t, desk.addRepository(t), "the first goal", nil)
	f.idle(t, lead, "the lead's first turn")
	f.stop(t, lead)

	starts, release := desk.holdAgentStarts(t)
	if _, err := f.agents.ResumeAgent(t.Context(), keyed(&webv1.ResumeAgentRequest{AgentId: lead, Text: proto.String(message)})); err != nil {
		t.Fatal(err)
	}
	receive(t, starts, "the held start")
	f.replace(t, account, signInTokenB)
	release()
	failed := f.log.wait(t, signInWait, "the start that failed", lead, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_FAILED })
	if reason := failed.GetFailure().GetReason(); reason != webv1.AgentFailureReason_AGENT_FAILURE_REASON_ACCOUNT_CHANGED {
		t.Fatalf("The failed start says %v, want that the sign-in changed.", reason)
	}

	count := desk.startCount()
	waitFor(t, signInWait, "the Resume", func() bool {
		// The check of the new token can still be on its way.
		_, err := f.agents.ResumeAgent(t.Context(), keyed(&webv1.ResumeAgentRequest{AgentId: lead}))
		return err == nil
	})
	f.idle(t, lead, "the turn with the owner's message")
	id, start := desk.latestStart(t, lead, count)
	if start.ResumeSessionId != nil || !strings.HasSuffix(start.GetGoal(), "\n\n"+message) {
		t.Fatalf("The new conversation %q opened with %q.", start.GetResumeSessionId(), start.GetGoal())
	}
	if seen := desk.seen(t, id); seen.TokenSHA256 != signInDigest(signInTokenB) {
		t.Fatal("The new start did not receive the new token.")
	}
	shown := 0
	for _, item := range f.thread(t, lead) {
		if item.GetText() == message && item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
			shown++
			if item.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
				t.Errorf("The thread shows the owner's message as %v, want that it began the turn.", item.GetDelivery())
			}
		}
	}
	if shown != 1 {
		t.Fatalf("The thread shows the owner's message %d times, want once.", shown)
	}
}
