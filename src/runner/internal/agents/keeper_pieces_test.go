package agents

import (
	"context"
	"math"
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
	// No keeper answers here, so every secret counts as confirmed.
	f.link.held = math.MaxUint64
	emit := func(_ context.Context, event *linkv1.Event) (uint64, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		text := event.GetThreadOutput().GetText().GetText() + event.GetThreadOutput().GetToolOutput().GetText()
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

// TestKeeperOpenEnds covers issues 1876 and 2575: an answer that only ends like a new secret begins leaves unchanged,
// and no part of a new secret leaves, however its text is cut. An open end waits without a confirmation.
func TestKeeperOpenEnds(t *testing.T) {
	t.Parallel()
	secret := "tok3nQ" + strings.Repeat("x7Ab", 8)
	accented := "it" + "é" + strings.Repeat("y8Bc", 8)
	turnEnd := func() *keeperv1.Report {
		return keeperReport(0, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: "agent-split"}}})
	}
	observed := func() *keeperv1.Report {
		return keeperReport(0, &linkv1.Event{Report: &linkv1.Event_ContextObserved{ContextObserved: &linkv1.ContextObserved{AgentId: "agent-split"}}})
	}
	asked := func() *keeperv1.Report {
		return keeperReport(0, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: &linkv1.RequestAsked{AgentId: "agent-split"}}})
	}
	tool := func(text string, position int) *keeperv1.Report {
		report := keeperTextPiece("", 0)
		report.GetThreadOutput().Part = &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{Text: text, Position: uint32(position)}}
		return report
	}
	toolEnd := func() *keeperv1.Report {
		report := keeperTextPiece("", 0)
		report.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{Status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED}}
		return report
	}
	// text cuts one answer into pieces, and each piece names the given frame of secrets.
	text := func(frames []uint64, pieces ...string) (reports []*keeperv1.Report) {
		position := 0
		for i, piece := range pieces {
			report := keeperTextPiece(piece, uint32(position))
			report.SecretFrames = frames[min(i, len(frames)-1)]
			reports = append(reports, report)
			position += len(piece)
		}
		return reports
	}
	old, renewed := []uint64{0}, []uint64{0, 1}
	full := strings.Repeat("a", maxOutputPiece)
	inNewItem := func(report *keeperv1.Report) *keeperv1.Report {
		report.GetThreadOutput().ItemId = "the-next-item"
		return report
	}
	for _, test := range []struct {
		name    string
		reports []*keeperv1.Report
		waits   int
		want    string
	}{
		{"an answer that ends", append(text(old, "the answer after it"), turnEnd()), 1, "the answer after it"},
		{"an answer that goes on", text(old, "the answer after it", " goes on"), 1, "the answer after it goes on"},
		{"an answer before another item", append(text(old, "the answer after it"), inNewItem(keeperTextPiece("Next.", 0))), 1, "the answer after itNext."},
		{"a tool that ends", []*keeperv1.Report{tool("it", 0), toolEnd()}, 1, "it"},
		{"two pieces", text(old, "a "+secret[:3], secret[3:]+" end"), 1, "a " + sameLengthMark(38) + " end"},
		{"three pieces", text(old, "a "+secret[:3], secret[3:37], secret[37:]+" end"), 2, "a " + sameLengthMark(38) + " end"},
		{"three pieces with a new list after the first", text(renewed, "a "+secret[:3], secret[3:37], secret[37:]+" end"), 2, "a " + sameLengthMark(38) + " end"},
		{"one byte at a time", text(old, strings.Split("a "+secret+" end", "")...), 37, "a " + sameLengthMark(38) + " end"},
		{"a tool's three pieces", []*keeperv1.Report{tool(secret[:3], 0), tool(secret[3:37], 3), tool(secret[37:]+" end", 37)}, 2, sameLengthMark(38) + " end"},
		{"an observation between the pieces", []*keeperv1.Report{text(old, secret[:3])[0], observed(), text(old, secret[:3], secret[3:]+" end")[1]}, 2, sameLengthMark(38) + " end"},
		{"a full item between the pieces", []*keeperv1.Report{keeperTextPiece(full, 0), keeperTextPiece(full[:maxOutputPiece-3]+secret[:3], maxOutputPiece),
			inNewItem(keeperTextPiece(secret[3:]+" end", 0))}, 1, full + full[:maxOutputPiece-3] + sameLengthMark(38) + " end"},
		{"an accented letter that does not fit in the item", []*keeperv1.Report{keeperTextPiece(full, 0), keeperTextPiece(full[:maxOutputPiece-3]+accented[:2], maxOutputPiece),
			inNewItem(keeperTextPiece(accented[2:]+" end", 0))}, 1, full + full[:maxOutputPiece-3] + sameLengthMark(len(accented)) + " end"},
		{"a new item before the old one is full", []*keeperv1.Report{keeperTextPiece(full, 0), keeperTextPiece(full[:maxOutputPiece-3]+"it", maxOutputPiece),
			inNewItem(keeperTextPiece("Next.", 0))}, 1, full + full[:maxOutputPiece-3] + "itNext."},
		{"a request behind an open end", append(text(old, "a "+secret[:20]), asked()), 1, "a " + sameLengthMark(20)},
		{"a turn that ends inside", append(text(old, "a "+secret[:20]), turnEnd()), 1, "a " + sameLengthMark(20)},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newKeeperPiecesFixture(t, secret, accented)
			f.link.frames = [][]string{{secret, accented}}
			waited := 0
			for i, report := range test.reports {
				f.take(t, uint64(i+1), report)
				if len(f.link.waiting) > 0 {
					waited++
					if first := f.link.waiting[0].report.GetSequence(); f.link.taken >= first {
						t.Fatalf("report %d waits, and the keeper heard that reports through %d were taken", first, f.link.taken)
					}
				}
			}
			if waited != test.waits || len(f.link.waiting) != 0 || f.link.taken != uint64(len(test.reports)) {
				t.Errorf("%d steps waited, %d reports still wait and %d were taken; want %d, 0 and %d", waited, len(f.link.waiting), f.link.taken, test.waits, len(test.reports))
			}
			if got := strings.Join(f.numbered, ""); got != test.want {
				t.Errorf("the text became %q, want %q", got[max(0, len(got)-80):], test.want[max(0, len(test.want)-80):])
			}
		})
	}
}

