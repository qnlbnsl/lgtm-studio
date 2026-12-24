package agents

import (
	"context"
	"fmt"
	"net"
	"strings"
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

// TestKeeperHearsASecretBeforeItMasks covers the order that the next runner depends on: the keeper has a
// secret before a report that it masked leaves the runner.
func TestKeeperHearsASecretBeforeItMasks(t *testing.T) {
	t.Parallel()
	secret := "TOK3NQ" + strings.Repeat("X", 32)
	f := newKeeperPiecesFixture(t, secret)
	runner, keeperSide := net.Pipe()
	t.Cleanup(func() { _ = runner.Close(); _ = keeperSide.Close() })
	f.link.conn = newKeeperConn(runner)
	go f.link.conn.write()
	heard := make(chan struct{})
	go func() {
		for {
			time.Sleep(50 * time.Millisecond)
			frame, err := readKeeperFrame(keeperSide)
			if err != nil {
				return
			}
			if len(frame.GetFilterSecrets().GetSecrets()) > 0 {
				close(heard)
			}
		}
	}()
	shown := ""
	f.r.opts.Emit = func(_ context.Context, event *linkv1.Event) (uint64, error) {
		select {
		case <-heard:
		case <-time.After(20 * time.Millisecond):
			t.Error("a masked report left before the keeper had the secret")
		}
		shown += event.GetThreadOutput().GetText().GetText()
		return 1, nil
	}
	f.take(t, 1, keeperTextPiece(secret[:3], 0))
	f.take(t, 2, keeperTextPiece(secret[3:]+" end", 3))
	if want := sameLengthMark(38) + " end"; shown != want {
		t.Errorf("the text became %q, want %q", shown, want)
	}
}
