package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of item C6-3: tool calls carry a kind, a preview and their whole output.
// They read real ACP frames, so they need the decoder to hand the output fields of a
// tool update to toolDetail.

// runToolFrames runs a script of ACP frames through the output of a session's turn, as the
// session reader does, and returns every numbered output.
func runToolFrames(t *testing.T, secret, script string) []*linkv1.ThreadOutput {
	t.Helper()
	var rows []*linkv1.ThreadOutput
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var recorded outputEventRecorder
		var peak int
		opts := outputFixtureOptions(&recorded)
		opts.lifetime = ctx
		opts.Filter.NewText = func() TextStream { return &outputMaskStream{value: secret} }
		opts.Diagnostic = func(note string) { t.Errorf("the tool frames produced the diagnostic %q", note) }
		opts.Credit = func(credit int) { peak = max(peak, credit) }
		out := newACPTurnOutput(opts)
		reader := bufio.NewReaderSize(strings.NewReader(script), acpReaderSize)
		var err error
		for err == nil {
			err = decodeACPFrame(out.readCtx, reader, outputSession, out.sink)
		}
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the tool frames ended the reader with %v", err)
		}
		if err := out.finish(io.EOF); err != nil {
			t.Fatalf("the tool frames ended the output with %v", err)
		}
		if peak > outputBudget {
			t.Errorf("the tool frames charged %d bytes, beyond the budget of %d", peak, outputBudget)
		}
		for _, event := range recorded.snapshot() {
			rows = append(rows, event.GetThreadOutput())
		}
	})
	return rows
}

// toolRows splits the outputs of one call into its revisions and the text of its whole output.
func toolRows(t *testing.T, rows []*linkv1.ThreadOutput) (revisions []*linkv1.OutputTool, whole string) {
	t.Helper()
	if len(rows) == 0 || rows[0].GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS {
		t.Fatal("the first output of a call is not the revision that binds its item")
	}
	item := rows[0].GetItemId()
	var text strings.Builder
	for i, row := range rows {
		requireOutputIdentity(t, row)
		if row.GetItemId() != item {
			t.Fatalf("output %d left the item of its call", i)
		}
		switch row.GetKind() {
		case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS:
			revisions = append(revisions, row.GetTool())
		case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT:
			piece := row.GetToolOutput()
			if piece == nil || piece.GetText() == "" || len(piece.GetText()) > maxOutputPiece ||
				!utf8.ValidString(piece.GetText()) || int(piece.GetPosition()) != text.Len() {
				t.Fatalf("piece %d is empty, too long, broken or not at the end of the earlier pieces", i)
			}
			if last := revisions[len(revisions)-1].GetStatus(); last == linkv1.ToolStatus_TOOL_STATUS_COMPLETED ||
				last == linkv1.ToolStatus_TOOL_STATUS_FAILED {
				t.Fatalf("piece %d followed the revision that ended the call", i)
			}
			text.WriteString(piece.GetText())
		default:
			t.Fatalf("output %d has the kind %s", i, row.GetKind())
		}
	}
	for i, revision := range revisions {
		if revision.GetRevision() != uint64(i+1) || len(revision.GetPreview()) > toolPreviewLimit ||
			!utf8.ValidString(revision.GetPreview()) {
			t.Fatalf("revision %d is out of order or has a preview beyond 2,048 bytes", i+1)
		}
	}
	return revisions, text.String()
}

func toolUpdateFrame(fields string) string { return outputUpdate("{" + fields + "}") }

func textContent(text string) string {
	return `"content":[{"type":"content","content":{"type":"text","text":` + outputJSON(text) + `}}]`
}

