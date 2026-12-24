package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/creack/pty"
)

const nativeFixtureQuestion = "Which fixture option should be selected?"

// nativeScreen draws the pinned program's prompt and question layouts in native-mode checks.
type nativeScreen struct {
	mu             sync.Mutex
	output         io.Writer
	terminal       *os.File
	cols, rows     int
	message, draft string
	dialog         bool
	// keys takes each key while the program's own permission dialog shows (native_hooks.go).
	keys chan byte
	stop func()
	// editorLog, when set, is native-editor-<session>.jsonl beside the stand-in, named by the
	// session that the program opened with. It receives one JSON line for each change of the
	// editor's text and for each submission, so that a check sees every key that reached the
	// editor, the owner's and the keeper's alike.
	editorLog string
}

// nativeEditorEntry is one line of the editor's log.
type nativeEditorEntry struct {
	Text      string `json:"text"`
	Submitted bool   `json:"submitted,omitempty"`
}

// logEditor appends one entry to the editor's log. d.mu is held.
func (d *nativeScreen) logEditor(text string, submitted bool) {
	if d.editorLog == "" {
		return
	}
	line, err := json.Marshal(nativeEditorEntry{Text: text, Submitted: submitted})
	if err != nil {
		return
	}
	if file, err := os.OpenFile(d.editorLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = file.Write(append(line, '\n'))
		_ = file.Close()
	}
}

func openNativeScreen(input io.Reader, output io.Writer) *nativeScreen {
	d := &nativeScreen{output: output, cols: 120, rows: 40, stop: func() {}}
	program, ok := input.(*os.File)
	if !ok {
		return d
	}
	d.terminal = program
	d.readSize()
	mode := exec.Command("/bin/stty", "raw", "-echo")
	mode.Stdin = program
	_ = mode.Run()
	resized := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(resized, syscall.SIGWINCH)
	d.stop = func() { signal.Stop(resized); close(done) }
	go func() {
		for {
			select {
			case <-resized:
				d.mu.Lock()
				d.readSize()
				d.draw(fmt.Sprintf("resize %dx%d", d.cols, d.rows))
				d.mu.Unlock()
			case <-done:
				return
			}
		}
	}()
	return d
}

func (d *nativeScreen) readSize() {
	if rows, cols, err := pty.Getsize(d.terminal); err == nil && cols > 0 && rows > 0 {
		d.cols, d.rows = cols, rows
	}
}

func (d *nativeScreen) draw(note string) {
	if d.dialog {
		fmt.Fprintf(d.output, "\x1b[2J\x1b[H%s\r\nWaiting for permission…\r\n☐ Fixture\r\n%s\r\n❯ 1. First\r\n   2. Second\r\nEnter to select · ↑/↓ to navigate · Esc to cancel", note, nativeFixtureQuestion)
		return
	}
	border := strings.Repeat("─", d.cols)
	draft := d.draft
	// This preview has one row. The full answer remains in the transcript and prompt record.
	// A wrapped preview would put the editor below the cursor fixed at row 3.
	preview := []rune(strings.Join(strings.Fields(note+" "+nativePastedLine(d.message)), " "))
	if len(preview) >= d.cols {
		preview = preview[:max(0, d.cols-1)]
	}
	fmt.Fprintf(d.output, "\x1b[2J\x1b[H%s\r\n%s\r\n❯ %s\r\n%s\r\n⏵⏵ auto mode on\x1b[3;%dH",
		// The answer's row is a sketch: an answer of several lines stays on its one row, so that
		// the editor keeps its place below it, and a pasted input is drawn as its first line.
		string(preview), border, draft, border, 3+utf8.RuneCountInString(draft))
}

// redraw draws the screen again with its message and the editor's draft.
func (d *nativeScreen) redraw() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.dialog {
		d.draw("")
	}
}

func (d *nativeScreen) show(message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.message = message
	d.draw("")
}

// ask shows the question dialog until answer returns the editor's answer.
func (d *nativeScreen) ask(answer func() (string, error)) error {
	d.mu.Lock()
	d.dialog = true
	d.draw("")
	d.mu.Unlock()
	_, err := answer()
	d.mu.Lock()
	d.dialog = false
	d.mu.Unlock()
	return err
}

// line reads the editor's keys up to a submission. It returns the text and whether any of it was
// pasted. A paste keeps its line breaks and turns a tab into four spaces; a typed tab is dropped,
// Ctrl+C erases the draft, and Ctrl+U one row of it, as in the pinned program (native_forms.go).
func (d *nativeScreen) line(reader *bufio.Reader) (string, bool, error) {
	var text strings.Builder
	pasting, pasted := false, false
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return "", false, err
		}
		d.mu.Lock()
		keys := d.keys
		d.mu.Unlock()
		if keys != nil {
			// The program's own permission dialog reads single keys, also Escape.
			keys <- b
			continue
		}
		if b == 0x1b {
			// A bracketed paste's marker, or an Escape, which the stand-in ignores.
			if next, err := reader.Peek(1); err == nil && next[0] == '[' {
				marker, err := reader.ReadString('~')
				if err != nil {
					return "", false, err
				}
				switch marker {
				case "[200~":
					pasting, pasted = true, true
				case "[201~":
					pasting = false
				}
			}
			continue
		}
		d.mu.Lock()
		switch {
		case (b == '\r' || b == '\n') && !pasting:
			d.draft = ""
			d.logEditor(text.String(), true)
			d.mu.Unlock()
			return text.String(), pasted, nil
		case b == '\r' || b == '\n':
			text.WriteByte('\n')
		case b == '\t':
			if pasting {
				text.WriteString("    ")
			}
		case b == 0x03:
			text.Reset()
			pasted = false
		case b == 0x15:
			// Ctrl+U erases the row before the cursor, or the line break before an empty row.
			current := text.String()
			if strings.HasSuffix(current, "\n") {
				current = current[:len(current)-1]
			} else {
				current = current[:strings.LastIndexByte(current, '\n')+1]
			}
			text.Reset()
			text.WriteString(current)
		case b == '\b' || b == 0x7f:
			current := text.String()
			_, size := utf8.DecodeLastRuneInString(current)
			text.Reset()
			text.WriteString(current[:len(current)-size])
		default:
			text.WriteByte(b)
		}
		if utf8.ValidString(text.String()) {
			d.draft = nativeDraftView(text.String())
			d.draw("")
			d.logEditor(text.String(), false)
		}
		d.mu.Unlock()
	}
}

// nativePastedLine draws a text of several lines on one line of the screen, as the pinned program
// draws a pasted input, so that a long first input does not move the input box. A text of one line
// is drawn as it is.
func nativePastedLine(text string) string {
	first, rest, several := strings.Cut(text, "\n")
	if !several {
		return text
	}
	return fmt.Sprintf("%s [Pasted text +%d lines]", strings.TrimSpace(first), strings.Count(rest, "\n")+1)
}
