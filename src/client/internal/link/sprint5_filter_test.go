package link

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sysinfo"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	sprint5FilterAgent = "019ad100-0000-7000-8000-000000000001"
	sprint5FilterStart = "019ad100-0000-7000-8000-000000000002"
	sprint5FilterRun   = "019ad100-0000-7000-8000-000000000003"
)

func TestSprint5StaleScreeningRetriesAtFinalAppend(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		credential := strings.Join([]string{"planted", "late", "credential", "fixture"}, "-")
		filter := NewOutgoingFilter()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		input, script := io.Pipe()
		defer script.Close()

		var mu sync.Mutex
		var rows, diagnostics []string
		var staleRejects int
		var registered bool
		opts := sprint5ScreenedOutput(filter, func(_ context.Context, event *linkv1.Event) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			if len(rows) == 1 && !registered {
				registered = true
				if !strings.Contains(event.GetThreadOutput().GetText().GetText(), credential) {
					t.Error("the credential was not in the already prepared candidate at the append seam")
				}
				filter.AddSecrets(credential)
			}
			screened, err := filter.screenRunnerReport(event)
			if err != nil {
				if errors.Is(err, errStaleOutputFilter) {
					staleRejects++
				}
				return false, err
			}
			rows = append(rows, string(filterFixturePayload(t, screened)))
			return true, nil
		})
		// The queue has room throughout. This channel never delivers a wake.
		opts.Ready = make(chan struct{})
		opts.Refresh = filter.Refresh
		opts.Diagnostic = func(note string) {
			mu.Lock()
			defer mu.Unlock()
			diagnostics = append(diagnostics, note)
		}
		snapshot := func() ([]string, int) {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), rows...), staleRejects
		}
		done := make(chan error, 1)
		go func() { done <- runner.RunOutput(ctx, bufio.NewReaderSize(input, 16), opts) }()

		const prefix = "committed "
		sprint5WriteFilterScript(t, script, sprint5FilterText(prefix))
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		before, rejects := snapshot()
		if len(before) != 1 || rejects != 0 {
			t.Fatal("the first piece did not commit before registration")
		}

		sprint5WriteFilterScript(t, script, sprint5FilterText("pending "+credential+" end"))
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		after, rejects := snapshot()
		if rejects != 1 {
			t.Fatalf("the final screening gate rejected %d prepared candidates, want one", rejects)
		}
		if len(after) != 2 {
			select {
			case <-done:
				t.Fatal("the sender returned after the stale-screening rejection instead of retrying")
			default:
				t.Fatal("the sender did not retry stale screening before another timer tick or acknowledgement")
			}
		}
		if after[0] != before[0] {
			t.Error("registration changed the already numbered row")
		}

		const masked = "pending [redacted] end"
		const tail = " continuation"
		sprint5WriteFilterScript(t, script, sprint5FilterText(tail))
		script.Close()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatal("the sender did not finish after retrying stale screening")
			}
		default:
			t.Fatal("the sender did not drain the continuation")
		}
		final, rejects := snapshot()
		if len(final) != 3 || rejects != 1 || final[0] != before[0] || final[1] != after[1] {
			t.Fatal("the continuation did not preserve the two already numbered rows")
		}
		var item string
		for i, want := range []struct {
			text     string
			position uint32
		}{{prefix, 0}, {masked, uint32(len(prefix))}, {tail, uint32(len(prefix) + len(masked))}} {
			sprint5CheckFilterBytes(t, final[i], credential)
			event := new(linkv1.Event)
			if len(final[i]) < 2 || final[i][0] != 1 || proto.Unmarshal([]byte(final[i][1:]), event) != nil {
				t.Fatal("a numbered fixture row could not be decoded")
			}
			row := event.GetThreadOutput()
			if i == 0 {
				item = row.GetItemId()
			}
			if item == "" || row.GetItemId() != item || row.GetText().GetText() != want.text ||
				row.GetText().GetPosition() != want.position {
				t.Errorf("numbered piece %d did not preserve its item, screened text or committed offset", i+1)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		sprint5CheckFilterBytes(t, strings.Join(diagnostics, "\n"), credential)
	})
}

