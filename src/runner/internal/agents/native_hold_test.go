package agents

import (
	"testing"
	"time"

	"github.com/creack/pty"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// nativeHoldHost serves a program that draws an empty editor once and then reads its input.
func nativeHoldHost(t *testing.T) *terminal.AgentHost {
	t.Helper()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = program.Close() })
	_ = pty.Setsize(program, &pty.Winsize{Cols: 80, Rows: 24})
	host, err := terminal.ServeAgent(terminal.AgentOptions{
		ID: "3f1e2d4c-5b6a-4978-8a1b-2c3d4e5f6a7b", Agent: "agent-1", Records: terminal.RecordsFolder(t.TempDir()),
		Master: master, Folder: t.TempDir(), Rules: screen.ForHarness(claudeHarness),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.End(0) })
	border := "────────────────────────────"
	if _, err := program.Write([]byte("\x1b[2J\x1b[H" + border + "\r\n❯\u00a0\r\n" + border + "\r\n⏵⏵ auto mode on\x1b[2;3H")); err != nil {
		t.Fatal(err)
	}
	go func() {
		// The program's side is read, so the keeper's writes never fill the terminal.
		buffer := make([]byte, 1024)
		for {
			if _, err := program.Read(buffer); err != nil {
				return
			}
		}
	}()
	return host
}

// heldDelivery types a delivery into an idle, empty editor and returns its input hold.
func heldDelivery(t *testing.T, text string) *terminal.InputHold {
	t.Helper()
	host := nativeHoldHost(t)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		typed, hold, err := host.SubmitIfEmpty(func(int) []byte { return newNativePrompt(text).input() },
			func() bool { return true }, func() error { return nil }, time.Minute)
		if typed {
			if err != nil || hold == nil {
				t.Fatalf("The delivery was typed with a hold %v: %v.", hold != nil, err)
			}
			t.Cleanup(func() { hold.Release() })
			return hold
		}
		if time.Now().After(deadline) {
			t.Fatalf("The editor never read as empty: %+v.", host.Screen())
		}
	}
}

// TestNativeHoldEndsAtTheReceipt checks the hold of the section "Delivery receipt": the owner's keys
// stay held while a prompt hook of another text arrives, and the hold ends when the program's prompt
// hook names the delivery's text, at idle and queued behind a turn of the owner. A delivery that no
// hook names ends its hold when the keeper gives it up.
func TestNativeHoldEndsAtTheReceipt(t *testing.T) {
	t.Parallel()
	t.Run("at idle", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build."}
		keeperReturned(t, keeper)
		s.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper)+`,"prompt_id":"p1"`)
		if !keeper.submitted || keeper.hold.Holding() {
			t.Fatalf("The receipt was taken %t, and the hold lasts %t.", keeper.submitted, keeper.hold.Holding())
		}
	})
	t.Run("queued behind a prompt of the owner", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build."}
		keeperReturned(t, keeper)
		s.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner's earlier prompt.","prompt_id":"p1"`)
		if keeper.submitted || !keeper.hold.Holding() || s.queued != keeper {
			t.Fatalf("The owner's prompt ended the hold %t or took the delivery %t.", !keeper.hold.Holding(), keeper.submitted)
		}
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper)+`,"prompt_id":"p1"`)
		if !keeper.submitted || !keeper.fromQueue || keeper.hold.Holding() {
			t.Fatalf("The queued receipt was taken %t, and the hold lasts %t.", keeper.submitted, keeper.hold.Holding())
		}
	})
	t.Run("given up without a receipt", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build."}
		keeperReturned(t, keeper)
		s.turn = keeper
		s.expireReceipt(keeper)
		if s.turn != nil || keeper.hold.Holding() {
			t.Fatalf("The delivery was given up %t, and the hold lasts %t.", s.turn == nil, keeper.hold.Holding())
		}
	})
}

func TestNativeShellTranscriptOpensOnlyAnOwnerTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	// Give the attempted delivery the exact shell text to exercise the receipt source
	// independently of the program's rules for a leading exclamation mark.
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "!printf example", returned: true, dispatched: true}
	keeper.prompt = nativePrompt{text: keeper.text}
	keeper.hold = heldDelivery(t, keeper.text)
	f.turn = keeper
	f.append(t, `{"type":"user","promptId":"shell","rowSource":"local","message":{"content":"<bash-input>printf example</bash-input>"}}
{"type":"user","promptId":"shell","rowSource":"local","message":{"content":"<bash-stdout>example</bash-stdout>"}}`)
	f.pollTranscript()
	turn := f.currentTranscriptTurn()
	if keeper.submitted || turn == nil || !turn.owned() || turn.text != keeper.text || !keeper.hold.Holding() {
		t.Fatalf("The shell transcript submitted the delivery or failed to open its owner turn: %+v.", turn)
	}
}

func TestNativeMatchingHookAfterHoldEndsIsTheOwners(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", dispatched: true}
	keeperReturned(t, keeper)
	f.turn = keeper
	keeper.hold.Release()
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper)+`,"prompt_id":"p1"`)
	f.expireReceipt(keeper)
	turn := f.currentTranscriptTurn()
	got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
	if keeper.submitted || turn == nil || !turn.owned() || got[4] != 1 {
		t.Fatalf("The late hook submitted the delivery or failed to leave it withheld once: %+v, %v.", turn, got)
	}
}

func TestNativeUnconfirmedCancelledPasteIsWithheld(t *testing.T) {
	// Serial. This case changes the shared nativeReturnReceiptLimit setting.
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	s.host = nativeHoldHost(t)
	for deadline := time.Now().Add(3 * time.Second); !s.host.EmptyInput(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("The editor did not settle: %+v.", s.host.Screen())
		}
	}
	previous := nativeReturnReceiptLimit
	nativeReturnReceiptLimit = 150 * time.Millisecond
	t.Cleanup(func() { nativeReturnReceiptLimit = previous })

	typed := &nativeTurn{t: newRunnerTurn(4), text: "Cancel this draft."}
	s.turn = typed
	canStart := func() bool {
		if typed.typing {
			// Model the cancellation after paste and before the keeper decides its Return.
			typed.cancelled = true
		}
		return true
	}
	outcome, err := s.r.deliverNative(t.Context(), s.l, s, typed, 0, canStart)
	got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
	if err != nil || outcome != actionExpired || got[4] != 1 {
		t.Fatalf("The unconfirmed cancelled paste returned %v, %v, with withheld reports %v.", outcome, err, got)
	}
}
