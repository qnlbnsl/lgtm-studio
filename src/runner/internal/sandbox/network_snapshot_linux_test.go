package sandbox

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The test executable records its invocation name without needing a network namespace.
func pinnedPastaStandIn(t *testing.T) (string, [32]byte, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pasta")
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "invocation")
	saved := pastaArgs
	pastaArgs = func(program string, _ int) []string {
		return []string{program, "--pasta-snapshot-test", output}
	}
	t.Cleanup(func() { pastaArgs = saved })
	return path, sha256.Sum256(data), output
}

func replacePasta(path string, rename bool) error {
	if !rename {
		return os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o700)
	}
	if err := os.WriteFile(path+"-replacement", []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		return err
	}
	return os.Rename(path+"-replacement", path)
}

func TestPinnedPastaLaunchUsesVerifiedBytes(t *testing.T) {
	// Serial. This case changes the shared pastaArgs setting.
	for _, rename := range []bool{true, false} {
		t.Run(fmt.Sprintf("rename=%t", rename), func(t *testing.T) {
			// Serial. This case changes the shared pastaArgs setting.
			path, digest, output := pinnedPastaStandIn(t)
			l := newLayout(t)
			plan, err := NewPlan(l.spec)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			if err := plan.UsePinnedPrivateNetwork(path, digest); err != nil {
				t.Fatal(err)
			}
			if err := replacePasta(path, rename); err != nil {
				t.Fatal(err)
			}
			// The join may terminate this disposable child if pasta fails.
			child := exec.CommandContext(t.Context(), "/bin/sleep", "30")
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
			done := plan.JoinNetwork()
			if _, err := fmt.Fprintf(plan.net.childInfo, "{\"child-pid\":%d}\n", child.Process.Pid); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("verified pasta did not run after the cache changed: %v", err)
			}
			if data, err := os.ReadFile(output); err != nil || string(data) != "pasta" {
				t.Fatalf("invocation = %q, %v; want pasta", data, err)
			}
		})
	}
}

func TestPinnedPastaProbeUsesVerifiedBytes(t *testing.T) {
	// Serial. This case changes the shared pastaArgs setting.
	for _, rename := range []bool{true, false} {
		t.Run(fmt.Sprintf("rename=%t", rename), func(t *testing.T) {
			// Serial. This case changes the shared pastaArgs setting.
			path, digest, output := pinnedPastaStandIn(t)
			// This stand-in implements only bubblewrap's network handshake. It lets the
			// production probe path exercise the race without host namespace privileges.
			program := filepath.Join(t.TempDir(), "bwrap")
			if err := os.WriteFile(program, []byte(`#!/bin/bash
while [ "$#" -gt 0 ]; do
  case "$1" in
    --info-fd) info=$2; shift 2 ;;
    --block-fd) block=$2; shift 2 ;;
    --) break ;;
    *) shift ;;
  esac
done
eval "printf '{\"child-pid\":%s}\n' $$ >&$info"
eval "dd bs=1 count=1 <&$block >/dev/null 2>&1"
printf '%s\n' '`+probeOK+`'`), 0o700); err != nil {
				t.Fatal(err)
			}
			opts := probeLayout(t, program)
			opts.Pasta = filepath.Join(t.TempDir(), "no-system-pasta")
			opts.PinnedPasta, opts.PinnedPastaSHA256 = path, digest
			opts.Timeout = 5 * time.Second
			saved := pastaArgs
			var replacementErr error
			pastaArgs = func(program string, pid int) []string {
				replacementErr = replacePasta(path, rename)
				return saved(program, pid)
			}
			state, selected := probePrivateNetwork(t.Context(), program, opts)
			if replacementErr != nil {
				t.Fatal(replacementErr)
			}
			if state != StateWorks || selected != path {
				t.Fatalf("probe = %v, %q; want Works with the verified pasta", state, selected)
			}
			if data, err := os.ReadFile(output); err != nil || string(data) != "pasta" {
				t.Fatalf("invocation = %q, %v; want pasta", data, err)
			}
		})
	}
}
