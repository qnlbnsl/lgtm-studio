package previews

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winjob"
)

func previewCommand(command string) (*exec.Cmd, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(dir, "cmd.exe"))
	// cmd.exe uses its own quoting rules. The owner supplied the complete
	// command. Disable AutoRun and let /s remove only our outer quotes.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	return cmd, nil
}

func (p *preview) startTree(cmd *exec.Cmd) (func(time.Duration), error) {
	job, err := winjob.Start(cmd)
	if err != nil {
		return nil, err
	}
	p.memoryBytes = job.PeakBytes
	return func(grace time.Duration) {
		_ = job.Kill()
		defer job.Close()
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			if empty, err := job.Empty(); err != nil || empty {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	}, nil
}

// The job handle dies with the owning runner. Remember the preview for
// reporting only. Never signal a process identified by a stale record.
func (p *preview) runningRecord() record { return record{ID: p.id} }

func recoverGroup(context.Context, record, time.Duration) {}
