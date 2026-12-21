package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	outputAgent   = "019ad000-0000-7000-8000-000000000001"
	outputStart   = "019ad000-0000-7000-8000-000000000002"
	outputRun     = "019ad000-0000-7000-8000-000000000003"
	outputSession = "fixture-session"
	outputHead    = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"`
	outputTail    = "\"}}}}\n"
	outputBudget  = 65_536
)

const outputInvalidFrameDiagnostic = "The agent returned an invalid protocol frame."

func TestSprint5ControlReplyBudget(t *testing.T) {
	t.Parallel()
	sessionResult := func(t *testing.T, count, lastLabelBytes int) []byte {
		t.Helper()
		choices, models := largeDescriptionModels(count)
		choices[count-1] = acpChoice(models[count-1].Id, strings.Repeat("L", lastLabelBytes))
		result, err := json.Marshal(acpFields{
			"sessionId": acpFixtureSession,
			"configOptions": []acpFields{
				acpSelect("model", "model", models[0].Id, choices...),
			},
		})
		if err != nil {
			t.Fatal("could not encode the session result fixture")
		}
		return result
	}
	readSessionReply := func(ctx context.Context, result []byte) (acpControl, error) {
		frame := fmt.Sprintf("{\"id\":2,\"jsonrpc\":\"2.0\",\"result\":%s}\n", result)
		return readACPControl(ctx, bufio.NewReader(strings.NewReader(frame)), "", &acpPending{id: 2})
	}

	t.Run("fitting_reply_credit", func(t *testing.T) {
		t.Parallel()
		// This result also fits the budget, and it exceeds a flat 56-kibibyte record cap.
		result := sessionResult(t, 215, 107)
		var sink outputCreditProbe
		decoder := acpDecoder{ctx: t.Context(), reader: bufio.NewReader(bytes.NewReader(result)), sink: &sink}
		var matched bool
		err := acpReadValue(&decoder, 1, func(raw []byte) error {
			matched = bytes.Equal(raw, result)
			return nil
		})
		if sink.invalid || sink.high > outputBudget || sink.current != 0 {
			t.Errorf("the reply decoder peaked at %d charged bytes and kept %d bytes", sink.high, sink.current)
		}
		if err != nil || !matched {
			t.Fatal("the reply decoder did not return the complete fitting session result")
		}
		if sink.high < len(result) {
			t.Fatal("the retained session result was missing from the decoder's charges")
		}
		control, err := readSessionReply(t.Context(), result)
		if err != nil || !bytes.Equal(control.reply.result, result) {
			t.Fatal("the control reader did not deliver the complete fitting session result")
		}
	})

	t.Run("above_budget_refused", func(t *testing.T) {
		t.Parallel()
		result := sessionResult(t, 234, 107)
		if len(result) != outputBudget+1 {
			t.Fatal("the session result fixture was not one byte over the budget")
		}
		control, err := readSessionReply(t.Context(), result)
		if err == nil || err.Error() != outputInvalidFrameDiagnostic || len(control.reply.result) != 0 {
			t.Fatal("the oversized control reply was not refused with the fixed frame diagnostic")
		}
	})
}

func TestSprint5StopDrainsDecodedText(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// Each read after the header supplies exactly one decoded character.
		// The open text string has no escapes, closing quote or other metadata.
		payload := strings.Repeat("0123456789abcdef", outputBudget/8)
		var read atomic.Int64
		input := &countedOutputReader{
			Reader: iotest.OneByteReader(strings.NewReader(outputHead + payload)),
			onRead: func(n int) { read.Add(int64(n)) },
		}
		var recorded outputEventRecorder
		var accepted atomic.Uint64
		var backpressured, room atomic.Bool
		stops := make(chan *linkv1.StopAgent, 1)
		ready := make(chan struct{}, 1)
		stopped := make(chan struct{})
		opts := outputFixtureOptions(&recorded)
		opts.Stop, opts.Ready = stops, ready
		opts.TryEmit = func(_ context.Context, event *linkv1.Event) (bool, error) {
			if !room.Load() {
				return false, nil
			}
			recorded.add(event)
			return true, nil
		}
		opts.Checkpoint = func(_ context.Context, name, agent, start string, number uint64) error {
			if agent == outputAgent && start == outputStart {
				switch name {
				case "output-backpressured":
					backpressured.Store(true)
				case "output-accepted":
					accepted.Store(number)
				}
			}
			return nil
		}
		opts.StopGroup = func(context.Context) error {
			close(stopped)
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			recorded.add(outputEnded(reason))
			return nil
		}

		done := startOutputFixture(ctx, input, opts)
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		decoded := int(read.Load()) - len(outputHead)
		acceptedAtStop := accepted.Load()
		if !backpressured.Load() || decoded <= 0 || decoded >= len(payload) ||
			acceptedAtStop == 0 || acceptedAtStop > uint64(decoded) || len(recorded.snapshot()) != 0 {
			t.Fatalf("the fixture did not park inside the text payload (decoded %d bytes, accepted %d)", decoded, acceptedAtStop)
		}

		stops <- &linkv1.StopAgent{AgentId: outputAgent, StartId: outputStart}
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("local stop waited for append space")
		}
		if int(read.Load()) != len(outputHead)+decoded || len(recorded.snapshot()) != 0 {
			t.Fatal("the reader or numbering crossed the stop barrier")
		}

		room.Store(true)
		ready <- struct{}{}
		requireOutputDone(t, done)
		events := recorded.snapshot()
		if len(events) < 2 || events[len(events)-1].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			t.Fatal("the drained text did not precede the confirmed stop report")
		}
		var delivered int
		for _, event := range events[:len(events)-1] {
			delivered += len(event.GetThreadOutput().GetText().GetText())
		}
		if delivered != decoded || accepted.Load() != uint64(delivered) {
			t.Fatalf("stop delivered %d bytes for %d bytes decoded at the read boundary and %d finally accepted (%d accepted at stop)",
				delivered, decoded, accepted.Load(), acceptedAtStop)
		}
		want := payload[:decoded]
		pieces, offsets := outputPieceShape(want)
		requireOutputText(t, events[:len(events)-1], want, pieces, offsets)
	})
}

