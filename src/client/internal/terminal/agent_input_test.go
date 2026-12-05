package terminal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestAgentTerminalRefusesKeys checks the gate of rule 4 of the interactive parity design: while
// the keeper waits to close the program, a page's keys do not reach it, the keeper's own keys do,
// and the page's keys reach it again once the gate opens.
func TestAgentTerminalRefusesKeys(t *testing.T) {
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
