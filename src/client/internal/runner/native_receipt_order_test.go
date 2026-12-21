package runner

import (
	"testing"
	"time"
)

// TestNativeReceiptWaitsForTheReturn checks the order of issue 1993: a prompt hook that names the
// text of a delivery whose Return the keeper is writing waits for the write's result. The hook is
// the keeper's receipt only when the Return was written; otherwise the owner submitted the text, and
// the prompt is the owner's.
func TestNativeReceiptWaitsForTheReturn(t *testing.T) {
	t.Parallel()
	for _, written := range []bool{true, false} {
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		s.exited = make(chan struct{})
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", typing: true,
			prompt: newNativePrompt("Fix the build."), returning: make(chan struct{}), hold: heldDelivery(t, "Fix the build.")}
		s.turn = keeper
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
		}()
		select {
		case <-done:
			t.Fatal("The prompt hook was handled before the keeper knew whether its Return was written.")
		case <-time.After(50 * time.Millisecond):
		}
		s.r.mu.Lock()
		keeper.returned = written
		close(keeper.returning)
		keeper.returning = nil
		s.r.mu.Unlock()
		<-done
		_, prompts, _ := reviewOutcomes(f)
		if keeper.submitted != written || written == (len(prompts) == 1) {
			t.Fatalf("With the Return written %t, the keeper's turn is submitted %t and the owner's prompts are %q.", written, keeper.submitted, prompts)
		}
	}
}