// TestSprint6CommandWholeOutput is check M6 at the runner: a command with 300 kibibytes
// of output that holds a planted secret.
func TestSprint6CommandWholeOutput(t *testing.T) {
	t.Parallel()
	const secret = "planted-secret-c6-3"
	var output strings.Builder
	for line := 0; output.Len() < 300<<10; line++ {
		fmt.Fprintf(&output, "line %05d of the test run, with some words after it\n", line)
		if line == 2500 {
			output.WriteString("the token is " + secret + " and must not leave\n")
		}
	}
	// Review of the sprint 6 integration, finding 3: the frames are those of the pinned Claude Code
	// adapter 0.113.0 for a Bash call under the declaration of TestSprint6TerminalDeclaration, in
	// the adapter's field order (renderer.ts, toolCall and result). The start shows a terminal and
	// keeps the description in _meta.jetbrains.air.commandTitle. The result sends the output on the
	// terminal channel in an update of its own, without a status, before the update that ends the
	// call. No Markdown fence and no description reach the whole output.
	script := toolUpdateFrame(`"_meta":{"claudeCode":{"toolName":"Bash"},"jetbrains":{"air":{"version":1,`+
		`"commandTitle":"Run the tests"}},"terminal_info":{"terminal_id":"call-1"}},"toolCallId":"call-1",`+
		`"sessionUpdate":"tool_call","name":"Bash","rawInput":{"command":"make test","description":"Run the tests"},`+
		`"status":"pending","title":"make test","kind":"execute","content":[{"type":"terminal","terminalId":"call-1"}]`) +
		toolUpdateFrame(`"_meta":{"terminal_output_delta":{"terminal_id":"call-1","data":`+outputJSON(output.String())+
			`}},"toolCallId":"call-1","sessionUpdate":"tool_call_update"`) +
		toolUpdateFrame(`"_meta":{"claudeCode":{"toolName":"Bash"},"terminal_exit":{"terminal_id":"call-1","exit_code":0,`+
			`"signal":null}},"toolCallId":"call-1","sessionUpdate":"tool_call_update","status":"completed"`)
	revisions, whole := toolRows(t, runToolFrames(t, secret, script))

	want := strings.ReplaceAll(output.String(), secret, "[redacted]")
	if whole != want {
		t.Fatalf("the whole output has %d bytes and differs from the %d filtered bytes of the command", len(whole), len(want))
	}
	if strings.Contains(whole, secret) {
		t.Fatal("the whole output carries the planted secret")
	}
	if len(revisions) != 2 {
		t.Fatalf("the command has %d revisions, want 2", len(revisions))
	}
	// The frame that ends the call names no command line, so the preview keeps the command line
	// that the first frame named.
	first, last := revisions[0], revisions[1]
	if first.GetKind() != linkv1.ToolKind_TOOL_KIND_EXECUTE || first.GetPreview() != "make test" || first.GetOutputBytes() != 0 {
		t.Errorf("the first revision has the kind %s, the preview %q and %d bytes", first.GetKind(), first.GetPreview(), first.GetOutputBytes())
	}
	lines := strings.Split(strings.TrimSuffix(want, "\n"), "\n")
	wantPreview := "make test\n" + strings.Join(lines[len(lines)-8:], "\n")
	if last.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || last.GetKind() != linkv1.ToolKind_TOOL_KIND_EXECUTE ||
		last.GetOutputBytes() != uint64(len(want)) || last.GetOutputCut() || last.GetPreview() != wantPreview {
		t.Errorf("the last revision has the status %s, the kind %s, %d bytes, cut %v and the preview %q",
			last.GetStatus(), last.GetKind(), last.GetOutputBytes(), last.GetOutputCut(), last.GetPreview())
	}
}