func TestSprint5OutputAllocatedBudget(t *testing.T) {
	t.Parallel()
	t.Run("text backing capacity and overlapping growth", func(t *testing.T) {
		t.Parallel()
		var recorded outputEventRecorder
		sender := outputSender{ctx: t.Context(), opts: outputFixtureOptions(&recorded), credit: outputWorkspace}
		// The decoder holds these reservations during streaming. Measure the
		// sender's actual backing storage separately from the credit ledger.
		const decoderStorage = 4096 + acpLookahead
		acquired := make(chan error, 1)
		if err := sender.receive(outputRequest{kind: outputAcquire, size: decoderStorage, done: acquired}); err != nil {
			t.Fatal("the sender rejected the decoder reservation")
		}
		select {
		case err := <-acquired:
			if err != nil {
				t.Fatal("the sender did not reserve decoder storage")
			}
		default:
			t.Fatal("the sender did not reserve decoder storage")
		}

		var peak, overlappingPeak int
		chunk := []byte(strings.Repeat("x", 256))
		for range outputBudget / len(chunk) {
			oldCapacity := cap(sender.raw)
			result := make(chan error, 1)
			if err := sender.receive(outputRequest{kind: outputText, bytes: chunk, size: len(chunk), done: result}); err != nil {
				t.Fatal("the sender rejected text within the streaming fixture")
			}
			capacity := cap(sender.raw)
			held := outputWorkspace + decoderStorage + capacity
			peak = max(peak, held)
			if capacity > oldCapacity {
				// The old backing array is still needed while unread text
				// is copied to a larger array.
				overlappingPeak = max(overlappingPeak, held+oldCapacity)
			}
			if sender.parked != nil {
				break
			}
			select {
			case err := <-result:
				if err != nil {
					t.Fatal("the sender did not accept an unparked text chunk")
				}
			default:
				t.Fatal("the text request was neither accepted nor parked")
			}
		}
		if sender.accepted == 0 {
			t.Fatal("the sender did not buffer any text")
		}
		if peak > outputBudget || overlappingPeak > outputBudget {
			t.Errorf("actual pending storage exceeded %d bytes (held peak %d, overlapping growth peak %d, ledger %d)",
				outputBudget, peak, overlappingPeak, sender.credit)
		}
	})

	t.Run("completed tool state", func(t *testing.T) {
		t.Parallel()
		var recorded outputEventRecorder
		sender := outputSender{ctx: t.Context(), opts: outputFixtureOptions(&recorded), credit: outputWorkspace}
		title := strings.Repeat("x", 512)
		for i := range 256 {
			record := outputUpdate(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool-%d","title":%q,"status":"completed"}`, i, title))
			done := make(chan error, 1)
			if err := sender.receive(outputRequest{kind: outputRecord, bytes: []byte(record), done: done}); err != nil {
				t.Fatal("the sender rejected a completed tool call")
			}
			if sender.visible == nil {
				t.Fatal("the completed tool call did not become visible")
			}
			if sent, err := sender.sendVisible(); err != nil || !sent {
				t.Fatal("the completed tool call was not numbered")
			}
		}
		if len(recorded.snapshot()) != 256 {
			t.Fatal("the fixture did not number all completed tool calls")
		}
		// String lengths give a lower bound on retained storage even before
		// map buckets, string headers and revisions are counted.
		retained := 0
		for id, tool := range sender.tools {
			retained += len(id) + len(tool.item) + len(tool.title)
		}
		if held := retained + outputWorkspace + cap(sender.raw); held > outputBudget {
			t.Errorf("completed tool state retained at least %d bytes across %d calls with %d bytes of sender storage",
				retained, len(sender.tools), held)
		}
	})
}

func TestSprint5IgnoredFieldSharesOutputCredit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var recorded outputEventRecorder
		opts := outputFixtureOptions(&recorded)
		opts.Ready = make(chan struct{})
		stopped := make(chan struct{})
		opts.StopGroup = func(context.Context) error {
			close(stopped)
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			select {
			case <-stopped:
				recorded.add(outputEnded(reason))
			default:
				t.Error("the end report preceded group exit")
			}
			return nil
		}
		const want = "text after the ignored field"
		frame := strings.Replace(outputTextFrame(want), `"sessionId"`,
			`"_meta":{"ignored":"`+strings.Repeat("q", 10_000)+`"},"sessionId"`, 1)
		input := bufio.NewReaderSize(strings.NewReader(frame), 8192)
		done := make(chan error, 1)
		go func() { done <- RunOutput(ctx, input, opts) }()

		time.Sleep(4 * 300 * time.Millisecond)
		synctest.Wait()
		select {
		case err := <-done:
			events := recorded.snapshot()
			switch {
			case err == nil || errors.Is(err, io.EOF):
				requireOutputText(t, events, want, []int{len(want)}, []uint32{0})
			case err.Error() == outputInvalidFrameDiagnostic:
				if len(events) != 1 || events[0].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER {
					t.Error("the unclassifiable frame did not end with only a confirmed OTHER report")
				}
			default:
				t.Error("the shared-credit decoder did not return the fixed frame diagnostic")
			}
		default:
			t.Fatal("the decoder stalled on credit with no numbered output to acknowledge")
		}
	})
}

func TestSprint5TextRequiresJSONRPCVersion(t *testing.T) {
	t.Parallel()
	frame := outputTextFrame("text without a validated version")
	for _, test := range []struct {
		name, frame string
	}{
		{"missing version", strings.Replace(frame, `"jsonrpc":"2.0",`, "", 1)},
		{"wrong version after text", strings.TrimSuffix(strings.Replace(frame, `"jsonrpc":"2.0",`, "", 1), "}\n") + `,"jsonrpc":"1.0"}` + "\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			sink := new(outputCreditProbe)
			err := readACPFrame(t.Context(), bufio.NewReaderSize(strings.NewReader(test.frame), 16), outputSession, sink)
			if err == nil || err.Error() != outputInvalidFrameDiagnostic {
				t.Error("the decoder did not return the fixed invalid-frame diagnostic")
			}
			if sink.text.Len() != 0 || sink.records != 0 {
				t.Errorf("the decoder handed off %d text bytes and %d records before validating the version", sink.text.Len(), sink.records)
			}
		})
	}
}

