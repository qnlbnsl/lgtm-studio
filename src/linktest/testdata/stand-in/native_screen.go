package main

import (
	"bufio"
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
	stop           func()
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
	draft := nativePastedLine(d.draft)
	fmt.Fprintf(d.output, "\x1b[2J\x1b[H%s\r\n%s\r\n❯ %s\r\n%s\r\n⏵⏵ auto mode on\x1b[3;%dH",
		strings.TrimSpace(note+" "+nativePastedLine(d.message)), border, draft, border, 3+utf8.RuneCountInString(draft))
}

func (d *nativeScreen) show(message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.message = message
	d.draw("")
}

func (d *nativeScreen) ask(reader *bufio.Reader) error {
	d.mu.Lock()
	d.dialog = true
	d.draw("")
	d.mu.Unlock()
	_, err := d.line(reader)
	d.mu.Lock()
	d.dialog = false
	d.mu.Unlock()
	return err
}

func (d *nativeScreen) line(reader *bufio.Reader) (string, error) {
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		d.mu.Lock()
		switch b {
		case '\r', '\n':
			reply := d.draft
			d.draft = ""
			d.mu.Unlock()
			return reply, nil
		case 0x15:
			d.draft = ""
		case '\b', 0x7f:
			_, size := utf8.DecodeLastRuneInString(d.draft)
			d.draft = d.draft[:len(d.draft)-size]
		default:
			d.draft += string([]byte{b})
			if strings.HasSuffix(d.draft, nativePasteStart) {
				d.mu.Unlock()
				rest, err := nativePaste(reader)
				d.mu.Lock()
				d.draft += rest
				if err != nil {
					d.mu.Unlock()
					return "", err
				}
			}
		}
		if utf8.ValidString(d.draft) {
			d.draw("")
		}
		d.mu.Unlock()
	}
}

// The markers of a bracketed paste, in which the keeper types an input of several lines.
const nativePasteStart, nativePasteEnd = "\x1b[200~", "\x1b[201~"

// nativePaste reads the rest of a bracketed paste after its start marker, through its end marker,
// so that the lines of one pasted input stay one input: a line end inside the paste does not
// submit it, as in the pinned program. The Enter after the paste submits the whole input.
func nativePaste(reader *bufio.Reader) (string, error) {
	var pasted strings.Builder
	for !strings.HasSuffix(pasted.String(), nativePasteEnd) {
		b, err := reader.ReadByte()
		if err != nil {
			return pasted.String(), err
		}
		pasted.WriteByte(b)
	}
	return pasted.String(), nil
}

// nativePastedLine draws a text of several lines on one line of the screen, as the pinned program
// draws a pasted input, so that a long first input does not move the input box. A text of one line
// is drawn as it is.
func nativePastedLine(text string) string {
	plain := strings.NewReplacer(nativePasteStart, "", nativePasteEnd, "").Replace(text)
	first, rest, several := strings.Cut(plain, "\n")
	if !several {
		return text
	}
	return fmt.Sprintf("%s [Pasted text +%d lines]", strings.TrimSpace(first), strings.Count(rest, "\n")+1)
}
