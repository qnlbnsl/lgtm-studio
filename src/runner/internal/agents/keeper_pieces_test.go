package agents

import (
	"context"
	"strings"
	"sync"
	"testing"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperPiecesFixture numbers a keeper's text pieces as the link would. The link's final check
// screens each piece alone, as it does.
type keeperPiecesFixture struct {
	r    *Runner
	l    *lead
	link *keeperLink

	mu       sync.Mutex
	numbered []string
}

func newKeeperPiecesFixture(t *testing.T, secrets ...string) *keeperPiecesFixture {
	f := &keeperPiecesFixture{}
	f.link = newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{AgentId: "agent-split", StartId: "start-split"}, 0)
	f.l = newLead("agent-split", "start-split", "run-runner")
	f.l.keeper, f.l.kept = f.link, true
	emit := func(_ context.Context, event *linkv1.Event) (uint64, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		text := event.GetThreadOutput().GetText().GetText()
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				return 0, ErrStaleOutputScreening
			}
		}
		f.numbered = append(f.numbered, text)
		return uint64(len(f.numbered)), nil
	}
	f.r = &Runner{
		ctx: t.Context(), dir: t.TempDir(), leads: map[string]*lead{f.l.id: f.l},
		opts: Options{Keepers: true, Emit: emit, Secrets: func() []string { return secrets }},
	}
	return f
}

// take numbers one text piece of the keeper.
func (f *keeperPiecesFixture) take(t *testing.T, sequence uint64, report *keeperv1.Report) {
	t.Helper()
	report.Sequence = sequence
	if !f.r.takeReport(f.l, f.link, report) || f.l.endReason != 0 {
		t.Fatalf("the agent ended with the reason %s", f.l.endReason)
	}
}

func keeperTextPiece(text string, position uint32) *keeperv1.Report {
	return keeperReport(0, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: "agent-split", StartId: "start-split", RunId: "run-keeper", Turn: 1, ItemId: "item-split",
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: text, Position: position}},
	}}})
}

// Issue 1876: the keeper screened two pieces without a value that the link's filter has learned,
// and its sender cut the text inside the value. No part of the value reaches the link, the pieces
// keep their byte counts, and the keeper gets the value at once.
func TestKeeperPiecesSplitAValueTheKeeperLacked(t *testing.T) {
	t.Parallel()
	const fresh = "fresh-sign-in-value-7d0e5c91b2"
	f := newKeeperPiecesFixture(t, fresh)
	first, second := "the agent printed "+fresh[:9], fresh[9:]+" and went on"
	f.take(t, 1, keeperTextPiece(first, 0))
	f.take(t, 2, keeperTextPiece(second, uint32(len(first))))

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.numbered) != 2 || len(f.numbered[0]) != len(first) || len(f.numbered[1]) != len(second) {
		t.Fatalf("the pieces were numbered as %q, want two pieces of %d and %d bytes", f.numbered, len(first), len(second))
	}
	joined := f.numbered[0] + f.numbered[1]
	for i := 0; i+4 <= len(fresh); i++ {
		if strings.Contains(joined, fresh[i:i+4]) {
			t.Fatalf("the pieces %q hold %q, a part of the value", f.numbered, fresh[i:i+4])
		}
	}
	if !strings.HasPrefix(joined, "the agent printed ") || !strings.HasSuffix(joined, " and went on") {
		t.Errorf("the pieces %q lost the text around the value", f.numbered)
	}
	if !keeperQueueHolds(f.link, fresh) {
		t.Error("the keeper did not get the value that it lacked")
	}
}

// Issue 1876: a piece that the keeper screened with the value keeps an end that only looks like the
// value's start, so text around values is not masked by mistake.
func TestKeeperPiecesKeepTextTheKeeperScreened(t *testing.T) {
	t.Parallel()
	const known = "known-sign-in-value-0b5e2f"
	f := newKeeperPiecesFixture(t, known)
	f.link.frames = [][]string{{known}}
	first, second := "a word that ends in known-", "words, and goes on"
	for i, text := range []string{first, second} {
		report := keeperTextPiece(text, uint32(i*len(first)))
		report.SecretFrames = 1
		f.take(t, uint64(i+1), report)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.numbered) != 2 || f.numbered[0] != first || f.numbered[1] != second {
		t.Fatalf("the pieces were numbered as %q, want them unchanged", f.numbered)
	}
	if keeperQueueHolds(f.link, known) {
		t.Error("the runner gave the keeper a value that it had")
	}
}