var outputItemID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestSprint5OutputLimits(t *testing.T) {
	t.Parallel()
	t.Run("timer and character rollover", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input, script := io.Pipe()
			defer script.Close()
			var recorded outputEventRecorder
			done := startOutputFixture(ctx, input, outputFixtureOptions(&recorded))
			first := strings.Repeat("a", 16_383)
			bulk := strings.Repeat("b", 16_381)
			runeBytes := "雪"
			writeOutputScript(t, done, script, outputHead+first+runeBytes[:1])

			time.Sleep(299 * time.Millisecond)
			synctest.Wait()
			if len(recorded.snapshot()) != 0 {
				t.Error("text was numbered before the first 300 millisecond tick")
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			requireOutputText(t, recorded.snapshot(), first, []int{16_383}, []uint32{0})

			suffix := "山\"\\\n\uFFFD\uFFFD!"
			encodedSuffix := "山" + `\"\\\n\u0000` + string([]byte{0xff}) + "!"
			writeOutputScript(t, done, script, runeBytes[1:]+bulk+encodedSuffix+outputTail)
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			requireOutputText(t, recorded.snapshot(), first+runeBytes+bulk+suffix,
				[]int{16_383, 16_384, len(suffix)}, []uint32{0, 16_383, 0})
			script.Close()
			requireOutputDone(t, done)
		})
	})

	t.Run("exact limits and visible records", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			title := strings.Repeat("界", 200)
			subject := strings.Repeat("雪", 400)
			text := strings.Repeat("a", 32_768) + "last text 雪"
			var script strings.Builder
			script.WriteString(outputTextFrame(text))
			script.WriteString(outputUpdate(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hidden thought"}}`))
			script.WriteString(outputUpdate(`{"sessionUpdate":"plan","entries":[]}`))
			for i, status := range []string{"pending", "unknown-fixture-status", "in_progress", "completed", "failed", "cancelled"} {
				tag := "tool_call_update"
				if i == 0 {
					tag = "tool_call"
				}
				script.WriteString(outputUpdate(`{"sessionUpdate":"` + tag + `","toolCallId":"fixture-tool","title":` +
					outputJSON(title) + `,"status":` + outputJSON(status) + `}`))
			}
			script.WriteString(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","options":[],"toolCall":{"toolCallId":"fixture-tool","title":` +
				outputJSON(subject) + "}}}\n")
			script.WriteString(outputTextFrame("after tool and note"))

			var recorded outputEventRecorder
			var diagnostics []string
			opts := outputFixtureOptions(&recorded)
			opts.Diagnostic = func(message string) { diagnostics = append(diagnostics, message) }
			requireOutputDone(t, startOutputFixture(ctx, strings.NewReader(script.String()), opts))
			events := recorded.snapshot()
			if len(events) != 10 {
				t.Fatalf("got %d numbered events, want three text pieces, five tool revisions, a note and later text", len(events))
			}
			requireOutputText(t, events[:3], text, []int{16_384, 16_384, len("last text 雪")}, []uint32{0, 16_384, 0})
			toolID := events[3].GetThreadOutput().GetItemId()
			var revision uint64
			for i, status := range []linkv1.ToolStatus{
				linkv1.ToolStatus_TOOL_STATUS_PENDING, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS,
				linkv1.ToolStatus_TOOL_STATUS_COMPLETED, linkv1.ToolStatus_TOOL_STATUS_FAILED,
				linkv1.ToolStatus_TOOL_STATUS_FAILED,
			} {
				row := events[3+i].GetThreadOutput()
				tool := row.GetTool()
				requireOutputIdentity(t, row)
				wantTitle := strings.Repeat("界", 169) + "…"
				if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS || row.GetItemId() != toolID ||
					tool.GetTitle() != wantTitle || tool.GetStatus() != status || tool.GetRevision() <= revision {
					t.Errorf("tool revision %d lost its stable identity, increasing revision, status or bounded title", i)
				}
				revision = tool.GetRevision()
			}
			noteRow := events[8].GetThreadOutput()
			requireOutputIdentity(t, noteRow)
			note := noteRow.GetNote()
			if noteRow.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
				note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED ||
				note.GetSubject() != strings.Repeat("雪", 340)+"…" {
				t.Error("the permission note did not keep its kind and exact bounded subject")
			}
			requireOutputText(t, events[9:], "after tool and note", []int{len("after tool and note")}, []uint32{0})
			if events[2].GetThreadOutput().GetItemId() == events[9].GetThreadOutput().GetItemId() {
				t.Error("the visible tool and note did not close the preceding text item")
			}
			if len(diagnostics) != 1 || diagnostics[0] == "" || strings.Contains(diagnostics[0], "unknown-fixture-status") {
				t.Error("unknown tool status must emit one fixed diagnostic and no tool update")
			}
		})
	})

	t.Run("unknown tool status", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var recorded outputEventRecorder
			var diagnostics []string
			opts := outputFixtureOptions(&recorded)
			opts.Diagnostic = func(message string) { diagnostics = append(diagnostics, message) }
			script := outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool","title":"fixture title","status":"pending"}`) +
				outputUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"fixture-tool","status":"unknown-fixture-status"}`)
			requireOutputDone(t, startOutputFixture(ctx, strings.NewReader(script), opts))
			events := recorded.snapshot()
			if len(events) != 1 || events[0].GetThreadOutput().GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_PENDING ||
				len(diagnostics) != 1 || diagnostics[0] == "" || strings.Contains(diagnostics[0], "unknown-fixture-status") {
				t.Error("an unknown tool status escaped as a report or kept adapter text in the diagnostic")
			}
		})
	})

	t.Run("decoder credit and preflight profile", func(t *testing.T) {
		t.Parallel()
		for _, test := range []struct {
			name      string
			frame     string
			want      string
			malformed bool
			maxRead   int
		}{
			{"small text", outputTextFrame("safe 雪"), "safe 雪", false, 0},
			{"late metadata", `{"jsonrpc":"2.0","params":{"update":{"content":{"text":"` +
				strings.Repeat("x", 2*outputBudget) + `","type":"text"},"sessionUpdate":"agent_message_chunk"},"sessionId":"fixture-session"},"method":"session/update"}` + "\n",
				"", true, outputBudget},
			{"large skipped field", strings.Replace(outputTextFrame("after skipped field"), `"sessionId"`,
				`"_meta":{"ignored":"`+strings.Repeat("q", 2*outputBudget)+`"},"sessionId"`, 1), "after skipped field", false, 0},
			{"duplicate discriminator", strings.Replace(outputTextFrame("unclassified text"), `"type":"text"`, `"type":"text","type":"text"`, 1),
				"", true, 0},
			{"malformed suffix", outputHead + "accepted prefix" + "\"} broken\n", "accepted prefix", true, 0},
		} {
			t.Run(test.name, func(t *testing.T) {
				t.Parallel()
				sink := new(outputCreditProbe)
				input := &countedOutputReader{
					Reader: strings.NewReader(test.frame),
					onRead: func(n int) { sink.invalid = sink.invalid || n > sink.current },
				}
				err := readACPFrame(t.Context(), bufio.NewReaderSize(input, 16), outputSession, sink)
				if (err != nil) != test.malformed || sink.text.String() != test.want {
					t.Error("decoder did not preserve the validated prefix or reject the invalid profile")
				}
				if test.maxRead > 0 && input.read > test.maxRead {
					t.Error("the decoder consumed over-budget text before finding its discriminators")
				}
				if sink.high == 0 || sink.high > outputBudget || sink.invalid {
					t.Errorf("decoder credit was absent, unbalanced or exceeded the budget (peak %d)", sink.high)
				}
				if !test.malformed && sink.records != 0 {
					t.Error("the text frame was also retained as a raw record")
				}
			})
		}
	})

	t.Run("malformed suffix drains before teardown report", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var recorded outputEventRecorder
			opts := outputFixtureOptions(&recorded)
			stopped := false
			opts.StopGroup = func(context.Context) error {
				stopped = true
				return nil
			}
			opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
				if !stopped || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER {
					t.Error("malformed frame cleanup did not confirm group exit with OTHER")
				}
				recorded.add(outputEnded(reason))
				return nil
			}
			done := startOutputFixture(ctx, strings.NewReader(outputHead+"accepted prefix\"} broken\n"), opts)
			synctest.Wait()
			events := recorded.snapshot()
			if len(events) != 2 || events[1].GetAgentEnded() == nil || !stopped {
				t.Fatal("malformed suffix did not drain the accepted prefix and then report cleanup")
			}
			requireOutputText(t, events[:1], "accepted prefix", []int{len("accepted prefix")}, []uint32{0})
			requireOutputReturned(t, done)
		})
	})

	t.Run("offset uses the filtered byte count", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input, script := io.Pipe()
			defer script.Close()
			value := strings.Join([]string{"planted", "offset", "value", "for", "output"}, "-")
			var recorded outputEventRecorder
			opts := outputFixtureOptions(&recorded)
			opts.Filter.NewText = func() TextStream { return &outputMaskStream{value: value} }
			opts.Filter.Display = func(text string, limit int) string {
				return outputDisplay(strings.ReplaceAll(text, value, "[redacted]"), limit)
			}
			done := startOutputFixture(ctx, input, opts)
			writeOutputScript(t, done, script, outputTextFrame("first "+value))
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			requireOutputText(t, recorded.snapshot(), "first [redacted]", []int{16}, []uint32{0})
			writeOutputScript(t, done, script, outputTextFrame(" then more"))
			script.Close()
			requireOutputDone(t, done)
			requireOutputText(t, recorded.snapshot(), "first [redacted] then more", []int{16, 10}, []uint32{0, 16})
		})
	})
}

