package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestAgentTerminalAttachesByItsIdentifier checks rules 6 and 7 of the agent terminal design on the
// runner: the keeper's pseudo-terminal is found by the identifier that the server chose, its record
// names the agent, an attachment receives the program's output and sends input, a resize reaches
// the program, a close ends nothing, the owner's limit of terminals leaves it out, and the end of
// the program reaches the attachment and removes the record.
func TestAgentTerminalAttachesByItsIdentifier(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	manager := newTestManager(t, state)
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	var observedMu sync.Mutex
	var observed strings.Builder
	id := "0b8f1a5e-7d43-4c2a-9a51-3f0c2d6e8b17"
	host, err := ServeAgent(AgentOptions{
		ID: id, Agent: "agent-1", Records: RecordsFolder(state), Master: master, Folder: t.TempDir(),
		Observe: func(data []byte) {
			observedMu.Lock()
			observed.Write(data)
			observedMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	data, err := os.ReadFile(filepath.Join(state, "terminals", id+".json"))
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.Agent != "agent-1" || rec.PID != os.Getpid() {
		t.Fatalf("the record is %s (%v), want one that names agent-1 and this process", data, err)
	}

	if _, err := program.Write([]byte("agent says hello\r\n")); err != nil {
		t.Fatal(err)
	}
	attachment, err := manager.Attach(context.Background(), id, 0)
	if err != nil {
		t.Fatalf("the attach by the agent terminal's identifier returned %v", err)
	}
	defer attachment.Close()
	out := read(attachment)
	out.until(t, "agent says hello")
	observedMu.Lock()
	seenByKeeper := observed.String()
	observedMu.Unlock()
	if !strings.Contains(seenByKeeper, "agent says hello") {
		t.Fatalf("the keeper observed %q", seenByKeeper)
	}

	if err := attachment.Write([]byte("owner keys\n")); err != nil {
		t.Fatal(err)
	}
	if got := readFrom(t, program, "owner keys"); !strings.Contains(got, "owner keys") {
		t.Fatalf("the program read %q", got)
	}
	if err := host.Write([]byte("keeper keys\n")); err != nil {
		t.Fatal(err)
	}
	if got := readFrom(t, program, "keeper keys"); !strings.Contains(got, "keeper keys") {
		t.Fatalf("the program read %q", got)
	}

	if err := manager.Resize(context.Background(), id, 132, 43); err != nil {
		t.Fatal(err)
	}
	if rows, cols, err := pty.Getsize(program); err != nil || rows != 43 || cols != 132 {
		t.Fatalf("the program's size is %dx%d (%v), want 132x43", cols, rows, err)
	}

	if err := manager.Close(context.Background(), id); err != nil {
		t.Fatalf("a close of an agent's terminal returned %v", err)
	}
	if _, err := program.Write([]byte("still running\r\n")); err != nil {
		t.Fatal(err)
	}
	out.until(t, "still running")

	// The owner's eight terminals are not limited by an agent's terminal.
	if got := ownerTerminals(map[string]record{"a": {Agent: "agent-1"}, "b": {}}); got != 1 {
		t.Fatalf("ownerTerminals counted %d, want 1", got)
	}

	host.End(0)
	if code := out.exit(t); code != 0 {
		t.Fatalf("the attachment got the exit code %d", code)
	}
	select {
	case <-host.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the agent's terminal did not end")
	}
	if _, err := os.Stat(filepath.Join(state, "terminals", id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record is still there: %v", err)
	}
	if _, err := manager.Attach(context.Background(), id, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an attach after the end returned %v, want ErrNotFound", err)
	}
}

// TestAgentTerminalRefusesBadOptions checks that an agent's terminal needs a valid identifier, an
// agent, absolute folders and a master.
func TestAgentTerminalRefusesBadOptions(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	good := AgentOptions{ID: "t-1", Agent: "a", Records: t.TempDir(), Master: master, Folder: t.TempDir()}
	for name, change := range map[string]func(*AgentOptions){
		"identifier": func(o *AgentOptions) { o.ID = "Upper" },
		"agent":      func(o *AgentOptions) { o.Agent = "" },
		"records":    func(o *AgentOptions) { o.Records = "relative" },
		"master":     func(o *AgentOptions) { o.Master = nil },
		"folder":     func(o *AgentOptions) { o.Folder = "relative" },
	} {
		opts := good
		change(&opts)
		if _, err := ServeAgent(opts); !errors.Is(err, ErrAgentTerminal) {
			t.Errorf("a bad %s returned %v", name, err)
		}
	}
}

// readFrom reads the program's side of a pseudo-terminal until want arrives or 5 seconds pass.
func readFrom(t *testing.T, program *os.File, want string) string {
	t.Helper()
	var seen strings.Builder
	buffer := make([]byte, 256)
	_ = program.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer program.SetReadDeadline(time.Time{})
	for !strings.Contains(seen.String(), want) {
		n, err := program.Read(buffer)
		seen.Write(buffer[:n])
		if err != nil {
			break
		}
	}
	return seen.String()
}
