package serve

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
)

func TestTerminalContextUsesCallCreditWithoutOutputOffsets(t *testing.T) {
	t.Parallel()
	stream := newFakeStream()
	c := &call{
		id: callID(1), ctx: t.Context(), window: 3,
		session: &session{server: New(Options{Screen: func(label []byte) ([]byte, error) {
			if string(label) == "fixture-secret" {
				return []byte("[redacted]"), nil
			}
			return label, nil
		}}), stream: stream},
	}
	snapshot := terminal.ShellContext{Sequence: 9, Directory: "/test/worktree", Branch: "main", Command: "sleep"}
	if err := sendTerminalEvent(c, terminal.Event{Context: &snapshot}); err != nil {
		t.Fatal(err)
	}
	report := stream.next(t).GetTerminalContext()
	if report == nil || report.GetCallId() != c.id || report.GetSequence() != 9 ||
		report.GetDirectory() != snapshot.Directory || report.GetBranch() != "main" || report.GetCommand() != "sleep" {
		t.Fatalf("sent context = %v", report)
	}
	snapshot.Command = "fixture-secret"
	snapshot.Sequence++
	if err := sendTerminalEvent(c, terminal.Event{Context: &snapshot}); err != nil {
		t.Fatal(err)
	}
	if screened := stream.next(t).GetTerminalContext(); screened == nil || screened.GetCommand() != "" || screened.GetSequence() != 10 {
		t.Fatalf("screened context = %v", screened)
	}
	if err := sendTerminalEvent(c, terminal.Event{Offset: 17, Data: []byte("output")}); err != nil {
		t.Fatal(err)
	}
	output := stream.next(t).GetBytes()
	if output.GetOffset() != 17 || string(output.GetData()) != "output" || c.window != 0 {
		t.Fatalf("sent output = %v, with %d remaining credits", output, c.window)
	}
}