func TestSprint5FullBuffer(t *testing.T) {
	t.Parallel()
	t.Run("stop bypasses blocked numbering", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) { testOutputPressure(t, true) })
	})
	t.Run("acknowledgement resumes a valid large update", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) { testOutputPressure(t, false) })
	})
}

func testOutputPressure(t *testing.T, stop bool) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// No characters need escaping in this frame, so the accepted byte count
	// locates the exact decoded prefix even as the text rolls over.
	first := strings.Repeat("雪", 12_000) + strings.Repeat("x", 100_000)
	raw := &countedOutputReader{Reader: strings.NewReader(outputTextFrame(first))}
	var recorded outputEventRecorder
	var accepted uint64
	var peak int
	var parked, stopped, endedWhileConnected bool
	space, stops := make(chan struct{}, 1), make(chan *linkv1.StopAgent, 1)
	connected, occupied := true, true
	opts := outputFixtureOptions(&recorded)
	opts.Ready, opts.Stop = space, stops
	opts.TryEmit = func(_ context.Context, event *linkv1.Event) (bool, error) {
		if occupied || !connected {
			return false, nil
		}
		occupied = true
		recorded.add(event)
		return true, nil
	}
	opts.Checkpoint = func(_ context.Context, name, agent, start string, number uint64) error {
		switch name {
		case "output-backpressured":
			parked = agent == outputAgent && start == outputStart && number == 0
		case "output-accepted":
			if agent == outputAgent && start == outputStart {
				accepted = number
			}
		}
		return nil
	}
	opts.Credit = func(current int) {
		peak = max(peak, current)
		if current < 0 || current > outputBudget {
			t.Errorf("pending output credit out of range (%d bytes)", current)
		}
	}
	opts.StopGroup = func(context.Context) error {
		stopped = true
		return nil
	}
	opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
		endedWhileConnected = connected
		if !stopped || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			t.Error("end report did not follow independent group shutdown with STOPPED")
		}
		recorded.add(outputEnded(reason))
		return nil
	}

	done := startOutputFixture(ctx, raw, opts)
	time.Sleep(300 * time.Millisecond)
	synctest.Wait()
	if !parked || accepted <= 32_768 || accepted > outputBudget || peak == 0 || peak > outputBudget ||
		raw.read > outputBudget+len(outputHead)+16 {
		t.Fatalf("the reader did not park within shared credit after accepting rollover text (accepted %d, peak %d, read %d)", accepted, peak, raw.read)
	}
	atBarrier, acceptedAtBarrier := raw.read, accepted
	time.Sleep(600 * time.Millisecond)
	synctest.Wait()
	if raw.read != atBarrier || accepted != acceptedAtBarrier || len(recorded.snapshot()) != 0 {
		t.Error("the reader or numbering crossed the full-buffer barrier")
	}

	if stop {
		stops <- &linkv1.StopAgent{AgentId: outputAgent, StartId: outputStart}
		connected = false
		synctest.Wait()
		if !stopped || len(recorded.snapshot()) != 0 || raw.read != atBarrier {
			t.Fatal("the exact stop did not confirm group exit while the sender remained blocked")
		}
		connected = true
	}

	occupied = false
	space <- struct{}{}
	synctest.Wait()
	if len(recorded.snapshot()) == 0 || (!stop && raw.read == atBarrier) {
		t.Error("acknowledgement did not wake the sender and eligible reader before another timer tick")
	}
	finished := false
	for range 32 {
		occupied = false
		select {
		case space <- struct{}{}:
		default:
		}
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal("output did not drain after acknowledgement")
			}
			finished = true
		default:
		}
		if finished {
			break
		}
	}
	if !finished {
		t.Fatal("acknowledgement did not resume the blocked output")
	}
	events := recorded.snapshot()
	want := first
	if stop {
		if !endedWhileConnected || len(events) == 0 || events[len(events)-1].GetAgentEnded() == nil {
			t.Fatal("confirmed stop did not order the end report after the drained text")
		}
		events = events[:len(events)-1]
		want = first[:acceptedAtBarrier]
	}
	pieces, offsets := outputPieceShape(want)
	requireOutputText(t, events, want, pieces, offsets)
}

type outputCreditProbe struct {
	current, high int
	invalid       bool
	records       int
	text          strings.Builder
}

func (p *outputCreditProbe) Acquire(_ context.Context, n int) error {
	p.current += n
	p.high = max(p.high, p.current)
	if n <= 0 || p.current > outputBudget {
		p.invalid = true
		return errors.New("fixture credit exceeded")
	}
	return nil
}

func (p *outputCreditProbe) Release(n int) {
	p.current -= n
	p.invalid = p.invalid || n <= 0 || p.current < 0
}

func (p *outputCreditProbe) Text(data []byte) error {
	p.invalid = p.invalid || len(data) > p.current
	_, err := p.text.Write(data)
	return err
}

func (p *outputCreditProbe) Record(json.RawMessage) error {
	p.records++
	return nil
}

type countedOutputReader struct {
	io.Reader
	read   int
	onRead func(int)
}

func (r *countedOutputReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read += n
	if r.onRead != nil {
		r.onRead(n)
	}
	return n, err
}

type outputEventRecorder struct {
	mu     sync.Mutex
	events []*linkv1.Event
}

func (r *outputEventRecorder) add(event *linkv1.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, proto.CloneOf(event))
}

func (r *outputEventRecorder) snapshot() []*linkv1.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func outputFixtureOptions(recorded *outputEventRecorder) OutputOptions {
	return OutputOptions{
		AgentID: outputAgent, StartID: outputStart, RunID: outputRun, SessionID: outputSession, Turn: 1,
		Filter: OutputFilter{
			NewText: func() TextStream { return &outputMaskStream{} },
			Display: outputDisplay,
			SafeKey: func(string) bool { return true },
		},
		TryEmit: func(_ context.Context, event *linkv1.Event) (bool, error) {
			recorded.add(event)
			return true, nil
		},
	}
}

