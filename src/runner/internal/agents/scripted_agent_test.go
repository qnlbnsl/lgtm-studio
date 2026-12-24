package agents

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSprint5ScriptedAgent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	executable := filepath.Join(dir, "scripted-agent")
	buildCtx, cancelBuild := context.WithTimeout(t.Context(), time.Minute)
	defer cancelBuild()
	if err := exec.CommandContext(buildCtx, "go", "build", "-o", executable, "../../runnertest/testdata/scripted-agent").Run(); err != nil {
		t.Fatal("could not build the offline fixture")
	}

	const session = "fixture-session"
	const scenario = `{"steps":[
		{"expect_method":"session/prompt"},
		{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + session + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"  First café\n"}}}}},
		{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + session + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Then \"done\".  "}}}}},
		{"exit":0}
	]}`
	script := filepath.Join(dir, "scenario.json")
	if err := os.WriteFile(script, []byte(scenario), 0o600); err != nil {
		t.Fatal("could not write the streaming scenario")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, script)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"` + session + `","prompt":[{"type":"text","text":"Begin."}]}}` + "\n")
	wire, err := cmd.Output()
	if err != nil {
		t.Fatal("the streaming scenario did not exit successfully")
	}

	reader := bufio.NewReaderSize(bytes.NewReader(wire), 16)
	var sink outputCreditProbe
	for frame := 1; frame <= 2; frame++ {
		if err := readACPFrame(ctx, reader, session, &sink); err != nil {
			t.Fatalf("the runner decoder rejected scripted update %d", frame)
		}
	}
	if err := readACPFrame(ctx, reader, session, &sink); !errors.Is(err, io.EOF) {
		t.Fatal("the scripted agent emitted bytes after the two updates")
	}
	if sink.records != 0 {
		t.Fatal("the runner decoder returned an update as a buffered record")
	}
	if sink.text.String() != "  First café\nThen \"done\".  " {
		t.Fatal("the runner decoder did not deliver the exact scripted text")
	}
}
