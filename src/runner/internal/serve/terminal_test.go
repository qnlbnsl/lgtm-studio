package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// TestMain runs the keeper of a terminal when the terminals start this test program with the
// keeper's role, as the client program does.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == terminal.KeeperRole {
		os.Exit(terminal.KeeperMain())
	}
	os.Exit(m.Run())
}

// serveTerminals serves one stream with the terminals of a workspace, and opens it.
func serveTerminals(t *testing.T, workspace string, manager *terminal.Manager) *fakeStream {
	t.Helper()
	server := New(Options{Locator: checkout.Locator{Workspace: workspace}, Idle: 5 * time.Second, Terminals: manager})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ctx, stream)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	if stream.next(t).GetOpen() == nil {
		t.Fatal("the first frame is not ServeOpen")
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	return stream
}

// terminalOutput reads the frames of a terminal call until its output holds want, and credits each
// chunk. It returns the output and the end of the call when one came first.
func terminalOutput(t *testing.T, stream *fakeStream, id, want string) (string, *linkv1.CallEnd) {
	t.Helper()
	var seen strings.Builder
	var next uint64
	deadline := time.After(10 * time.Second)
	for {
		select {
		case frame := <-stream.up:
			if chunk := frame.GetBytes(); chunk != nil && chunk.GetCallId() == id {
				if chunk.GetOffset() < next {
					t.Fatalf("output at %d after %d", chunk.GetOffset(), next)
				}
				next = chunk.GetOffset() + uint64(len(chunk.GetData()))
				seen.Write(chunk.GetData())
				stream.credit(id, 1)
			}
			if end := frame.GetEnd(); end != nil && end.GetCallId() == id {
				return seen.String(), end
			}
			if want != "" && strings.Contains(seen.String(), want) {
				return seen.String(), nil
			}
		case <-deadline:
			t.Fatalf("no %q in the output %q", want, seen.String())
		}
	}
}

func input(stream *fakeStream, id string, offset uint64, text string) {
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: offset, Data: []byte(text)}}}
}

