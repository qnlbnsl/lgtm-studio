package windowscheck

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func TestDesktopPrivateFileHandle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	client := filepath.Join(dir, "lgtm-runner.exe")
	if output, err := exec.Command("go", "build", "-o", client, "../../cmd/lgtm-runner").CombinedOutput(); err != nil {
		t.Fatalf("build client: %v, %s", err, output)
	}
	path := filepath.Join(dir, "fixture")
	file, err := platform.Open(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	check(t, err)
	_, err = file.WriteString("private fixture")
	check(t, err)
	check(t, file.Close())

	verify := func(want int) {
		t.Helper()
		f, err := os.Open(path)
		check(t, err)
		defer f.Close()
		cmd := exec.Command(client, "check-private-file")
		cmd.Stdin = f
		output, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || len(output) != 0 {
			t.Fatalf("expected silent exit %d, got %v (%d output bytes)", want, err, len(output))
		}
		if offset, err := f.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
			t.Fatal("the helper consumed input")
		}
	}
	verify(0)
	allowForeignReader(t, path)
	verify(1)
}
