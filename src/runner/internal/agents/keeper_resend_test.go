package agents

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestKeeperResendHidesTheRestOfASecret stops a runner after each report that it took of a split secret,
// with each number of pieces written before the next runner attaches. The next runner may not know the
// secret. No byte of it leaves either runner.
func TestKeeperResendHidesTheRestOfASecret(t *testing.T) {
	t.Parallel()
	secret := "TOK3NQ" + strings.Repeat("X", 32)
	accented := "TOKé" + strings.Repeat("X", 32)
	fill := strings.Repeat("a", maxOutputPiece)
	piece := func(item, text string, position int, tool bool) *linkv1.Event {
		output := &linkv1.ThreadOutput{AgentId: "agent-kept", StartId: "start-kept", ItemId: item, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT}
		output.Part = &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: text, Position: uint32(position)}}
		if tool {
			output.Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT
			output.Part = &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{Text: text, Position: uint32(position)}}
		}
		return &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: output}}
	}
	cut := func(tool bool, pieces ...string) (events []*linkv1.Event) {
		position := 0
		for _, text := range pieces {
			events = append(events, piece("one", text, position, tool))
			position += len(text)
		}
		return events
	}
	asked := &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: &linkv1.RequestAsked{AgentId: "agent-kept", Request: 1}}}
	three := cut(false, "a "+secret[:3], secret[3:37], secret[37:]+" end")
	for _, test := range []struct {
		name   string
		secret string
		events []*linkv1.Event
		want   string
	}{
		{"three pieces", secret, three, "a " + sameLengthMark(38) + " end"},
		{"a tool", secret, cut(true, "a "+secret[:3], secret[3:37], secret[37:]+" end"), "a " + sameLengthMark(38) + " end"},
		{"five pieces", secret, cut(false, "a "+secret[:3], secret[3:10], secret[10:30], secret[30:37], secret[37:]+" end"), "a " + sameLengthMark(38) + " end"},
		{"a request inside", secret, []*linkv1.Event{three[0], asked, three[1], three[2]}, ""},
		{"a full item", accented, []*linkv1.Event{piece("one", fill, 0, false), piece("one", fill[:maxOutputPiece-4]+accented[:3], maxOutputPiece, false),
			piece("two", accented[3:20], 0, false), piece("two", accented[20:]+" end", 17, false)}, fill + fill[:maxOutputPiece-4] + sameLengthMark(len(accented)) + " end"},
		{"an ordinary end", secret, cut(false, "a T", "able", " end"), "a Table end"},
	} {
		for _, known := range []bool{true, false} {
			for before := 1; before <= len(test.events); before++ {
				for taken := 0; taken <= before; taken++ {
					t.Run(fmt.Sprintf("%s/known %t/%d written/%d taken", test.name, known, before, taken), func(t *testing.T) {
						t.Parallel()
						k := inProcessKeeper()
						// The first runner learned the secret after the keeper wrote the pieces.
						first := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
						var left []*keeperv1.Report
						for _, event := range test.events[:before] {
							if _, err := k.emit(t.Context(), event); err != nil {
								t.Fatal(err)
							}
						}
						for _, report := range k.screenLocked(k.reports...) {
							left = append(left, first.screen(report, []string{test.secret})...)
						}
						if taken > len(left) {
							t.Skip("the first runner still held that report")
						}
						k.mu.Lock()
						k.filter.addFrame(true, 1, [][]byte{[]byte(test.secret)})
						k.mu.Unlock()

						var secrets []string
						if known {
							secrets = []string{test.secret}
						}

						runner, keeperSide := net.Pipe()
						t.Cleanup(func() { _ = runner.Close() })
						go k.serve(keeperSide)
						if err := writeKeeperFrame(runner, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: &keeperv1.Attach{
							ProtocolVersion: keeperProtocolVersion, Secret: k.secret, ReportsTaken: uint64(taken),
							Secrets: &keeperv1.FilterSecrets{Frame: 1, Secrets: stringBytes(secrets)},
						}}}); err != nil {
							t.Fatal(err)
						}
						if frame, err := readFrameWithin(t, runner, 5*time.Second); err != nil || frame.GetAttached() == nil {
							t.Fatalf("the keeper did not answer the attach: %v", err)
						}
						second := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, uint64(taken))
						second.frames = [][]string{secrets}
						shown := ""
						for _, report := range left[:taken] {
							shown += report.GetThreadOutput().GetText().GetText() + report.GetThreadOutput().GetToolOutput().GetText()
						}
						take := func(sequence int) {
							frame, err := readFrameWithin(t, runner, 5*time.Second)
							if err != nil || frame.GetReport().GetSequence() != uint64(sequence) {
								t.Fatalf("report %d did not arrive: %v", sequence, err)
							}
							for _, report := range second.screen(frame.GetReport(), secrets) {
								shown += report.GetThreadOutput().GetText().GetText() + report.GetThreadOutput().GetToolOutput().GetText()
							}
						}
						for sequence := taken + 1; sequence <= before; sequence++ {
							take(sequence)
						}
						for i, event := range test.events[before:] {
							if _, err := k.emit(t.Context(), event); err != nil {
								t.Fatal(err)
							}
							take(before + i + 1)
						}
						if test.want != "" && len(shown) != len(test.want) || strings.ContainsAny(shown, "OKNQX3é") || !strings.HasSuffix(shown, " end") {
							t.Errorf("the text became %q", shown[max(0, len(shown)-80):])
						}
						if test.name == "an ordinary end" && known && shown != test.want {
							t.Errorf("the text became %q, want %q", shown, test.want)
						}
					})
				}
			}
		}
	}
}