// TestTerminalCallsCarryAShell checks the client's half of the terminal calls: an open in the
// workspace folder answers its offsets and carries input and output, a resize is answered, a new
// stream attaches the same shell with its kept output, the shell's end is a CallEnd with its exit
// code, and a call for a terminal that the client does not hold gets NOT_FOUND.
func TestTerminalCallsCarryAShell(t *testing.T) {
	t.Parallel()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manager := terminal.NewManager(terminal.Options{
		StateDir: t.TempDir(), Helper: helper, ClientWait: time.Minute,
		Env: []string{"SHELL=/bin/sh", "HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "PS1=$ "},
	})
	t.Cleanup(func() { _ = manager.Close(context.Background(), "term-1") })
	stream := serveTerminals(t, workspace, manager)

	stream.call(&linkv1.MachineCall{CallId: callID(1), Kind: &linkv1.MachineCall_OpenTerminal{OpenTerminal: &linkv1.OpenTerminal{
		TerminalId: "term-1", Cwd: filepath.Join(workspace, "elsewhere"), Cols: 80, Rows: 24,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}}}})
	if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("an open in an unknown folder got %v", refusal)
	}

	// A shell starts only in the folder that the call names (issues 1718 and 2033): a call without a
	// target, or whose attached folder is not a Git repository, is refused with the client's
	// sentence, apart from a missing folder. The workspace opens only with the workspace target,
	// and that target opens no other folder.
	other := strings.Repeat("0", 40)
	workspaceTarget := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE}
	for i, c := range []struct {
		cwd      string
		target   *linkv1.FolderTarget
		kind     linkv1.CallErrorKind
		sentence string
	}{
		{workspace, nil, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, folders.ErrNoTarget.Error()},
		{t.TempDir(), &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, RootCommits: []string{other}},
			linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED, folders.NotGitRepositorySentence},
		{workspace, &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
			linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailTerminalFolder},
		{t.TempDir(), workspaceTarget, linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailTerminalFolder},
	} {
		stream.call(&linkv1.MachineCall{CallId: callID(10 + i), Kind: &linkv1.MachineCall_OpenTerminal{OpenTerminal: &linkv1.OpenTerminal{
			TerminalId: "term-1", Cwd: c.cwd, Cols: 80, Rows: 24, FolderTarget: c.target}}})
		if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != c.kind || refusal.GetDetail() != c.sentence {
			t.Fatalf("an open in %s with the target %v got %v, want %s with %q", c.cwd, c.target, refusal, c.kind, c.sentence)
		}
	}

	open := callID(2)
	stream.call(&linkv1.MachineCall{CallId: open, Kind: &linkv1.MachineCall_OpenTerminal{OpenTerminal: &linkv1.OpenTerminal{
		TerminalId: "term-1", Cwd: workspace, Cols: 80, Rows: 24, FolderTarget: workspaceTarget}}})
	if opened := stream.next(t).GetReply().GetOpenTerminal(); opened == nil || opened.GetOldestOffset() != 0 {
		t.Fatalf("the open was answered with %v", opened)
	}
	input(stream, open, 0, "echo hi-$((6*7)) in $(pwd)\n")
	terminalOutput(t, stream, open, "hi-42 in "+workspace)

	stream.call(&linkv1.MachineCall{CallId: callID(3), Kind: &linkv1.MachineCall_ResizeTerminal{ResizeTerminal: &linkv1.ResizeTerminal{
		TerminalId: "term-1", Cols: 120, Rows: 40}}})
	stream.call(&linkv1.MachineCall{CallId: callID(4), Kind: &linkv1.MachineCall_ResizeTerminal{ResizeTerminal: &linkv1.ResizeTerminal{
		TerminalId: "term-1", Cols: 120, Rows: 4}}})
	answers := map[string]*linkv1.CallReply{}
	for len(answers) < 2 {
		frame := <-stream.up
		if answer := frame.GetReply(); answer != nil {
			answers[answer.GetCallId()] = answer
		} else if chunk := frame.GetBytes(); chunk != nil {
			stream.credit(chunk.GetCallId(), 1)
		}
	}
	if answers[callID(3)].GetResizeTerminal() == nil {
		t.Fatalf("the resize was answered with %v", answers[callID(3)])
	}
	if answers[callID(4)].GetError().GetDetail() != "The terminal size is not valid." {
		t.Fatalf("a resize to 4 rows was answered with %v", answers[callID(4)])
	}
	input(stream, open, 27, "stty size\n")
	terminalOutput(t, stream, open, "40 120")

	// A new stream attaches the same shell, with the output that it kept.
	again := serveTerminals(t, workspace, manager)
	attach := callID(5)
	again.call(&linkv1.MachineCall{CallId: attach, Kind: &linkv1.MachineCall_AttachTerminal{AttachTerminal: &linkv1.AttachTerminal{
		TerminalId: "term-1", Offset: 0}}})
	if attached := again.next(t).GetReply().GetAttachTerminal(); attached == nil || attached.GetNextOffset() == 0 {
		t.Fatalf("the attach was answered with %v", attached)
	}
	terminalOutput(t, again, attach, "hi-42")
	input(again, attach, 0, "exit 4\n")
	_, end := terminalOutput(t, again, attach, "")
	if end.GetError() != nil || end.ExitCode == nil || end.GetExitCode() != 4 {
		t.Fatalf("the shell's end is %v, want exit code 4", end)
	}

	deadline := time.Now().Add(10 * time.Second)
	for n := 6; ; n++ {
		again.call(&linkv1.MachineCall{CallId: callID(n), Kind: &linkv1.MachineCall_AttachTerminal{AttachTerminal: &linkv1.AttachTerminal{
			TerminalId: "term-1"}}})
		refusal := again.next(t).GetReply().GetError()
		if refusal.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("an ended terminal is still attached: %v", refusal)
		}
		time.Sleep(100 * time.Millisecond)
	}
	again.call(&linkv1.MachineCall{CallId: callID(99), Kind: &linkv1.MachineCall_CloseTerminal{CloseTerminal: &linkv1.CloseTerminal{TerminalId: "term-1"}}})
	if refusal := again.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("a close of an ended terminal got %v", refusal)
	}
}
