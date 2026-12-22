package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestClaudeSignInAddressFromTerminalCapture(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/signin-terminal/claude-2.1.331.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ URL, Output string }
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []int{0, 512} {
		want := fixture.URL + strings.Repeat("x", extra)
		output := strings.ReplaceAll(fixture.Output, fixture.URL, want)
		var scanner claudeSignInAddress
		var got string
		for i := range len(output) {
			if address := scanner.push(output[i : i+1]); address != "" {
				got = address
			}
		}
		if got != want {
			t.Fatalf("The capture yielded %q, want %q.", got, want)
		}
		// The screen parser must preserve the visible hyperlink metadata, without
		// forwarding the program's terminal bytes or an incomplete escape.
		var screen claudeTokenScanner
		var renderedAddress claudeSignInAddress
		got = ""
		for i := range len(output) {
			screen.push([]byte(output[i:i+1]), false)
			if address := renderedAddress.push(screen.hyperlink()); address != "" {
				got = address
			}
		}
		if screen.discard || got != want {
			t.Fatal("the virtual screen lost the captured sign-in hyperlink")
		}
	}
}

func TestSignInTerminalMasksCodeAndChangesSize(t *testing.T) {
	t.Parallel()
	const code = "fixture-authorization-code"
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := new(signInStoreDouble)
	r := &Runner{opts: Options{SignInStore: store, Filter: OutputFilter{
		NewText: func() TextStream { return &signInMaskStream{store: store} },
	}}}
	reports := &signInReports{}
	attempt := &signInAttempt{input: make(chan *linkv1.SignInInput, signInHeldInputs), next: 1, held: make(map[uint64]*linkv1.SignInInput)}
	conversation := &signInConversation{
		runner: r, request: terminalBegin(), attempt: attempt, master: master,
		relay: signInRelay{attempt: signInAttemptID, emit: reports.emit}, readDone: make(chan struct{}),
	}
	done := make(chan struct{})
	go func() { conversation.run(ctx); close(done) }()
	defer func() {
		cancel()
		_ = slave.Close()
		<-done
		conversation.close()
	}()
	for _, input := range []*linkv1.SignInInput{
		{Sequence: 2, Data: []byte(code + "\r"), AuthorizationCode: true},
		{Sequence: 1, Cols: 43, Rows: 19},
	} {
		if !attempt.accept(input) {
			t.Fatalf("Input %d was refused.", input.GetSequence())
		}
	}
	program := make(chan error, 1)
	go func() {
		defer slave.Close()
		buffer := make([]byte, 4096)
		n, err := slave.Read(buffer)
		if err != nil {
			program <- err
			return
		}
		if string(buffer[:n]) != code+"\n" {
			program <- fmt.Errorf("the terminal program received %q", buffer[:n])
			return
		}
		rows, cols, err := pty.Getsize(slave)
		if err == nil {
			_, err = fmt.Fprintf(slave, "size=%d %d\ncode=%s\n", rows, cols, code)
		}
		program <- err
	}()
	select {
	case err := <-program:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	<-done
	text := reports.text(t)
	if masked, _, _ := store.state(); len(masked) != 0 {
		t.Fatal("The authorization code was registered beyond its attempt.")
	}
	if !strings.Contains(text, "size=19 43") || !strings.Contains(text, "code=[redacted]") || strings.Contains(text, code) {
		t.Fatalf("The output must show the resized terminal and a masked authorization code. It showed %q.", text)
	}
}
