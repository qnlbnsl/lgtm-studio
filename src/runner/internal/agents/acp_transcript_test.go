package agents

import (
	"bufio"
	"io"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestLiveTranscriptAfterLoad(t *testing.T) {
	t.Parallel()
	reordered := func(kind, text string) string {
		return `{"params":{"update":{"content":{"text":` + outputJSON(text) +
			`,"type":"text"},"sessionUpdate":"` + kind + `"},"sessionId":"fixture-session"},"method":"session/update","jsonrpc":"2.0"}` + "\n"
	}
	for _, harness := range []string{claudeHarness, codexHarness, cursorHarness, antigravityHarness, "registry-fixture"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			s := &acpSession{harness: harness, pending: &acpPending{reply: make(chan acpReply, 1)}}
			read := func(line string) {
				t.Helper()
				if err := s.readFrame(t.Context(), bufio.NewReader(strings.NewReader(line))); err != nil {
					t.Fatalf("the session could not read an update: %v", err)
				}
			}
			// Loading a saved session may replay both sides of the conversation.
			read(reordered("agent_message_chunk", "Previously saved"))
			read(outputTextFrame("Also replayed"))
			s.id = outputSession
			var recorded outputEventRecorder
			opts := outputFixtureOptions(&recorded)
			opts.Filter.NewText = func() TextStream { return &outputMaskStream{value: "fixture-secret"} }
			for _, turn := range []uint64{9, 12} {
				opts.Turn = turn
				out := newACPTurnOutput(opts)
				defer out.discard()
				out.sink.Release(acpTurnProofRoom)
				s.pending = &acpPending{turn: make(chan linkv1.TurnOutcome, 1), proved: true, output: out}
				read(outputTextFrame("Hello fixture-"))
				read(reordered("agent_thought_chunk", "Private reasoning"))
				read(reordered("user_message_chunk", "Already visible"))
				read(strings.Replace(reordered("agent_message_chunk", "Foreign"), outputSession, "another-session", 1))
				read(outputUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"text":"secret","type":"text"}}`))
				read(reordered("agent_message_chunk", " 🌱\n"))
				read(outputUpdate(`{"content":{"type":"text","text":"Done."},"sessionUpdate":"agent_message_chunk"}`))
				tail := strings.Repeat("é", acpReaderSize)
				read(reordered("agent_message_chunk", tail))
				if err := out.finish(io.EOF); err != nil {
					t.Fatal(err)
				}
				s.pending = nil
				read(reordered("agent_message_chunk", "After end"))
				if got := runnerTurnText(recorded.snapshot(), turn); got != "Hello [redacted] 🌱\nDone."+tail {
					t.Fatalf("turn %d has unexpected text (%d bytes)", turn, len(got))
				}
			}
		})
	}
}

func TestTranscriptValidatesDeferredText(t *testing.T) {
	t.Parallel()
	base := outputUpdate(`{"content":{"text":"hello","type":"text"},"sessionUpdate":"agent_message_chunk"}`)
	for name, input := range map[string]string{
		"duplicate kind":    strings.Replace(base, `"sessionUpdate"`, `"sessionUpdate":"agent_thought_chunk","sessionUpdate"`, 1),
		"duplicate session": strings.Replace(base, `"sessionId"`, `"sessionId":"another-session","sessionId"`, 1),
		"missing type":      strings.Replace(base, `,"type":"text"`, "", 1),
		"missing method":    strings.Replace(base, `"method":"session/update",`, "", 1),
		"duplicate type":    strings.Replace(base, `"type"`, `"type":"image","type"`, 1),
		"invalid suffix":    strings.TrimSuffix(base, "}\n") + " broken\n",
		"request":           strings.Replace(base, `"method"`, `"id":4,"method"`, 1),
		"oversized":         strings.Replace(base, "hello", strings.Repeat("x", 2*acpMaxRecord), 1),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sink := new(outputCreditProbe)
			err := readACPFrame(t.Context(), bufio.NewReader(strings.NewReader(input)), outputSession, sink)
			if err == nil || sink.text.Len() != 0 || sink.current != 0 || sink.invalid {
				t.Fatalf("invalid update delivered %d bytes or left unbalanced credit, error %v", sink.text.Len(), err)
			}
		})
	}
}
