package link

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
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

func TestSprint5OutgoingSecrets(t *testing.T) {
	connection := strings.Join([]string{"planted", "connection", "fixture", "value"}, "-")
	credential := strings.Join([]string{"planted", "credential", "fixture", "value"}, "-")

	t.Run("timer keeps the split credential suffix", func(t *testing.T) {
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