// keeperSocketFixture is a runner whose link reads frames from a socket.
func keeperSocketFixture(t *testing.T, secret string) (*keeperPiecesFixture, net.Conn) {
	f := newKeeperPiecesFixture(t, secret)
	runner, keeperSide := net.Pipe()
	t.Cleanup(func() { _ = runner.Close(); _ = keeperSide.Close() })
	f.link.conn, f.link.held = newKeeperConn(runner), 0
	go f.link.conn.write()
	return f, keeperSide
}

// TestKeeperConfirmsASecretBeforeItMasks covers the order that the next runner depends on: no masked
// piece leaves before the keeper says that it has the secret. A report that arrives first keeps its place.
func TestKeeperConfirmsASecretBeforeItMasks(t *testing.T) {
	t.Parallel()
	secret := "TOK3NQ" + strings.Repeat("X", 32)
	f, keeperSide := keeperSocketFixture(t, secret)
	var confirmed atomic.Bool
	shown := ""
	f.r.opts.Emit = func(_ context.Context, event *linkv1.Event) (uint64, error) {
		if !confirmed.Load() {
			t.Error("a report left before the keeper confirmed the secret")
		}
		shown += event.GetThreadOutput().GetText().GetText()
		return 1, nil
	}
	later := keeperTextPiece(secret[3:]+" end", 3)
	later.Sequence = 2
	go func() {
		for {
			frame, err := readKeeperFrame(keeperSide)
			if err != nil {
				return
			}
			if secrets := frame.GetFilterSecrets(); secrets != nil {
				_ = writeKeeperFrame(keeperSide, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Report{Report: later}})
				time.Sleep(50 * time.Millisecond)
				confirmed.Store(true)
				_ = writeKeeperFrame(keeperSide, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_SecretsHeld{SecretsHeld: &keeperv1.SecretsHeld{Frame: secrets.GetFrame()}}})
			}
		}
	}()
	f.take(t, 1, keeperTextPiece(secret[:3], 0))
	f.take(t, 2, f.link.next().GetReport())
	if want := sameLengthMark(38) + " end"; shown != want {
		t.Errorf("the text became %q, want %q", shown, want)
	}
}

// TestKeeperLostBeforeItConfirms closes the connection before or after the keeper read the secret. The
// runner then takes the text before the secret and no masked piece, also when the connection ends.
func TestKeeperLostBeforeItConfirms(t *testing.T) {
	t.Parallel()
	secret := "TOK3NQ" + strings.Repeat("X", 32)
	for _, reads := range []bool{false, true} {
		t.Run(fmt.Sprintf("secret read %t", reads), func(t *testing.T) {
			t.Parallel()
			f, keeperSide := keeperSocketFixture(t, secret)
			if reads {
				go func() { _, _ = readKeeperFrame(keeperSide); _ = keeperSide.Close() }()
			} else {
				_ = keeperSide.Close()
			}
			f.take(t, 1, keeperTextPiece("Before. ", 0))
			f.take(t, 2, keeperTextPiece(secret[:3], 8))
			f.take(t, 3, keeperTextPiece(secret[3:37], 11))
			f.take(t, 4, keeperTextPiece(secret[37:]+" end", 45))
			if !f.r.takeWaiting(f.l, f.link) {
				t.Fatal("the reader stopped")
			}
			if got := strings.Join(f.numbered, ""); got != "Before. " || f.link.taken != 1 {
				t.Errorf("the runner took %d reports with the text %q", f.link.taken, got)
			}
		})
	}
}

