package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestMain lets the test program stand in for the client program: the probe starts it with the
// role of the probe inside the sandbox.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--pasta-snapshot-test" {
		if err := os.WriteFile(os.Args[2], []byte(filepath.Base(os.Args[0])), 0o600); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == ProbeRole {
		os.Exit(ProbeMain(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// testBubblewrap returns a bubblewrap that works on this machine, or skips the test. It takes the
// system's program, the program that LGTM_TEST_BUBBLEWRAP names, or a pinned copy in the client's
// adapter cache of the user who runs the tests.
func testBubblewrap(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap runs only on Linux")
	}
	candidates := []string{os.Getenv("LGTM_TEST_BUBBLEWRAP")}
	if home, err := os.UserHomeDir(); err == nil {
		for _, pattern := range []string{"bubblewrap/*/bwrap", "codex/*/bwrap"} {
			found, _ := filepath.Glob(filepath.Join(home, ".local", "state", "lgtm-runner", "adapter", pattern))
			candidates = append(candidates, found...)
		}
	}
	for _, candidate := range append(candidates, "") {
		if program, ok := chooseProgram(ProbeOptions{Pinned: candidate}); ok {
			return program
		}
	}
	t.Skip("no bubblewrap on this machine; set LGTM_TEST_BUBBLEWRAP")
	return ""
}

// probeLayout is a machine for the probe: the owner's home with the state folder inside it.
func probeLayout(t *testing.T, pinned string) ProbeOptions {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	state := filepath.Join(home, ".local", "state", "lgtm-runner")
	mustMkdir(t, state)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ProbeOptions{
		StateFolder: state, Home: home, ClientProgram: self, SearchPath: "/usr/bin:/bin",
		SystemBubblewrap: filepath.Join(t.TempDir(), "no-system-bwrap"), Pinned: pinned,
	}
}

// fakeProgram writes an executable shell script.
func fakeProgram(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	writeFile(t, path, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// leftovers lists what a probe left in the owner's home, outside the state folder, and in the
// probe's folders of the state folder.
func leftovers(t *testing.T, opts ProbeOptions) []string {
	t.Helper()
	var left []string
	entries, _ := os.ReadDir(opts.Home)
	for _, entry := range entries {
		if entry.Name() != ".local" {
			left = append(left, filepath.Join(opts.Home, entry.Name()))
		}
	}
	for _, dir := range []string{ProbeFolder(opts.StateFolder), filepath.Join(Folder(opts.StateFolder), tempName)} {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			left = append(left, filepath.Join(dir, entry.Name()))
		}
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(ProbeFolder(opts.StateFolder)), probeName+"-beside*"))
	return append(left, matches...)
}

// TestProbeWorks runs the probe in a real bubblewrap: the five checks pass, and nothing is left.
func TestProbeWorks(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	opts := probeLayout(t, testBubblewrap(t))
	result := Probe(context.Background(), opts)
	if result.State != StateWorks || result.Kind != KindBubblewrap || result.Version == "" || result.Program != opts.Pinned {
		t.Fatalf("Probe = %+v, want Works with bubblewrap %s and a version", result, opts.Pinned)
	}
	if left := leftovers(t, opts); len(left) != 0 {
		t.Errorf("the probe left %v", left)
	}
}

// TestProbeRefusesAProgramThatDoesNotConfine: a bubblewrap that runs the command without any
// sandbox fails the checks, and the state is Refused (rule 35). So does one that fails.
func TestProbeRefusesAProgramThatDoesNotConfine(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the Linux probe")
	}
	for name, body := range map[string]string{
		"runs without a sandbox": `case "$1" in --version) echo "bubblewrap 0.11.0"; exit 0;; esac
while [ "$1" != "--" ]; do shift; done; shift; exec "$@"`,
		"fails": `case "$1" in --version) echo "bubblewrap 0.11.0"; exit 0;; esac
exit 1`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opts := probeLayout(t, fakeProgram(t, body))
			result := Probe(context.Background(), opts)
			if result.State != StateRefused || result.Kind != KindBubblewrap || result.Version != "0.11.0" {
				t.Errorf("Probe = %+v, want Refused with version 0.11.0", result)
			}
			if left := leftovers(t, opts); len(left) != 0 {
				t.Errorf("the probe left %v", left)
			}
		})
	}
}

func TestProbeWithoutProgramIsMissing(t *testing.T) {
	t.Parallel()
	opts := probeLayout(t, "")
	if runtime.GOOS != "linux" {
		t.Skip("the Linux probe")
	}
	result := Probe(context.Background(), opts)
	if result.State != StateMissing || result.Kind != KindBubblewrap || result.Program != "" {
		t.Errorf("Probe = %+v, want Missing", result)
	}
}

// TestProbeChecksTheNestedSandboxOfCodex: the probe runs Codex's sandbox with true inside (rule 33)
// and names Codex only when it started.
func TestProbeChecksTheNestedSandboxOfCodex(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program := testBubblewrap(t)
	for name, tc := range map[string]struct {
		body   string
		nested bool
	}{
		"starts":     {`[ "$1 $2 $3" = "sandbox -- true" ] && exec "$3"; exit 9`, true},
		"is refused": {`exit 1`, false},
	} {
		t.Run(name, func(t *testing.T) {
			opts := probeLayout(t, program)
			opts.Codex = []string{fakeProgram(t, tc.body)}
			result := Probe(context.Background(), opts)
			if result.State != StateWorks {
				t.Fatalf("Probe = %+v, want Works", result)
			}
			if got := slices.Contains(result.Nested, "codex"); got != tc.nested {
				t.Errorf("Nested = %v, want codex %v", result.Nested, tc.nested)
			}
		})
	}
}

// TestProbeInsideSeesAnUnconfinedMachine runs the checks of the probe outside any sandbox: the
// planted file in the home folder is visible, so the probe fails.
func TestProbeInsideSeesAnUnconfinedMachine(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	agent := filepath.Join(t.TempDir(), "probe")
	mustMkdir(t, agent)
	planted := filepath.Join(home, ".lgtm-probe-planted")
	writeFile(t, planted, "secret")
	err := probeInside(probeArgs{Planted: planted, Agent: agent, Beside: agent + "-beside", TempPlanted: "none"})
	if err == nil || !strings.Contains(err.Error(), "home") {
		t.Errorf("probeInside = %v, want the failure of the home check", err)
	}
}