// TestSprint6CodexCommandOutput is review finding 2 of the sprint 6 integration: the whole output of
// a shell command of the pinned Codex adapter 2.12.1. Under the declaration of
// TestSprint6TerminalDeclaration the adapter follows AIR's tool call contract and streams the
// output as pieces on the terminal channel, in updates without a status (AcpToolCallRenderer.ts,
// CommandReporter.ts). The frames keep the adapter's field order: sessionUpdate first and _meta
// last, and data before terminal_id. The start report leaves out name, which the command's source
// decides.
func TestSprint6CodexCommandOutput(t *testing.T) {
	t.Parallel()
	pieces := []string{"go: downloading a v1\ngo: downloading b v1\ncompiling 3 packages\n", "ok  \tpkg/a\t0.4s\nok  \tpk", "g/b\t1.2s\n", "",
		"--- FAIL: TestC (0.00s)\n    c_test.go:9: wrong\n", "FAIL\tpkg/c\t0.1s\n", "exit status 1"}
	script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"call-7","kind":"execute","title":"go test ./...",` +
		`"status":"in_progress","content":[{"type":"terminal","terminalId":"call-7"}],` +
		`"rawInput":{"command":"go test ./...","cwd":"/work"},"_meta":{"terminal_info":{"cwd":"/work","terminal_id":"call-7"}}`)
	for _, piece := range pieces {
		script += toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"call-7",` +
			`"_meta":{"terminal_output_delta":{"data":` + outputJSON(piece) + `,"terminal_id":"call-7"}}`)
	}
	script += toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"call-7","status":"failed",` +
		`"_meta":{"terminal_exit":{"exit_code":1,"signal":null,"terminal_id":"call-7"}}`)
	revisions, whole := toolRows(t, runToolFrames(t, "", script))

	want := strings.Join(pieces, "")
	if whole != want {
		t.Fatalf("the whole output is %q, want the %d bytes that the command printed", whole, len(want))
	}
	if len(revisions) != 2 {
		t.Fatalf("the command has %d revisions, want 2", len(revisions))
	}
	first, last := revisions[0], revisions[1]
	if first.GetKind() != linkv1.ToolKind_TOOL_KIND_EXECUTE || first.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS ||
		first.GetPreview() != "go test ./..." {
		t.Errorf("the first revision has the kind %s, the status %s and the preview %q", first.GetKind(), first.GetStatus(), first.GetPreview())
	}
	lines := strings.Split(want, "\n")
	wantPreview := "go test ./...\n" + strings.Join(lines[len(lines)-8:], "\n")
	if last.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_FAILED || last.GetOutputBytes() != uint64(len(want)) ||
		last.GetOutputCut() || last.GetPreview() != wantPreview {
		t.Errorf("the last revision has the status %s, %d bytes, cut %v and the preview %q",
			last.GetStatus(), last.GetOutputBytes(), last.GetOutputCut(), last.GetPreview())
	}
}

// acpTerminalCapabilities is the clientCapabilities of initialize that the replays of
// TestSprint6CommandWholeOutput and TestSprint6CodexCommandOutput assume. JetBrains AIR's
// extension with sessionFailure makes both pinned adapters follow AIR's tool call contract.
// terminal_output_delta gives a command's output a channel of its own: without it, Codex 2.12.1
// sends an AIR client no output of a shell command at all, and Claude Code 0.113.0 sends the
// command's description and a Markdown console block as content. The capability of a form
// elicitation lets a harness ask the owner a question (item s1-perm-C2). The capability
// session.compaction changes only how a compaction is reported (item s2-extras-C1).
var acpTerminalCapabilities = acpFields{
	"elicitation": acpFields{"form": acpFields{}},
	"session":     acpFields{"compaction": acpFields{}},
	"_meta": acpFields{
		"terminal_output_delta": true,
		"jetbrains":             acpFields{"air": acpFields{"version": 1, "capabilities": []string{"sessionFailure"}}},
	},
}

// TestSprint6TerminalDeclaration checks that the runner declares acpTerminalCapabilities to both
// harnesses, so that the replayed frames are the ones that the pinned adapters send.
func TestSprint6TerminalDeclaration(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, harness := range []string{"", codexHarness} {
		f := build.start(t, acpScript{}.
			expect("initialize", acpFields{"protocolVersion": 1, "clientCapabilities": acpTerminalCapabilities}).
			reply(acpFields{"protocolVersion": 1, "agentInfo": acpFields{"name": "scripted-agent", "version": "fixture"}}).
			expect("session/new", nil).reply(acpFields{"sessionId": acpFixtureSession}))
		session, err := openHarnessSession(f.ctx, f.guard, f.dir, harness, "")
		if err != nil || session == nil {
			t.Fatalf("the runner did not declare the terminal channel to the harness %q", harness)
		}
	}
}

// TestSprint6WholeOutputCut keeps the first mebibyte of a longer output and says that it was cut.
func TestSprint6WholeOutputCut(t *testing.T) {
	t.Parallel()
	line := strings.Repeat("r", 99) + "\n"
	output := strings.Repeat(line, toolOutputLimit/len(line)+20)
	script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Read big.log","kind":"read",`+
		`"status":"in_progress","locations":[{"path":"/work/big.log","line":1}]`) +
		toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"completed",`+textContent(output))
	revisions, whole := toolRows(t, runToolFrames(t, "", script))
	if whole != output[:toolOutputLimit] {
		t.Fatalf("the cut output has %d bytes, want the first %d bytes of the output", len(whole), toolOutputLimit)
	}
	last := revisions[len(revisions)-1]
	wantPreview := "/work/big.log\n" + strings.TrimSuffix(strings.Repeat(line, 8), "\n")
	if !last.GetOutputCut() || last.GetOutputBytes() != toolOutputLimit || last.GetKind() != linkv1.ToolKind_TOOL_KIND_READ ||
		last.GetPreview() != wantPreview {
		t.Errorf("the last revision has %d bytes, cut %v, the kind %s and the preview %q",
			last.GetOutputBytes(), last.GetOutputCut(), last.GetKind(), last.GetPreview())
	}
}

// TestSprint6ChangeAsUnifiedDiff sends a change as a unified diff and previews its path and first lines.
func TestSprint6ChangeAsUnifiedDiff(t *testing.T) {
	t.Parallel()
	change := `"content":[{"type":"diff","path":"/work/a.go","oldText":"a\nb\nc\nd\ne\nf\ng\n","newText":"a\nb\nc\nd\nE\nf\ng\nh"}]`
	script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"call-3","title":"Edit a.go","kind":"edit",`+
		`"status":"pending",`+change+`,"locations":[{"path":"/work/a.go"}]`) +
		toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"call-3","status":"completed"`)
	revisions, whole := toolRows(t, runToolFrames(t, "", script))
	// The hunk replaces the lines between the common first and last lines, with three lines of context.
	const want = "--- /work/a.go\n+++ /work/a.go\n@@ -2,6 +2,7 @@\n b\n c\n d\n-e\n-f\n-g\n+E\n+f\n+g\n+h\n" +
		"\\ No newline at end of file\n"
	if whole != want {
		t.Fatalf("the change was sent as %q, want %q", whole, want)
	}
	last := revisions[len(revisions)-1]
	wantPreview := "/work/a.go\n" + strings.Join(strings.Split(want, "\n")[2:14], "\n")
	if last.GetStatus() != linkv1.ToolStatus_TOOL_STATUS_COMPLETED || last.GetKind() != linkv1.ToolKind_TOOL_KIND_EDIT ||
		last.GetPreview() != wantPreview || last.GetOutputBytes() != uint64(len(want)) {
		t.Errorf("the last revision has the status %s, the kind %s, %d bytes and the preview %q",
			last.GetStatus(), last.GetKind(), last.GetOutputBytes(), last.GetPreview())
	}
}

// TestSprint6LongChangeLineByLine sends a change beyond the hold as its header and its lines.
func TestSprint6LongChangeLineByLine(t *testing.T) {
	t.Parallel()
	old := strings.Repeat("old line of the file\n", 300)
	newer := strings.Repeat("new line of the file\n", 300) + "last"
	script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"call-4","title":"Write b.txt","kind":"edit","status":"in_progress",` +
		`"content":[{"type":"diff","path":"/work/b.txt","oldText":` + outputJSON(old) + `,"newText":` + outputJSON(newer) + `}]`)
	_, whole := toolRows(t, runToolFrames(t, "", script))
	// A change too long to hold is sent line by line, and each line is a hunk of its own, so the
	// output stays a unified diff.
	var want strings.Builder
	want.WriteString("--- /work/b.txt\n+++ /work/b.txt\n")
	oldLines := strings.Split(strings.TrimSuffix(old, "\n"), "\n")
	for i, line := range oldLines {
		fmt.Fprintf(&want, "@@ -%d,1 +0,0 @@\n-%s\n", i+1, line)
	}
	for i, line := range strings.Split(newer, "\n") {
		fmt.Fprintf(&want, "@@ -%d,0 +%d,1 @@\n+%s\n", len(oldLines), i+1, line)
	}
	want.WriteString("\\ No newline at end of file\n")
	if whole != want.String() {
		t.Fatalf("the long change was sent as %d bytes, want its %d bytes as one-line hunks:\n%.400s", len(whole), want.Len(), whole)
	}
}