type outputMaskStream struct {
	value   string
	pending string
}

func (s *outputMaskStream) Push(piece []byte) string {
	if s.value == "" {
		return string(piece)
	}
	text := strings.ReplaceAll(s.pending+string(piece), s.value, "[redacted]")
	s.pending = ""
	for n := min(len(s.value)-1, len(text)); n > 0; n-- {
		if strings.HasSuffix(text, s.value[:n]) {
			s.pending = text[len(text)-n:]
			return text[:len(text)-n]
		}
	}
	return text
}

func (s *outputMaskStream) Flush() string {
	pending := s.pending
	s.pending = ""
	return pending
}

func outputDisplay(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:outputBoundary(s, limit)]
}

func outputBoundary(s string, n int) int {
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func outputJSON(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func outputTextFrame(s string) string {
	return outputHead + strings.TrimPrefix(outputJSON(s), "\"") + strings.TrimPrefix(outputTail, "\"")
}

func outputUpdate(record string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":` + record + "}}\n"
}

func outputEnded(reason linkv1.AgentReportReason) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
		AgentId: outputAgent, StartId: outputStart, RunId: outputRun, Reason: reason,
	}}}
}

func startOutputFixture(ctx context.Context, input io.Reader, opts OutputOptions) <-chan error {
	done := make(chan error, 1)
	go func() { done <- RunOutput(ctx, bufio.NewReaderSize(input, 16), opts) }()
	return done
}

func writeOutputScript(t *testing.T, done <-chan error, script *io.PipeWriter, frame string) {
	t.Helper()
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(script, frame); written <- err }()
	synctest.Wait()
	select {
	case <-done:
		t.Fatal("ordered output returned before accepting the scripted bytes")
	case err := <-written:
		if err != nil {
			t.Fatal("the output reader abandoned the scripted bytes")
		}
	default:
		t.Fatal("the output reader did not consume the scripted bytes")
	}
}

func requireOutputDone(t *testing.T, done <-chan error) {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("ordered output ended with an unexpected error")
		}
	default:
		t.Fatal("ordered output did not finish draining")
	}
}

func requireOutputReturned(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case <-done:
	default:
		t.Fatal("ordered output did not return after confirmed teardown")
	}
}

func requireOutputIdentity(t *testing.T, row *linkv1.ThreadOutput) {
	t.Helper()
	if row.GetAgentId() != outputAgent || row.GetStartId() != outputStart || row.GetRunId() != outputRun ||
		row.GetTurn() != 1 || !outputItemID.MatchString(row.GetItemId()) {
		t.Error("output did not preserve its correlation and a version 7 item identifier")
	}
}

func outputPieceShape(text string) (pieces []int, offsets []uint32) {
	for offset := 0; len(text) > 0; {
		piece := outputBoundary(text, min(len(text), 16_384, 32_768-offset))
		if piece == 0 {
			offset = 0
			continue
		}
		pieces = append(pieces, piece)
		offsets = append(offsets, uint32(offset))
		offset += piece
		text = text[piece:]
	}
	return pieces, offsets
}

func requireOutputText(t *testing.T, events []*linkv1.Event, want string, pieces []int, offsets []uint32) {
	t.Helper()
	if len(events) != len(pieces) {
		t.Fatalf("got %d text pieces, want %d", len(events), len(pieces))
	}
	ids := make(map[string]bool)
	item := ""
	var text strings.Builder
	for i, event := range events {
		row := event.GetThreadOutput()
		requireOutputIdentity(t, row)
		part := row.GetText()
		if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT || !utf8.ValidString(part.GetText()) ||
			len(part.GetText()) != pieces[i] || part.GetPosition() != offsets[i] {
			t.Errorf("text piece %d did not match its exact filtered offset, size, kind or character boundary", i)
		}
		if offsets[i] == 0 {
			item = row.GetItemId()
			if ids[item] {
				t.Error("the next text item reused an earlier identifier")
			}
			ids[item] = true
		} else if row.GetItemId() != item {
			t.Error("a text continuation changed its item identifier")
		}
		text.WriteString(part.GetText())
	}
	if text.String() != want {
		t.Error("concatenated output did not match the exact expected filtered text")
	}
}

func TestSprint5LargeVisibleRecords(t *testing.T) {
	t.Parallel()
	for _, readerSize := range []int{4096, 8192} {
		for _, recordSize := range []int{12_000, 30_000} {
			for _, permission := range []bool{false, true} {
				kind := "tool call"
				if permission {
					kind = "permission request"
				}
				t.Run(fmt.Sprintf("%s/%d bytes/%d reader", kind, recordSize, readerSize), func(t *testing.T) {
					t.Parallel()
					const title = "Fixture tool title"
					const tool = `"toolCallId":"fixture-tool","title":"` + title + `","status":"in_progress","rawOutput":"%s"`
					format := outputUpdate(`{"sessionUpdate":"tool_call",` + tool + `}`)
					if permission {
						format = `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","options":[{"optionId":"reject","name":"Reject","kind":"reject_once"}],"toolCall":{` +
							tool + "}}}\n"
					}
					record := fmt.Sprintf(format, strings.Repeat("q", recordSize-len(fmt.Sprintf(format, ""))+1))
					if len(record) != recordSize+1 || !json.Valid([]byte(record)) {
						t.Fatal("the visible frame fixture has the wrong shape or size")
					}
					rows, diagnostics := runOutputReports(t, readerSize, record)
					// From link revision 4 a tool call's raw output is its whole output, sent as pieces after the revision that binds the item.
					if (permission && len(rows) != 1) || len(rows) == 0 || len(diagnostics) != 0 {
						t.Fatalf("the valid large frame numbered %d rows and produced %d diagnostics", len(rows), len(diagnostics))
					}
					requireOutputIdentity(t, rows[0])
					if permission {
						note := rows[0].GetNote()
						if rows[0].GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
							note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED || note.GetSubject() != title {
							t.Error("the permission frame did not number the expected refusal note")
						}
					} else {
						tool := rows[0].GetTool()
						if rows[0].GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS ||
							tool.GetTitle() != title || tool.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS || tool.GetRevision() != 1 {
							t.Error("the tool frame did not number the expected first revision")
						}
					}
				})
			}
		}
	}
}