func TestSprint5OutgoingSecrets(t *testing.T) {
	t.Parallel()
	connection := strings.Join([]string{"planted", "connection", "fixture", "value"}, "-")
	credential := strings.Join([]string{"planted", "credential", "fixture", "value"}, "-")

	t.Run("timer keeps the split credential suffix", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			filter := NewOutgoingFilter()
			filter.AddSecrets(connection, credential)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader, script := io.Pipe()
			defer script.Close()
			var wire []*linkv1.Event
			var retained [][]byte
			var diagnostics []string
			opts := sprint5ScreenedOutput(filter, func(_ context.Context, event *linkv1.Event) (bool, error) {
				wire = append(wire, proto.CloneOf(event))
				retained = append(retained, filterFixturePayload(t, event))
				return true, nil
			})
			opts.Diagnostic = func(note string) { diagnostics = append(diagnostics, note) }
			done := make(chan error, 1)
			go func() { done <- runner.RunOutput(ctx, bufio.NewReaderSize(reader, 16), opts) }()
			cut := len(connection) / 2
			sprint5WriteFilterScript(t, script, sprint5FilterText("before "+connection[:cut]))
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			if len(wire) != 1 || wire[0].GetThreadOutput().GetText().GetText() != "before " {
				t.Fatal("the first tick did not emit only the safe prefix")
			}

			sprint5WriteFilterScript(t, script, sprint5FilterText(connection[cut:]+" and "+credential+" 雪"))
			script.Close()
			synctest.Wait()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal("screened output did not finish")
				}
			default:
				t.Fatal("screened output did not finish")
			}
			if len(wire) != 2 || wire[1].GetThreadOutput().GetText().GetPosition() != uint32(len("before ")) ||
				wire[0].GetThreadOutput().GetItemId() != wire[1].GetThreadOutput().GetItemId() ||
				wire[1].GetThreadOutput().GetText().GetText() != "[redacted] and [redacted] 雪" {
				t.Error("the second piece did not preserve the exact masked continuation")
			}
			for _, event := range wire {
				sprint5CheckFilterBytes(t, string(filterFixturePayload(t, event)), connection, credential, connection[:cut], connection[cut:])
			}
			for _, data := range retained {
				sprint5CheckFilterBytes(t, string(data), connection, credential, connection[:cut], connection[cut:])
			}
			sprint5CheckFilterBytes(t, strings.Join(diagnostics, "\n"), connection, credential, connection[:cut], connection[cut:])
		})
	})

	t.Run("display and exact keys before numbering", func(t *testing.T) {
		t.Parallel()
		filter := NewOutgoingFilter()
		filter.AddSecrets(connection, credential)
		tool := sprint5FilterReport()
		tool.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
		tool.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
			Title: "read " + connection, Status: linkv1.ToolStatus_TOOL_STATUS_PENDING, Revision: 1,
		}}
		note := sprint5FilterReport()
		note.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
		note.GetThreadOutput().Part = &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{
			Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: proto.String("asked " + credential),
		}}
		description := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_HarnessDescribed{
			HarnessDescribed: &linkv1.HarnessDescribed{
				CommandId: sprint5FilterStart, Harness: "claude",
				Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
					AdapterVersion: "adapter-" + credential, SignedIn: true,
					Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "auto " + credential}},
					Models: []*linkv1.HarnessModel{
						{Id: "opaque-safe-model", Label: "model " + connection},
						{Id: "opaque-" + connection, Label: "omit this choice"},
					},
				}},
			},
		}}
		started := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_AgentStarted{
			AgentStarted: &linkv1.AgentStarted{
				AgentId: sprint5FilterAgent, StartId: sprint5FilterStart, RunId: sprint5FilterRun, SessionId: "Opaque+Safe/Session",
				ModelId: proto.String("model-" + connection), EffortId: proto.String("opaque-safe-effort"),
				CheckedOutBranch: proto.String("branch-" + credential),
			},
		}}
		// A second registration between preparation and final screening must
		// affect the pending candidate without altering the input snapshot.
		filter.AddSecrets("late-" + credential)
		tool.GetThreadOutput().GetTool().Title = "read late-" + credential

		for _, test := range []struct {
			name  string
			input *linkv1.Event
			check func(*linkv1.Event) bool
		}{
			{"tool title", tool, func(e *linkv1.Event) bool {
				return e.GetThreadOutput().GetTool().GetTitle() == "read [redacted]" &&
					e.GetThreadOutput().GetItemId() == sprint5FilterAgent
			}},
			{"permission subject", note, func(e *linkv1.Event) bool {
				return e.GetThreadOutput().GetNote().GetSubject() == "asked [redacted]"
			}},
			{"description labels and version", description, func(e *linkv1.Event) bool {
				d := e.GetHarnessDescribed().GetDescription()
				return d.GetAdapterVersion() == "adapter-[redacted]" &&
					len(d.GetModes()) == 1 && d.Modes[0].GetId() == "auto" && d.Modes[0].GetLabel() == "auto [redacted]" &&
					len(d.GetModels()) == 1 && d.Models[0].GetId() == "opaque-safe-model" && d.Models[0].GetLabel() == "model [redacted]"
			}},
			{"optional keys", started, func(e *linkv1.Event) bool {
				s := e.GetAgentStarted()
				return s != nil && s.GetSessionId() == "Opaque+Safe/Session" && s.GetEffortId() == "opaque-safe-effort" &&
					s.ModelId == nil && s.CheckedOutBranch == nil
			}},
		} {
			t.Run(test.name, func(t *testing.T) {
				// Serial. The cases change the same filter.
				original := proto.CloneOf(test.input)
				screened, err := filter.screenRunnerReport(test.input)
				if screened == nil || err != nil {
					t.Fatal("the pending report was not screened for numbering")
				}
				if !test.check(screened) || !proto.Equal(test.input, original) {
					t.Error("screening changed a safe key or the pending snapshot, or kept an unsafe field")
				}
				sprint5CheckFilterBytes(t, string(filterFixturePayload(t, screened)), connection, credential)
			})
		}

		t.Run("required session key", func(t *testing.T) {
			// Serial. The cases change the same filter.
			if safe, err := filter.screenRunnerReport(started); err != nil || safe.GetAgentStarted().GetSessionId() != "Opaque+Safe/Session" {
				t.Error("the required safe session key did not survive unchanged")
			}
			bad := proto.CloneOf(started)
			bad.GetAgentStarted().SessionId += connection
			a, firstErr := filter.screenRunnerReport(bad)
			bad.GetAgentStarted().SessionId = credential
			b, secondErr := filter.screenRunnerReport(bad)
			if a != nil || b != nil || firstErr == nil || secondErr == nil || firstErr.Error() != secondErr.Error() {
				t.Fatal("unsafe session keys did not produce one fixed refusal")
			}
			sprint5CheckFilterBytes(t, firstErr.Error(), connection, credential)
		})
	})

	t.Run("repository path and remote", func(t *testing.T) {
		t.Parallel()
		filter := NewOutgoingFilter()
		filter.AddSecrets(connection, credential)
		const safePath = "/fixture/repos/new"
		const safeRemote = "https://example.invalid/project"
		for _, test := range []struct {
			name, path, remote, wantRemote string
			refused, omitted               bool
		}{
			{"strip remote user information", safePath, "https://fixture:" + credential + "@example.invalid/project", safeRemote, false, false},
			{"omit credential in sanitized remote", safePath, safeRemote + "/" + credential, "", false, true},
			{"refuse unsafe path", safePath + "/" + connection, safeRemote, "", true, false},
		} {
			t.Run(test.name, func(t *testing.T) {
				// Serial. The cases change the same filter.
				event := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_RepositoryMade{
					RepositoryMade: &linkv1.RepositoryMade{
						CommandId: sprint5FilterStart, OperationId: sprint5FilterRun,
						Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
							ResolvedPath: test.path, Name: "new", MainBranch: "main",
							CheckedOutBranch: proto.String("main"), Clean: true, Remote: proto.String(test.remote),
						}},
					},
				}}
				if !test.refused {
					facts := event.GetRepositoryMade().GetFacts()
					event.Report = &linkv1.Event_FolderSeen{FolderSeen: &linkv1.FolderSeen{
						CommandId: sprint5FilterStart, OperationId: sprint5FilterRun,
						Result: &linkv1.FolderSeen_Facts{Facts: facts},
					}}
				}
				screened, err := filter.screenRunnerReport(event)
				if screened == nil || err != nil {
					t.Fatal("the repository report was not screened for numbering")
				}
				made := screened.GetRepositoryMade()
				if test.refused {
					if made.GetFacts() != nil || made.GetRefusal() != linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE {
						t.Error("unsafe repository path was not replaced with the fixed refusal")
					}
				} else {
					facts := screened.GetFolderSeen().GetFacts()
					if facts.GetResolvedPath() != safePath || facts.GetRemote() != test.wantRemote || facts.GetRemoteOmitted() != test.omitted {
						t.Error("the safe path or credential-free remote did not survive with the expected omission flag")
					}
				}
				sprint5CheckFilterBytes(t, string(filterFixturePayload(t, screened)), connection, credential)
			})
		}
	})

	t.Run("numbering retry uses the newest match", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			filter := NewOutgoingFilter()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader, script := io.Pipe()
			defer script.Close()
			ready := make(chan struct{}, 1)
			var retained [][]byte
			var wire []*linkv1.Event
			blocked, tried := false, false
			opts := sprint5ScreenedOutput(filter, func(_ context.Context, event *linkv1.Event) (bool, error) {
				tried = true
				if blocked {
					return false, nil
				}
				wire = append(wire, proto.CloneOf(event))
				retained = append(retained, filterFixturePayload(t, event))
				return true, nil
			})
			opts.Ready = ready
			done := make(chan error, 1)
			go func() { done <- runner.RunOutput(ctx, bufio.NewReaderSize(reader, 16), opts) }()
			sprint5WriteFilterScript(t, script, sprint5FilterText("committed "))
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			if len(wire) != 1 || wire[0].GetThreadOutput().GetText().GetText() != "committed " {
				t.Fatal("the unchanged first piece did not reach numbering")
			}
			firstRow := strings.Clone(string(retained[0]))
			blocked, tried = true, false
			sprint5WriteFilterScript(t, script, sprint5FilterText("pending "+credential+" end"))
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			if !tried || len(wire) != 1 {
				t.Fatal("the unnumbered candidate did not reach the full queue")
			}
			reporter := &reporter{probes: reportProbes{readLoad: func() (sysinfo.Load, error) {
				return sysinfo.Load{CPUPercent: 12, MemoryPercent: 34}, nil
			}}}
			beat := reporter.heartbeat(true)
			if beat.GetCpuPercent() != 12 || beat.GetMemoryPercent() != 34 || len(wire) != 1 {
				t.Error("the heartbeat did not finish while numbering was blocked")
			}
			filter.AddSecrets(credential)
			blocked = false
			ready <- struct{}{}
			script.Close()
			synctest.Wait()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal("the retried candidate did not drain")
				}
			default:
				t.Fatal("the retried candidate did not drain")
			}
			if len(wire) != 2 || wire[1].GetThreadOutput().GetText().GetPosition() != uint32(len("committed ")) ||
				wire[1].GetThreadOutput().GetText().GetText() != "pending [redacted] end" ||
				wire[1].GetThreadOutput().GetItemId() != wire[0].GetThreadOutput().GetItemId() ||
				string(retained[0]) != firstRow {
				t.Error("retry changed an assigned row or offset, or missed the new match in the pending piece")
			}
			for _, raw := range retained {
				sprint5CheckFilterBytes(t, string(raw), credential)
			}
		})
	})
}

