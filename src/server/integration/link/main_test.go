package linktest

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

// Keep the default for work outside a stack, including builds of stand-ins.
// An explicit -parallel can increase that concurrency. The server fixture
// separately limits live stacks even when the caller raises -parallel.
const pairedParallel = 4

func TestMain(m *testing.M) {
	runnertest.ServeSandboxProbe()
	flag.Parse()
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "test.parallel" {
			explicit = true
		}
	})
	if !explicit {
		if err := flag.Set("test.parallel", strconv.Itoa(pairedParallel)); err != nil {
			panic(err)
		}
	}
	if err := usePrivateTempFolder(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not move the temporary folders of the paired tests into a private folder.")
		os.Exit(2)
	}
	code := m.Run()
	if builtSite.dir != "" {
		_ = os.RemoveAll(builtSite.dir)
	}
	os.Exit(code)
}

// usePrivateTempFolder moves the temporary folders of this process, and so every t.TempDir, out of the shared
// temporary folder. The runner's scan runs a scripted harness only when no folder above it holds a .git entry
// and no other account can write those folders. Other programs leave entries in the shared /tmp: on 2026-12-01
// the bubblewrap sandbox of a Codex agent left empty .git, .codex and .agents folders there, the scan refused
// every scripted harness below /tmp, and 34 paired cases timed out waiting for a description.
//
// The user's runtime folder, or else the user's cache folder, is written by this user only. The folder itself
// becomes the temporary folder, with no folder of its own inside, to keep socket paths short (see newClient).
// The runner subprocess of the lifecycle cases receives its folders from its parent and keeps the default.
// Without either folder the default stays.
func usePrivateTempFolder() error {
	if os.Getenv(lifecycleProcessVariable) != "" {
		return nil
	}
	parents := []string{os.Getenv("XDG_RUNTIME_DIR")}
	if cache, err := os.UserCacheDir(); err == nil {
		parents = append(parents, cache)
	}
	for _, parent := range parents {
		if !filepath.IsAbs(parent) {
			continue
		}
		if info, err := os.Stat(parent); err != nil || !info.IsDir() {
			continue
		}
		// testing.T.TempDir reads GOTMPDIR before TMPDIR.
		for _, name := range []string{"TMPDIR", "GOTMPDIR"} {
			if err := os.Setenv(name, parent); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}