func TestSprint5ToolSlotPressure(t *testing.T) {
	t.Parallel()
	const omittedDiagnostic = "The agent returned an unknown tool status."
	call := func(index int, kind, status string) string {
		return outputUpdate(fmt.Sprintf(`{"sessionUpdate":%q,"toolCallId":"fixture-tool-%d","title":"Fixture tool %d","status":%q}`,
			kind, index, index, status))
	}
	t.Run("late update after eviction", func(t *testing.T) {
		t.Parallel()
		var script strings.Builder
		for index := range 10 {
			script.WriteString(call(index, "tool_call", "completed"))
		}
		script.WriteString(call(0, "tool_call_update", "failed"))
		script.WriteString(call(2, "tool_call_update", "failed"))
		rows, diagnostics := runOutputReports(t, 4096, script.String())
		if len(rows) != 11 || !slices.Equal(diagnostics, []string{omittedDiagnostic}) {
			t.Fatalf("a late tool update numbered %d rows and produced %d diagnostics", len(rows), len(diagnostics))
		}
		for index, row := range rows[:10] {
			if row.GetTool().GetTitle() != fmt.Sprintf("Fixture tool %d", index) || row.GetTool().GetRevision() != 1 {
				t.Errorf("numbered tool %d did not preserve its initial report", index)
			}
		}
		last := rows[10]
		if last.GetItemId() != rows[2].GetItemId() || last.GetTool().GetRevision() != 2 ||
			last.GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED {
			t.Error("the oldest terminal slots were not evicted first")
		}
	})
}

func runOutputReports(t *testing.T, readerSize int, script string) (rows []*linkv1.ThreadOutput, diagnostics []string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		var recorded outputEventRecorder
		var stopped, creditExceeded bool
		opts := outputFixtureOptions(&recorded)
		opts.Diagnostic = func(note string) { diagnostics = append(diagnostics, note) }
		opts.StopGroup = func(context.Context) error {
			stopped = true
			return nil
		}
		opts.Credit = func(credit int) { creditExceeded = creditExceeded || credit > outputBudget }
		const tail = "text after the visible frames"
		input := bufio.NewReaderSize(strings.NewReader(script+outputTextFrame(tail)), readerSize)
		err := RunOutput(ctx, input, opts)
		switch {
		case err != nil && err.Error() == outputInvalidFrameDiagnostic:
			t.Fatal("a valid visible frame was rejected as an invalid protocol frame")
		case errors.Is(err, context.DeadlineExceeded):
			t.Fatal("a valid visible frame stalled the output reader")
		case stopped || err != nil && !errors.Is(err, io.EOF):
			t.Fatal("a valid visible frame ended the agent")
		}
		if creditExceeded {
			t.Error("visible frames exceeded the pending output budget")
		}
		events := recorded.snapshot()
		if len(events) == 0 {
			t.Fatal("the reader did not number any rows")
		}
		requireOutputText(t, events[len(events)-1:], tail, []int{len(tail)}, []uint32{0})
		for _, event := range events[:len(events)-1] {
			rows = append(rows, event.GetThreadOutput())
		}
	})
	return rows, diagnostics
}

func TestSprint5StopDrainsBufferedPipeBytes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		payload := strings.Repeat("0123456789abcdef", outputBudget/8)
		input := &countedOutputReader{Reader: strings.NewReader(outputHead + payload)}
		const readerSize = 4096
		reader := bufio.NewReaderSize(input, readerSize)
		var recorded outputEventRecorder
		var room, backpressured, appendBlocked, stopped bool
		stops := make(chan *linkv1.StopAgent, 1)
		ready := make(chan struct{}, 1)
		opts := outputFixtureOptions(&recorded)
		opts.Stop, opts.Ready = stops, ready
		opts.TryEmit = func(_ context.Context, event *linkv1.Event) (bool, error) {
			if !room {
				appendBlocked = true
				return false, nil
			}
			recorded.add(event)
			return true, nil
		}
		opts.Checkpoint = func(_ context.Context, name, _, _ string, _ uint64) error {
			backpressured = backpressured || name == "output-backpressured"
			return nil
		}
		opts.StopGroup = func(context.Context) error {
			stopped = true
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			recorded.add(outputEnded(reason))
			return nil
		}
		done := make(chan error, 1)
		go func() { done <- RunOutput(ctx, reader, opts) }()

		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		readAtStop := input.read
		unread := reader.Buffered()
		if !backpressured || !appendBlocked || unread == 0 || readAtStop-unread <= len(outputHead) ||
			readAtStop >= len(outputHead)+len(payload) || len(recorded.snapshot()) != 0 {
			t.Fatalf("the full-buffer fixture did not park with pipe bytes still buffered (%d read, %d buffered)", readAtStop, unread)
		}
		stops <- &linkv1.StopAgent{AgentId: outputAgent, StartId: outputStart}
		synctest.Wait()
		if !stopped || len(recorded.snapshot()) != 0 {
			t.Fatal("local stop waited for room or numbered a report while the sink was full")
		}
		room = true
		ready <- struct{}{}
		time.Sleep(time.Second)
		requireOutputDone(t, done)

		if input.read != readAtStop {
			t.Error("the runner read more pipe bytes after local stop")
		}
		events := recorded.snapshot()
		if len(events) < 2 || events[len(events)-1].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			t.Fatal("the drained pipe bytes did not precede the confirmed stop report")
		}
		var delivered strings.Builder
		for _, event := range events[:len(events)-1] {
			row := event.GetThreadOutput()
			requireOutputIdentity(t, row)
			delivered.WriteString(row.GetText().GetText())
		}
		want := payload[:readAtStop-len(outputHead)]
		if delivered.String() != want {
			t.Errorf("stop delivered %d bytes, want the exact %d text bytes read from the pipe (%d still buffered at stop)",
				delivered.Len(), len(want), unread)
		}
	})
}

func TestSprint5StopWhileFillingDecodedChunk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		read, resumeRead := make(chan struct{}), make(chan struct{})
		stopped, resumeStop := make(chan struct{}), make(chan struct{})
		finishRead := sync.OnceFunc(func() { close(resumeRead) })
		finishStop := sync.OnceFunc(func() { close(resumeStop) })
		defer finishRead()
		defer finishStop()

		const text = "x"
		readBytes := 0
		input := &countedOutputReader{
			Reader: iotest.OneByteReader(strings.NewReader(outputHead + text)),
			onRead: func(n int) {
				readBytes += n
				if n > 0 && readBytes == len(outputHead)+len(text) {
					close(read)
					<-resumeRead
				}
			},
		}
		var recorded outputEventRecorder
		stops := make(chan *linkv1.StopAgent, 1)
		opts := outputFixtureOptions(&recorded)
		opts.Stop = stops
		opts.StopGroup = func(context.Context) error {
			close(stopped)
			<-resumeStop
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			recorded.add(outputEnded(reason))
			return nil
		}

		done := startOutputFixture(ctx, input, opts)
		synctest.Wait()
		select {
		case <-read:
		default:
			t.Fatal("the fixture did not reach the first text byte")
		}
		stops <- &linkv1.StopAgent{AgentId: outputAgent, StartId: outputStart}
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("the local stop did not reach the process group")
		}
		// The read already obtained a text byte. Let the decoder finish
		// while the sender is still inside the stop callback.
		finishRead()
		synctest.Wait()
		finishStop()
		requireOutputDone(t, done)

		events := recorded.snapshot()
		if len(events) != 2 || events[1].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			t.Fatal("the decoded partial chunk did not precede the confirmed stop report")
		}
		requireOutputText(t, events[:1], text, []int{len(text)}, []uint32{0})
	})
}