func sprint5FilterReport() *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_ThreadOutput{
		ThreadOutput: &linkv1.ThreadOutput{
			AgentId: sprint5FilterAgent, StartId: sprint5FilterStart, RunId: sprint5FilterRun, Turn: 1, ItemId: sprint5FilterAgent,
		},
	}}
}

func sprint5ScreenedOutput(filter *OutgoingFilter, emit func(context.Context, *linkv1.Event) (bool, error)) runner.OutputOptions {
	return runner.OutputOptions{
		AgentID: sprint5FilterAgent, StartID: sprint5FilterStart, RunID: sprint5FilterRun, SessionID: "fixture-session", Turn: 1,
		Filter: runner.OutputFilter{
			NewText: func() runner.TextStream { return filter.NewTextStream() },
			Display: func(text string, limit int) string {
				var out string
				filter.WithTextMask(func(mask func(string) string) { out = truncateReportString(mask(text), limit) })
				return out
			},
			SafeKey: func(key string) bool { return !filter.ContainsSecret(key) },
		},
		TryEmit: emit,
	}
}

func sprint5FilterText(text string) string {
	encoded, _ := json.Marshal(text)
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` +
		string(encoded) + "}}}}\n"
}

func sprint5WriteFilterScript(t *testing.T, script *io.PipeWriter, frame string) {
	t.Helper()
	result := make(chan error, 1)
	go func() { _, err := io.WriteString(script, frame); result <- err }()
	synctest.Wait()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal("scripted output write failed")
		}
	default:
		t.Fatal("scripted output did not reach the reader")
	}
}

func sprint5CheckFilterBytes(t *testing.T, data string, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(data, value) {
			t.Error("an output surface contains a planted credential spelling or fragment")
		}
	}
}

func TestSprint5ReplacementCollisionDoesNotRetryRejectedCandidate(t *testing.T) {
	t.Parallel()
	result := runSprint5ReplacementCollision(t, true)
	if result.staleRejects != 1 {
		t.Fatalf("the append gate saw %d stale candidates, want one", result.staleRejects)
	}
}

func TestSprint5ReplacementCollisionFinishes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name                   string
		exposeDerivedCandidate bool
	}{{"unchanged derived candidate", true}, {"production filter", false}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := runSprint5ReplacementCollision(t, test.exposeDerivedCandidate)
			if !result.returned {
				t.Fatal("the sender stayed blocked after deriving the same rejected output")
			}
			const sendError = "The agent output could not be saved."
			switch {
			case result.err != nil && result.err.Error() == sendError:
				if !result.stopped || !result.ended || result.numbered != 0 {
					t.Error("the fixed output-send error did not follow confirmed teardown without a text row")
				}
			case result.err == nil || errors.Is(result.err, io.EOF):
				if result.stopped || result.ended || result.numbered != 1 {
					t.Error("the sender did not number a safely masked replacement and finish")
				}
			default:
				t.Error("the sender returned an unexpected error after stale screening")
			}
		})
	}
}

type sprint5ReplacementResult struct {
	staleRejects, numbered   int
	stopped, ended, returned bool
	err                      error
}

func runSprint5ReplacementCollision(t *testing.T, exposeDerivedCandidate bool) (result sprint5ReplacementResult) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		credential := strings.Join([]string{"planted", "late", "credential", "fixture"}, "-")
		markerValue := strings.Trim(redactedText, "[]")
		filter := NewOutgoingFilter()
		filter.AddSecrets(credential)
		opts := sprint5ScreenedOutput(filter, func(_ context.Context, event *linkv1.Event) (bool, error) {
			text := event.GetThreadOutput().GetText().GetText()
			if result.staleRejects == 0 {
				if text != redactedText {
					t.Error("the first candidate was not the ordinary replacement marker")
				}
				filter.AddSecrets(markerValue)
			}
			screened, err := filter.screenRunnerReport(event)
			if errors.Is(err, errStaleOutputFilter) {
				result.staleRejects++
				if result.staleRejects > 1 {
					// A duplicate ends the probe so an unbounded retry cannot
					// keep the synthetic clock from advancing.
					return false, errors.New("the fixture saw a duplicate stale append")
				}
			}
			if err != nil {
				return false, err
			}
			sprint5CheckFilterBytes(t, string(filterFixturePayload(t, screened)), credential, markerValue)
			result.numbered++
			return true, nil
		})
		if exposeDerivedCandidate {
			opts.Filter.NewText = func() runner.TextStream {
				return sprint5DerivedCandidateStream{filter.NewTextStream()}
			}
		}
		opts.Ready = make(chan struct{})
		opts.Refresh = filter.Refresh
		opts.Diagnostic = func(note string) { sprint5CheckFilterBytes(t, note, credential, markerValue) }
		opts.StopGroup = func(context.Context) error {
			result.stopped = true
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			if !result.stopped || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER {
				t.Error("the output failure did not report confirmed group exit with reason OTHER")
			}
			result.ended = true
			return nil
		}

		input := bufio.NewReaderSize(strings.NewReader(sprint5FilterText(credential)), 16)
		done := make(chan error, 1)
		go func() { done <- runner.RunOutput(ctx, input, opts) }()
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case result.err = <-done:
			result.returned = true
		default:
			// Stop the observation only after recording whether it finished
			// independently. Join the sender before returning the result.
			cancel()
			<-done
		}
		if result.staleRejects == 0 {
			t.Error("the replacement-marker registration did not invalidate the first append")
		}
	})
	return result
}

// sprint5DerivedCandidateStream exposes the derived piece before the stream's
// final safety check. The real append gate still screens every attempt.
type sprint5DerivedCandidateStream struct{ *TextStream }

func (s sprint5DerivedCandidateStream) ScreenOutput(raw []byte, final bool, prefix string, limit int) (string, int, string, error) {
	unlock := s.filter.lockSecrets()
	defer unlock()
	text, consumed, rest := s.filter.screenPrefix(raw, final, prefix, limit)
	return text, consumed, rest, nil
}
