package terminal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

func TestAgentAttachmentStartsWithTheCurrentScreen(t *testing.T) {
	// Serial. This case changes the process environment.
	state := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", os.TempDir())
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	seen := make(chan struct{}, 1)
	host, err := ServeAgent(AgentOptions{ID: "screen", Agent: "agent", Records: RecordsFolder(state),
		Folder: state, Master: master, Observe: func([]byte) {
			select {
			case seen <- struct{}{}:
			default:
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer host.End(0)
	if _, err := program.Write([]byte("obsolete\x1b[2J\x1b[Hcurrent")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	case <-time.After(3 * time.Second):
		t.Fatal("the keeper did not read the screen")
	}
	page, err := NewManager(Options{StateDir: state}).Attach(context.Background(), "screen", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	for {
		chunk, err := page.Receive()
		if err != nil {
			t.Fatal(err)
		}
		if len(chunk.Data) == 0 {
			continue
		}
		if got := string(chunk.Data); !strings.Contains(got, "current") || strings.Contains(got, "obsolete") {
			t.Fatalf("initial replay = %q", got)
		}
		break
	}
	if _, err := program.Write([]byte("live")); err != nil {
		t.Fatal(err)
	}
	read(page).until(t, "live")
}

func TestAgentSubmitsOnlyAfterTheOwnersDraftClears(t *testing.T) {
	// Serial. This case changes the process environment.
	state := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", os.TempDir())
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	seen := make(chan struct{}, 8)
	host, err := ServeAgent(AgentOptions{ID: "input", Agent: "agent", Records: RecordsFolder(state),
		Folder: state, Master: master, Rules: screen.ForHarness("claude"),
		Observe: func([]byte) { seen <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer host.End(0)
	// Disable the line discipline's echo. This stand-in draws each editor update explicitly.
	cmd := exec.Command("stty", "-echo")
	cmd.Stdin = program
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	draw := func(draft string, col int) {
		t.Helper()
		border := strings.Repeat("─", 30)
		_, err := fmt.Fprintf(program, "\x1b[2J\x1b[H%s\r\n❯ %s\r\n%s\r\n⏵⏵ auto mode on\x1b[2;%dH", border, draft, border, col)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-seen:
		case <-time.After(3 * time.Second):
			t.Fatal("the keeper did not read the screen")
		}
	}
	try := func(want bool) {
		t.Helper()
		written, _, err := host.SubmitIfEmpty(func(int) []byte { return []byte("queued") }, func() bool { return true }, func() error { return nil }, 0)
		// An empty editor counts on two readings at least screen.Settle apart.
		for deadline := time.Now().Add(time.Second); want && !written && err == nil && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
			written, _, err = host.SubmitIfEmpty(func(int) []byte { return []byte("queued") }, func() bool { return true }, func() error { return nil }, 0)
		}
		if written != want || err != nil {
			t.Fatalf("submitted = %v, err = %v, want %v", written, err, want)
		}
	}
	draw("", 3)
	host.k.input([]byte("draft"))
	try(false)
	draw("draft", 8)
	try(false)
	host.k.input([]byte("\x15"))
	draw("", 3)
	host.k.input([]byte(" "))
	draw(" ", 4)
	host.k.input([]byte("\x01"))
	draw(" ", 4)
	// Claude draws one blank cursor cell at the start of a one-space draft, just as it does
	// for an empty editor. Moving the cursor must not make that draft available for typing.
	draw(" ", 3)
	try(false)
	host.k.input([]byte("\x0b"))
	draw("", 3)
	try(true)
	if got := readFrom(t, program, "queued"); strings.Contains(got, "draft") || !strings.Contains(got, "queued") {
		t.Fatalf("the submitted line was %q", got)
	}
}

func TestOnlyTerminalReportsLeaveTheDraftCheckToTheScreen(t *testing.T) {
	t.Parallel()
	for data, want := range map[string]bool{
		// Keys that the page gathered into one write still hold the owner's text.
		"\x1b[Dabcm":   true,
		"\x1b[Itext c": true,
		"\x1b[A":       true,
		"draft":        true,
		// Mouse and focus reports, answers of the terminal, and Shift+Tab add no text, alone or
		// gathered into one write.
		"\x1b[<35;10;20M\x1b[<35;11;20M": false,
		"\x1b[<0;10;20M\x1b[<0;10;20m":   false,
		"\x1b[I":                         false,
		"\x1b[12;40R":                    false,
		"\x1b[?2026;2$y":                 false,
		"\x1b[Z":                         false,
		"":                               false,
	} {
		if got := mayAddDraft([]byte(data)); got != want {
			t.Errorf("mayAddDraft(%q) = %v, want %v", data, got, want)
		}
	}
}