func TestSprint5ParkedParserWithoutSendableText(t *testing.T) {
	t.Parallel()
	var recorded outputEventRecorder
	const prefix = "fixture prefix"
	opts := outputFixtureOptions(&recorded)
	opts.Filter.NewText = func() TextStream { return &outputMaskStream{value: prefix + " remainder"} }
	raw := make([]byte, len(prefix))
	copy(raw, prefix)
	sender := outputSender{ctx: t.Context(), opts: opts, raw: raw, credit: outputBudget}
	reply := make(chan error, 1)
	// The outstanding reservation could fit only if the sender discarded
	// its held suffix. There is no safe text to number and free that credit.
	if err := sender.receive(outputRequest{kind: outputAcquire, size: len(raw), done: reply}); err != nil {
		t.Fatal("the sender failed before answering the parser reservation")
	}
	if _, err := sender.send(false); err != nil {
		t.Fatal("the sender failed instead of releasing the parser request")
	}
	select {
	case err := <-reply:
		if err == nil || err.Error() != outputInvalidFrameDiagnostic {
			t.Error("the parser did not receive the fixed invalid-frame diagnostic")
		}
	default:
		t.Fatal("the parser allocation stayed parked with no sendable text")
	}
	if len(recorded.snapshot()) != 0 {
		t.Error("the sender numbered a held credential suffix")
	}
}

func TestSprint5LongVisibleTitles(t *testing.T) {
	t.Parallel()
	const before = "text before the visible frames 雪"
	const titleStart = "Fixture \"quoted\" title\n界 "
	const boundaryRune = "🧪"
	prefix := titleStart + strings.Repeat("x", 509-len(titleStart))
	wantTitle := prefix + "…"
	for _, kind := range []string{"tool_call", "tool_call_update", "permission_request"} {
		for _, titleSize := range []int{9_000, 40_000} {
			for _, readerSize := range []int{4096, 8192} {
				t.Run(fmt.Sprintf("%s/%d bytes/%d reader", kind, titleSize, readerSize), func(t *testing.T) {
					t.Parallel()
					// The next character crosses byte 512. The prefix and ellipsis fit exactly.
					title := prefix + boundaryRune + strings.Repeat("y", titleSize-len(prefix)-len(boundaryRune))
					record := `"toolCallId":"fixture-tool","status":"in_progress","title":` + outputJSON(title)
					script := outputTextFrame(before)
					visibleIndex := 1
					switch kind {
					case "permission_request":
						script += `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","options":[{"optionId":"reject","name":"Reject","kind":"reject_once"}],"toolCall":{` +
							record + "}}}\n"
					case "tool_call_update":
						script += outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool","status":"pending","title":"Initial title"}`)
						visibleIndex++
						fallthrough
					case "tool_call":
						script += outputUpdate(`{"sessionUpdate":"` + kind + `",` + record + "}")
					}

					rows, diagnostics := runOutputReports(t, readerSize, script)
					if len(rows) != visibleIndex+1 || len(diagnostics) != 0 {
						t.Fatalf("the long-title stream numbered %d rows before the final text and produced %d diagnostics", len(rows), len(diagnostics))
					}
					for _, row := range rows {
						requireOutputIdentity(t, row)
					}
					first := rows[0]
					if first.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT ||
						first.GetText().GetText() != before || first.GetText().GetPosition() != 0 {
						t.Error("the first text did not arrive before the visible record")
					}
					visible := rows[visibleIndex]
					if kind == "permission_request" {
						note := visible.GetNote()
						if visible.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
							note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED ||
							note.GetSubject() != title[:1021]+"…" {
							t.Error("the refusal note did not keep the exact bounded subject")
						}
						return
					}

					tool := visible.GetTool()
					if visible.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS ||
						tool.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS || tool.GetTitle() != wantTitle {
						t.Error("the tool report did not keep its status and exact bounded title")
					}
					if kind == "tool_call_update" {
						initial := rows[1]
						if initial.GetTool().GetTitle() != "Initial title" || initial.GetTool().GetRevision() != 1 ||
							visible.GetItemId() != initial.GetItemId() || tool.GetRevision() != 2 {
							t.Error("the tool update did not keep the initial item and advance its revision")
						}
					} else if tool.GetRevision() != 1 {
						t.Error("the tool call did not start at revision one")
					}
				})
			}
		}
	}
}

func TestSprint5TitleCreditReleased(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		const count = 300
		const suffix = "…"
		padding := strings.Repeat("x", 597)
		var script strings.Builder
		for index := range count {
			script.WriteString(outputUpdate(fmt.Sprintf(
				`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool-%d","title":"%03d%s","status":"completed"}`,
				index, index, padding)))
		}

		var recorded outputEventRecorder
		var credit, beforeReset, peak, stops, diagnostics int
		opts := outputFixtureOptions(&recorded)
		opts.StopGroup = func(context.Context) error {
			stops++
			return nil
		}
		opts.Diagnostic = func(string) { diagnostics++ }
		opts.Credit = func(current int) {
			beforeReset, credit = credit, current
			peak = max(peak, current)
		}
		input := bufio.NewReaderSize(strings.NewReader(script.String()), 4096)
		err := RunOutput(ctx, input, opts)
		events := recorded.snapshot()
		if err != nil || stops != 0 || diagnostics != 0 || len(events) != count {
			t.Errorf("the long-title stream delivered %d of %d rows, with %d stops, %d diagnostics and error present %t",
				len(events), count, stops, diagnostics, err != nil)
		}
		// Check frame credit before the sender zeros the entire ledger on exit.
		if titleCredit := beforeReset - outputWorkspace - outputToolStorage; titleCredit != 0 {
			t.Errorf("the drained stream retained %d bytes beyond the sender workspace and tool table", titleCredit)
		}
		if credit != 0 || peak > outputBudget {
			t.Errorf("the title stream ended with %d bytes of credit and peaked at %d bytes", credit, peak)
		}
		for index, event := range events {
			row := event.GetThreadOutput()
			requireOutputIdentity(t, row)
			want := fmt.Sprintf("%03d", index) + padding[:512-3-len(suffix)] + suffix
			tool := row.GetTool()
			if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS ||
				tool.GetTitle() != want || tool.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || tool.GetRevision() != 1 {
				t.Errorf("tool row %d changed order, kind, title, status or revision", index)
			}
		}
	})
}