// TestKeeperSecretLearnedInsideAText covers a secret that the filter learns after its first bytes left.
func TestKeeperSecretLearnedInsideAText(t *testing.T) {
	t.Parallel()
	secret := "tok3nQ" + strings.Repeat("x7Ab", 8)
	f := newKeeperPiecesFixture(t)
	f.take(t, 1, keeperTextPiece("a "+secret[:3], 0))
	f.r.opts.Secrets = func() []string { return []string{secret} }
	f.take(t, 2, keeperTextPiece(secret[3:37], 5))
	if len(f.link.waiting) != 1 {
		t.Fatalf("%d reports wait, want the middle of the secret", len(f.link.waiting))
	}
	f.take(t, 3, keeperTextPiece(secret[37:]+" end", 39))
	if got, want := strings.Join(f.numbered, ""), "a tok"+sameLengthMark(38)[3:]+" end"; got != want {
		t.Errorf("the text became %q, want %q", got, want)
	}
}

// TestKeeperWaitingReportsLeaveMasked covers an end that no later report can settle.
func TestKeeperWaitingReportsLeaveMasked(t *testing.T) {
	t.Parallel()
	secret := "tok3nQ" + strings.Repeat("x7Ab", 8)
	f := newKeeperPiecesFixture(t, secret)
	f.take(t, 1, keeperTextPiece("a "+secret[:3], 0))
	if !f.r.takeWaiting(f.l, f.link) || f.link.taken != 1 {
		t.Fatal("the waiting report was not taken")
	}
	if got := strings.Join(f.numbered, ""); got != "a ***" {
		t.Errorf("the text became %q, want the open end masked", got)
	}
}

// TestKeeperEveryCutHidesANewSecret cuts a new secret at every place, for texts and for the output of tools.
func TestKeeperEveryCutHidesANewSecret(t *testing.T) {
	t.Parallel()
	for _, size := range []int{31, 32, 38} {
		secret := "TOK3NQ" + strings.Repeat("X", size-6)
		for _, tool := range []bool{false, true} {
			for _, later := range []uint64{0, 1} {
				for first := 1; first < size; first++ {
					for second := first + 1; second <= size; second++ {
						link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
						link.frames = [][]string{{secret}}
						var shown string
						position := 0
						for i, end := range []int{first, second, size + 1} {
							text := (secret + ".")[position:end]
							report := keeperTextPiece(text, uint32(position))
							if tool {
								report.GetThreadOutput().Part = &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{Text: text, Position: uint32(position)}}
							}
							if i > 0 {
								report.SecretFrames = later
							}
							position = end
							for _, ready := range link.screen(report, []string{secret}) {
								shown += *waitingReport(ready).text
							}
						}
						if want := sameLengthMark(size) + "."; shown != want {
							t.Fatalf("size %d, tool %t, later frame %d, cuts %d and %d: got %q, want %q", size, tool, later, first, second, shown, want)
						}
					}
				}
			}
		}
	}
}
