package agents

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestNativeGuardTerminalReceivesWindowSizeSignal(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_NATIVE_RESIZE_FIXTURE") == "1" {
		updates := make(chan os.Signal, 1)
		signal.Notify(updates, syscall.SIGWINCH)
		defer signal.Stop(updates)
		fmt.Println("ready")
		<-updates
		rows, cols, _ := pty.Getsize(os.Stdout)
		fmt.Printf("resized to %dx%d\n", cols, rows)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, bin, "-test.run", "^TestNativeGuardTerminalReceivesWindowSizeSignal$")
	child.Stdin, child.Stdout = slave, slave
	child.Env = []string{"LGTM_NATIVE_RESIZE_FIXTURE=1"}
	child.SysProcAttr = guardProcessAttrs(guardHandoff{Leader: true, Terminal: true,
		Launch: adapterLaunch{Native: &nativeLaunch{}}})
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = child.Wait() }()
	_ = slave.Close()
	output := bufio.NewReader(master)
	if line, err := output.ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("fixture readiness = %q, %v", line, err)
	}
	if err := pty.Setsize(master, &pty.Winsize{Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if line, err := output.ReadString('\n'); err != nil || strings.TrimSpace(line) != "resized to 100x30" {
		t.Fatalf("program output after resize = %q, %v", line, err)
	}
}