func TestSprint5HeldSenderChargesTitle(t *testing.T) {
	t.Parallel()
	record := []byte(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","toolCall":{"title":null}}}`)
	const titleRoom = 1023
	for _, size := range []int{titleRoom, titleRoom + 1} {
		t.Run(fmt.Sprintf("%d_bytes", size), func(t *testing.T) {
			t.Parallel()
			var recorded outputEventRecorder
			opts := outputFixtureOptions(&recorded)
			attempts := 0
			opts.TryEmit = func(context.Context, *linkv1.Event) (bool, error) {
				attempts++
				return false, nil
			}
			// Previously reserved buffers leave room for the record and 1,023 title bytes.
			sender := outputSender{ctx: t.Context(), opts: opts, credit: outputBudget - 2*len(record) - titleRoom}
			reply := make(chan error, 1)
			request := outputRequest{
				kind: outputRecord, bytes: record, done: reply,
				titles: acpVisibleTitles{permission: []byte(strings.Repeat("x", size))},
			}
			if err := sender.receive(request); err != nil {
				t.Fatal("the sender stopped before processing the request")
			}
			if size > titleRoom {
				select {
				case err := <-reply:
					if !errors.Is(err, errACPFrame) {
						t.Error("the sender did not reject a request beyond its remaining credit")
					}
				default:
					t.Fatal("a title one byte over the remaining credit reached the held sender")
				}
				if sender.visible != nil || attempts != 0 {
					t.Error("a request beyond the budget became visible")
				}
				return
			}
			if sender.visible == nil {
				t.Fatal("the title that fit exactly did not reach the sender")
			}
			if sent, err := sender.sendVisible(); sent || err != nil || attempts != 1 {
				t.Fatal("the fitting title did not wait at the held append")
			}
			select {
			case <-reply:
				t.Error("the fitting title was released before the held append committed")
			default:
			}
		})
	}
}

func TestSprint5PermissionSubjectLimit(t *testing.T) {
	t.Parallel()
	const limit = 1024
	const suffix = "…"
	for _, size := range []int{1024, 1025, 8192, 8193} {
		t.Run(fmt.Sprintf("%d_bytes", size), func(t *testing.T) {
			t.Parallel()
			title := strings.Repeat("x", size)
			script := `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","options":[],"toolCall":{"title":` +
				outputJSON(title) + "}}}\n"
			rows, diagnostics := runOutputReports(t, 4096, script)
			if len(rows) != 1 || len(diagnostics) != 0 {
				t.Fatalf("the permission request produced %d rows and %d diagnostics", len(rows), len(diagnostics))
			}
			requireOutputIdentity(t, rows[0])
			note := rows[0].GetNote()
			if rows[0].GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
				note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED {
				t.Fatal("the request did not produce a permission refusal note")
			}
			want := title
			if size > limit {
				want = title[:limit-len(suffix)] + suffix
			}
			if got := note.GetSubject(); got != want {
				t.Errorf("permission subject has %d bytes and ellipsis present %t, want %d bytes and ellipsis present %t",
					len(got), strings.HasSuffix(got, suffix), len(want), size > limit)
			}
		})
	}
}

func TestSprint5ObjectToolTitleIsIgnored(t *testing.T) {
	t.Parallel()
	title := `{"detail":` + outputJSON(strings.Repeat("x", 20_000)) + "}"
	script := outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool","title":` + title + `,"status":"completed"}`)
	rows, diagnostics := runOutputReports(t, 4096, script)
	if len(rows) != 1 || len(diagnostics) != 0 {
		t.Fatalf("the tool with an object title produced %d rows and %d diagnostics", len(rows), len(diagnostics))
	}
	requireOutputIdentity(t, rows[0])
	tool := rows[0].GetTool()
	if rows[0].GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS ||
		tool.GetTitle() != "" || tool.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || tool.GetRevision() != 1 {
		t.Error("the tool did not produce its first completed row with an empty title")
	}
}

func TestSprint5FullToolTableDiagnostic(t *testing.T) {
	t.Parallel()
	const wantDiagnostic = "The agent's tool table is full."
	const starts = 128
	var script strings.Builder
	script.WriteString(outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"fixture-invalid-tool","status":"unknown-fixture-status"}`))
	for index := range starts {
		script.WriteString(toolCallFrame(index, "tool_call", "in_progress", longToolTitle(index)))
	}
	script.WriteString(toolCallFrame(0, "tool_call_update", "completed", ""))
	script.WriteString(toolCallFrame(starts, "tool_call", "in_progress", longToolTitle(starts)))
	countLive := func(readerSize int) int {
		t.Helper()
		rows, diagnostics := runOutputReports(t, readerSize, script.String())
		accepted := len(rows) - 2 // The completion and the start admitted in its place follow the initial starts.
		if accepted < 12 || accepted >= starts || len(diagnostics) != 1+starts-accepted {
			t.Fatalf("the %d-byte reader produced %d rows and %d diagnostics", readerSize, len(rows), len(diagnostics))
		}
		if diagnostics[0] == "" || diagnostics[0] == wantDiagnostic {
			t.Error("an unknown status must produce a distinct diagnostic")
		}
		for _, diagnostic := range diagnostics[1:] {
			if diagnostic != wantDiagnostic {
				t.Error("a start refused for lack of room must produce the fixed full-table diagnostic")
			}
		}
		if completion := rows[accepted]; completion.GetItemId() != rows[0].GetItemId() ||
			completion.GetTool().GetRevision() != 2 ||
			completion.GetTool().GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED {
			t.Error("the first live call must still receive its completion at capacity")
		}
		if last := rows[accepted+1].GetTool(); last.GetTitle() != longToolTitle(starts) || last.GetRevision() != 1 {
			t.Error("the next start must take the completed call's place")
		}
		return accepted
	}
	if smaller, larger := countLive(4096), countLive(12288); smaller <= larger {
		t.Errorf("the smaller reader admitted %d calls and the larger reader admitted %d", smaller, larger)
	}
}

func TestSprint5IdenticalScreenedOutputStopsGroup(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		const text = "unchanged screened output"
		const wantError = "The agent output could not be saved."
		var recorded outputEventRecorder
		var attempts, stops int
		opts := outputFixtureOptions(&recorded)
		opts.TryEmit = func(_ context.Context, event *linkv1.Event) (bool, error) {
			attempts++
			row := event.GetThreadOutput()
			if row.GetText().GetText() != text || row.GetText().GetPosition() != 0 {
				t.Error("the append candidate did not contain the expected text at position zero")
			}
			if attempts == 1 {
				return false, ErrStaleOutputScreening
			}
			// An unguarded retry can succeed at the append gate, so only the sender can prevent it.
			recorded.add(event)
			return true, nil
		}
		opts.StopGroup = func(context.Context) error {
			stops++
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			if stops != 1 {
				t.Error("the end report must follow exactly one confirmed group stop")
			}
			recorded.add(outputEnded(reason))
			return nil
		}
		input := bufio.NewReaderSize(strings.NewReader(outputTextFrame(text)), 4096)
		if err := RunOutput(ctx, input, opts); err == nil || err.Error() != wantError {
			t.Error("the unchanged candidate did not return the fixed output-send error")
		}
		if attempts != 1 || stops != 1 {
			t.Errorf("got %d append attempts and %d group stops, want one of each", attempts, stops)
		}
		events := recorded.snapshot()
		if len(events) != 1 || events[0].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER {
			t.Error("the unchanged candidate must yield only one agent end report with reason OTHER")
		}
	})
}
