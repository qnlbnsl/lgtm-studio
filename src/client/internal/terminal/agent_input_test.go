package terminal

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

func TestAgentTerminalSeparatesABatchedReturn(t *testing.T) {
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
	k := &keeper{agent: reviewAgentTerminal(), master: master}

	data := make([]byte, 64)
	var fastestPaste time.Duration
	for _, test := range []struct{ name, keys string }{
		{"plain text", "Check the result\r"},
		{"after Backspace", "Check the resultt\x7f\r"},
		{"after a cursor move", "Check the result\x1b[D\r"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (data, k).
			start := time.Now()
			done := make(chan struct{})
			go func() {
				k.input([]byte(test.keys))
				close(done)
			}()
			defer func() { <-done }()
			_ = program.SetReadDeadline(time.Now().Add(testtime.Wait(t, 3*time.Second)))
			var got string
			for got != test.keys {
				n, err := program.Read(data)
				if err != nil {
					t.Fatal(err)
				}
				got += string(data[:n])
				if strings.Contains(got, "\r") {
					elapsed := time.Since(start)
					if elapsed < 400*time.Millisecond {
						t.Fatalf("Return arrived with the paste: %q.", got)
					}
					if fastestPaste == 0 || elapsed < fastestPaste {
						fastestPaste = elapsed
					}
				}
				if !strings.HasPrefix(test.keys, got) {
					t.Fatalf("The program read unexpected input %q.", got)
				}
			}
		})
	}

	if fastestPaste == 0 { // No paste subtest matched the test filter.
		return
	}
	// Compare the same terminal under the same load. A single scheduling
	// pause should not make a lone Return look like a batched submission.
	var single [3]time.Duration
	for i := range single {
		_ = program.SetReadDeadline(time.Now().Add(testtime.Wait(t, 3*time.Second)))
		start := time.Now()
		k.input([]byte("\r"))
		if n, err := program.Read(data); err != nil || string(data[:n]) != "\r" {
			t.Fatalf("The program read %q for a single Return: %v.", data[:n], err)
		}
		single[i] = time.Since(start)
	}
	slices.Sort(single[:])
	if single[1] >= fastestPaste*4/5 {
		t.Fatalf("A single Return took %v, the fastest paste took %v.", single[1], fastestPaste)
	}
}

// TestAgentTerminalRefusesKeys checks the gate of rule 4 of the interactive parity design: while
// the keeper waits to close the program, a page's keys do not reach it, the keeper's own keys do,
// and the page's keys reach it again once the gate opens.
func TestAgentTerminalRefusesKeys(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	manager := newTestManager(t, state)
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	id := "1c9e2b4f-6a8d-4e3b-9f70-5d2a1b3c4e6f"
	host, err := ServeAgent(AgentOptions{ID: id, Agent: "agent-1", Records: RecordsFolder(state), Master: master, Folder: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer host.End(0)
	attachment, err := manager.Attach(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Close()

	host.RefuseInput(true)
	if !host.InputRefused() {
		t.Fatal("the gate did not close")
	}
	if err := attachment.Write([]byte("refused keys\n")); err != nil {
		t.Fatal(err)
	}
	if err := host.Write([]byte("keeper keys\n")); err != nil {
		t.Fatal(err)
	}
	got := readFrom(t, program, "keeper keys")
	// The page's keys travel on their own connection, so the program is read a while longer before
	// the gate opens.
	_ = program.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 256)
	for {
		n, err := program.Read(buffer)
		got += string(buffer[:n])
		if err != nil {
			break
		}
	}
	_ = program.SetReadDeadline(time.Time{})
	if strings.Contains(got, "refused keys") {
		t.Fatalf("the program read a page's keys while the gate was closed: %q", got)
	}
	host.RefuseInput(false)
	if err := attachment.Write([]byte("owner keys\n")); err != nil {
		t.Fatal(err)
	}
	if got := readFrom(t, program, "owner keys"); strings.Contains(got, "refused keys") || !strings.Contains(got, "owner keys") {
		t.Fatalf("the program read %q after the gate opened", got)
	}
}

// TestAgentTerminalHoldsOwnerKeysDuringDelivery checks the hold of the section "Delivery receipt"
// of the interactive parity design: from the moment the keeper decides to type a delivery, the
// owner's keys wait in order, a resize is not held, and the keys reach the program right after the
// hold ends, unchanged and in order. A hold that nobody ends ends at its limit.
func TestAgentTerminalHoldsOwnerKeysDuringDelivery(t *testing.T) {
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
	// The program's side is in blocking mode after stty, so one reader hands what it reads over.
	read := make(chan string, 64)
	go func() {
		buffer := make([]byte, 256)
		for {
			n, err := program.Read(buffer)
			if n > 0 {
				read <- string(buffer[:n])
			}
			if err != nil {
				close(read)
				return
			}
		}
	}()
	until := func(want string, wait time.Duration) string {
		var seen strings.Builder
		deadline := time.After(wait)
		for want == "" || !strings.Contains(seen.String(), want) {
			select {
			case part, ok := <-read:
				if !ok {
					return seen.String()
				}
				seen.WriteString(part)
			case <-deadline:
				return seen.String()
			}
		}
		return seen.String()
	}
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	quietEditor(a)
	typed, hold, err := h.SubmitIfEmpty(func(int) []byte { return []byte("A message.") }, func() bool { return true },
		func() error { return nil }, time.Minute)
	if !typed || err != nil || hold == nil {
		t.Fatalf("the delivery was typed %t with a hold %v: %v", typed, hold != nil, err)
	}
	h.k.input([]byte("first "))
	h.k.input([]byte("second "))
	h.k.input([]byte("third\r"))
	if err := h.Resize(100, 30); err != nil {
		t.Fatalf("a resize during the hold: %v", err)
	}
	if got := until("", 500*time.Millisecond); got != "A message.\r" {
		t.Fatalf("the program read %q during the hold, want only the delivery", got)
	}
	if !hold.Holding() {
		t.Fatal("the hold ended before its release")
	}
	hold.Release()
	if got := until("third\r", 5*time.Second); got != "first second third\r" {
		t.Fatalf("the program read %q after the hold, want the owner's keys in order", got)
	}
	h.k.input([]byte("later"))
	if got := until("later", 5*time.Second); got != "later" {
		t.Fatalf("the program read %q after the hold, want the key at once", got)
	}

	// A hold that nobody releases ends at its limit, and its keys follow.
	a.keep(reviewEmptyEditor())
	quietEditor(a)
	typed, hold, err = h.SubmitIfEmpty(func(int) []byte { return []byte("B") }, func() bool { return true },
		func() error { return nil }, 200*time.Millisecond)
	if !typed || err != nil || hold == nil {
		t.Fatalf("the second delivery was typed %t: %v", typed, err)
	}
	h.k.input([]byte("kept"))
	if got := until("kept", 5*time.Second); got != "B\rkept" {
		t.Fatalf("the program read %q, want the delivery and then the key after the limit", got)
	}
	if hold.Holding() {
		t.Fatal("the hold outlived its limit")
	}
}