// TestKeeperReadsAnEarlierRunnerLate covers a new runner that attaches before the keeper read the last
// secrets of the runner before. That runner gets no confirmation, so it took no masked piece. A secret
// that arrives late still hides the rest of a text from then on.
func TestKeeperReadsAnEarlierRunnerLate(t *testing.T) {
	t.Parallel()
	secret := "TOK3NQ" + strings.Repeat("X", 32)
	k := inProcessKeeper()
	attach := func(secrets ...string) net.Conn {
		runner, keeperSide := net.Pipe()
		t.Cleanup(func() { _ = runner.Close() })
		go k.serve(keeperSide)
		if err := writeKeeperFrame(runner, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: &keeperv1.Attach{
			ProtocolVersion: keeperProtocolVersion, Secret: k.secret, Secrets: &keeperv1.FilterSecrets{Frame: 1, Secrets: stringBytes(secrets)},
		}}}); err != nil {
			t.Fatal(err)
		}
		if frame, err := readFrameWithin(t, runner, 5*time.Second); err != nil || frame.GetAttached() == nil {
			t.Fatalf("the keeper did not answer the attach: %v", err)
		}
		return runner
	}
	emit := func(text string, position uint32) {
		if _, err := k.emit(t.Context(), keeperEvent(keeperTextPiece(text, position), "")); err != nil {
			t.Fatal(err)
		}
	}
	report := func(runner net.Conn) string {
		frame, err := readFrameWithin(t, runner, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return frame.GetReport().GetThreadOutput().GetText().GetText()
	}
	first := attach()
	emit("a "+secret[:3], 0)
	report(first)

	second := attach()
	report(second)
	f := newKeeperPiecesFixture(t, secret)
	f.link.conn, f.link.held = newKeeperConn(first), 0
	go f.link.conn.write()
	f.take(t, 1, keeperTextPiece("a "+secret[:3], 0))
	f.take(t, 2, keeperTextPiece(secret[3:]+" end", 5))
	if len(f.numbered) != 0 {
		t.Errorf("the replaced runner took %q", f.numbered)
	}

	k.mu.Lock()
	if k.filter.addFrame(false, 2, [][]byte{[]byte(secret)}) {
		t.Error("the keeper confirmed a frame of a replaced runner")
	}
	k.mu.Unlock()
	emit(secret[3:]+" end", 5)
	if got := report(second); strings.ContainsAny(got, "NQX3") || !strings.HasSuffix(got, " end") {
		t.Errorf("the next runner got %q", got)
	}
}

// pausedConn stops a reader after the body of its second frame arrived. Each frame takes two reads.
type pausedConn struct {
	net.Conn
	reads            int
	received, resume chan struct{}
}

func (c *pausedConn) Read(buffer []byte) (int, error) {
	n, err := c.Conn.Read(buffer)
	if c.reads++; c.reads == 4 && err == nil {
		close(c.received)
		<-c.resume
	}
	return n, err
}

// TestKeeperConfirmsOnlyAnAppliedSecret covers a secret that the keeper received and did not add yet.
func TestKeeperConfirmsOnlyAnAppliedSecret(t *testing.T) {
	t.Parallel()
	k := inProcessKeeper()
	runner, keeperSide := net.Pipe()
	t.Cleanup(func() { _ = runner.Close() })
	paused := &pausedConn{Conn: keeperSide, received: make(chan struct{}), resume: make(chan struct{})}
	go k.serve(paused)
	if err := writeKeeperFrame(runner, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: &keeperv1.Attach{
		ProtocolVersion: keeperProtocolVersion, Secret: k.secret, Secrets: &keeperv1.FilterSecrets{Frame: 1},
	}}}); err != nil {
		t.Fatal(err)
	}
	if frame, err := readFrameWithin(t, runner, 5*time.Second); err != nil || frame.GetAttached() == nil {
		t.Fatalf("the keeper did not answer the attach: %v", err)
	}
	if err := writeKeeperFrame(runner, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_FilterSecrets{
		FilterSecrets: &keeperv1.FilterSecrets{Frame: 2, Secrets: stringBytes([]string{"a-late-secret"})},
	}}); err != nil {
		t.Fatal(err)
	}
	<-paused.received
	if frame, err := readFrameWithin(t, runner, 50*time.Millisecond); err == nil {
		t.Fatalf("the keeper answered before it added the secret: %v", frame)
	}
	close(paused.resume)
	frame, err := readFrameWithin(t, runner, 5*time.Second)
	if err != nil || frame.GetSecretsHeld().GetFrame() != 2 {
		t.Fatalf("the keeper did not confirm the secret: %v, %v", frame, err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if secrets := k.filter.secrets; len(secrets) != 1 || secrets[0] != "a-late-secret" {
		t.Errorf("the keeper holds %d secrets", len(secrets))
	}
}
