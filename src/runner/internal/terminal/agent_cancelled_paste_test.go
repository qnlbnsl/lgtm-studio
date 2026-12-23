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
	t.Parallel()
	for _, redraw := range []bool{true, false} {
		name := "without confirmation"
		if redraw {
			name = "with an empty redraw"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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
			draft, erase := "cancelled draft ", "\x15"
			drawing := "\x1b[2;3H" + draft
			if redraw {
				draft, erase = "first line  \nsecond line ", "\x03"
				border := strings.Repeat("─", 28)
				drawing = "\x1b[2J\x1b[H" + border + "\r\n❯ first line  \r\n  second line \r\n" +
					border + "\r\n⏵⏵ auto mode on\x1b[3;15H"
			}
			paste := "\x1b[200~" + draft + "\x1b[201~"
			const holdLimit = 800 * time.Millisecond
			go func() {
				_, hold, err := h.SubmitIfEmpty(func(int) []byte { return []byte(paste) },
					func() bool { return true }, func() error { <-decide; return abandoned }, holdLimit)
				hold.Release()
				result <- err
			}()
			readThrough(paste)
			draw([]byte(drawing))
			h.k.input([]byte("\r"))
			h.k.input([]byte("owner"))
			stopped := time.Now()
			close(decide)
			if got := readThrough(erase); got != erase {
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
			if err := <-result; !errors.Is(err, abandoned) || errors.Is(err, ErrPasteUnconfirmed) == redraw {
				t.Fatalf("The abandoned attempt returned %v with redraw confirmation %t.", err, redraw)
			}
			if !redraw && time.Since(stopped) < holdLimit {
				t.Fatal("The keeper left the abandoned paste before its deadline.")
			}
			h.k.input([]byte(" later"))
			if got := readThrough(" later"); got != "\rowner later" {
				t.Fatalf("The program read %q, want the held input and the next owner input in order.", got)
			}
		})
	}
}
