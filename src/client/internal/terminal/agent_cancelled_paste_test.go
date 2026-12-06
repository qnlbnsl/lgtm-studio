package terminal

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestAgentHoldsReturnUntilTheAbandonedPasteIsErased(t *testing.T) {
	for _, redraw := range []bool{true, false} {
		name := "without confirmation"
		if redraw {
			name = "with an empty redraw"
		}
		t.Run(name, func(t *testing.T) {
			master, program, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			defer program.Close()
			raw := exec.Command("stty", "raw", "-echo")
			raw.Stdin = program
			if err := raw.Run(); err != nil {
				t.Fatal(err)
			}
			read := make(chan string, 16)
			go func() {
				defer close(read)
				var buffer [128]byte
				for {
					n, err := program.Read(buffer[:])
					if n > 0 {
						read <- string(buffer[:n])
					}
					if err != nil {
						return
					}
				}
			}()
			readThrough := func(want string) string {
				t.Helper()
				deadline := time.After(2 * time.Second)
				var got strings.Builder
				for !strings.Contains(got.String(), want) {
					select {
					case part, ok := <-read:
						if !ok {
							t.Fatalf("The program closed after reading %q, waiting for %q.", got.String(), want)
						}
						got.WriteString(part)
					case <-deadline:
						t.Fatalf("The program read %q, waiting for %q.", got.String(), want)
					}
				}
				return got.String()
			}
			a := reviewAgentTerminal()
			h := &AgentHost{k: &keeper{agent: a, master: master}}
			quietEditor(a)
			draw := func(data []byte) {
				h.k.mu.Lock()
				defer h.k.mu.Unlock()
				a.keep(data)
			}
			abandoned := errors.New("the prompt was cancelled")
			decide := make(chan struct{})
			defer func() {
				select {
				case <-decide:
				default:
					close(decide)
				}
			}()
			result := make(chan error, 1)
			const draft = "cancelled draft "
			const paste = "\x1b[200~" + draft + "\x1b[201~"
			go func() {
				_, hold, err := h.SubmitIfEmpty(func(int) []byte { return []byte(paste) },
					func() bool { return true }, func() error { <-decide; return abandoned }, time.Minute)
				hold.Release()
				result <- err
			}()
			readThrough(paste)
			draw([]byte("\x1b[2;3H" + draft))
			keysWritten := make(chan struct{})
			go func() {
				h.k.input([]byte("\rowner"))
				close(keysWritten)
			}()
			close(decide)
			if got := readThrough("\x15"); got != "\x15" {
				t.Fatalf("The program received %q when it should have received only the erasure.", got)
			}
			select {
			case got := <-read:
				t.Fatalf("The program received %q before drawing an empty editor.", got)
			case <-time.After(30 * time.Millisecond):
			}
			if redraw {
				draw(reviewEmptyEditor())
			}
			if err := <-result; !errors.Is(err, abandoned) {
				t.Fatalf("The abandoned attempt returned %v.", err)
			}
			<-keysWritten
			if redraw {
				if got := readThrough("\rowner"); got != "\rowner" {
					t.Fatalf("The program read %q after erasure, want the held input only.", got)
				}
				return
			}
			// Fence the owner frames with a keeper write, which can still reach the program.
			if err := h.Write([]byte("keeper")); err != nil {
				t.Fatal(err)
			}
			if got := readThrough("keeper"); got != "keeper" {
				t.Fatalf("The program read %q when the draft's erasure was unconfirmed.", got)
			}
		})
	}
}