// Issue 1876: a keeper names the frames of the attached client that screened a piece. A frame that
// arrives after the screening is not named, even when the piece is numbered after it, and a runner
// that attaches later gets the frames of its own numbering.
func TestKeeperNamesTheFramesThatScreened(t *testing.T) {
	t.Parallel()
	var f keeperFilter
	f.handoff([]string{"handoff-value"})
	if continued := f.attach([][]byte{[]byte("attach-value")}, true); !continued {
		t.Fatal("the first Attach of the starting runner did not continue its handoff")
	}
	stream := f.outputFilter().NewText()
	stream.Push([]byte("text screened before frame 3"))
	stream.Flush()
	f.addFrame(true, 3, [][]byte{[]byte("frame-three-value")})
	length := f.takeLength()
	if got := f.framesHeld(length); got != 2 {
		t.Fatalf("a piece screened before frame 3 names frame %d, want 2", got)
	}
	stream = f.outputFilter().NewText()
	stream.Push([]byte("text screened after frame 3"))
	if got := f.framesHeld(f.takeLength()); got != 3 {
		t.Fatalf("a piece screened after frame 3 names frame %d, want 3", got)
	}
	f.addFrame(false, 4, [][]byte{[]byte("value-of-a-runner-that-left")})
	stream.Push([]byte("more text"))
	if got := f.framesHeld(f.takeLength()); got != 3 {
		t.Fatalf("a frame of a runner that left counted: the piece names frame %d, want 3", got)
	}

	// A runner that attaches later numbers its frames from its Attach. The pieces that the keeper
	// kept name the frames of its numbering that their screening held.
	if continued := f.attach([][]byte{[]byte("attach-value"), []byte("handoff-value")}, true); continued {
		t.Fatal("a second Attach continued the handoff")
	}
	if got := f.framesHeld(length); got != 1 {
		t.Fatalf("a kept piece whose screening held the new runner's Attach names frame %d, want 1", got)
	}
	f.attach([][]byte{[]byte("a-value-new-to-the-keeper")}, false)
	if got := f.framesHeld(length); got != 0 {
		t.Fatalf("a kept piece screened without the new runner's Attach names frame %d, want 0", got)
	}
}

// keeperQueueHolds reports whether a frame waiting for the keeper gives it the value.
func keeperQueueHolds(link *keeperLink, value string) bool {
	link.conn.mu.Lock()
	defer link.conn.mu.Unlock()
	for _, frame := range link.conn.queue {
		for _, secret := range frame.GetFilterSecrets().GetSecrets() {
			if string(secret) == value {
				return true
			}
		}
	}
	return false
}

// TestKeeperPieceKeepsAnOrdinaryEnd covers issue 2575: a new connection token that begins with the last letter of an
// answer replaced that letter with a star.
func TestKeeperPieceKeepsAnOrdinaryEnd(t *testing.T) {
	long, short := "tok3nQ"+strings.Repeat("x7", 16), "tiny-secret"
	for _, test := range []struct {
		name, secret string
		pieces, want []string
	}{
		{"one letter of a long secret", long, []string{"the answer after it"}, []string{"the answer after it"}},
		{"three letters of a long secret", long, []string{"it is tok"}, []string{"it is tok"}},
		{"four letters of a long secret", long, []string{"it is tok3"}, []string{"it is ****"}},
		{"a long secret cut after one letter", long, []string{"it is t", long[1:] + " end"}, []string{"it is t", sameLengthMark(len(long)-1) + " end"}},
		{"a long secret cut after three letters", long, []string{"it is tok", long[3:] + " end"}, []string{"it is tok", sameLengthMark(len(long)-3) + " end"}},
		{"one letter of a short secret", short, []string{"the answer after it"}, []string{"the answer after i*"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			link, position := &keeperLink{}, 0
			for i, piece := range test.pieces {
				event := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
					ItemId: "answer", Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: piece, Position: uint32(position)}},
				}}}
				link.guardPiece(event, []string{test.secret}, []string{test.secret})
				if got := event.GetThreadOutput().GetText().GetText(); got != test.want[i] {
					t.Errorf("piece %d became %q, want %q", i, got, test.want[i])
				}
				position += len(piece)
			}
		})
	}
}
