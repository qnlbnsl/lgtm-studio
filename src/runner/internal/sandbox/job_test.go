package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobRejectsRedirectedWritableFolder(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	link := filepath.Join(state, "job")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{state, filepath.Dir(state), link} {
		if _, err := WrapJob("/sandbox", state, []string{path}, nil, "", false, []string{"true"}); err == nil {
			t.Errorf("The sandbox accepted writable access to %s.", path)
		}
	}
}

func TestJobCommandDefersSuiteVariables(t *testing.T) {
	t.Parallel()
	args, env := JobCommand("/part", []string{"true"}, []string{"LD_PRELOAD=/part/lib.so", "HOME=/part/home"})
	if strings.Contains(strings.Join(args, " "), "/part/lib.so") || len(env) != 2 {
		t.Fatal("The launcher received the job's variables as arguments or dropped them.")
	}
	for _, entry := range env {
		if !strings.HasPrefix(entry, "LGTM_TEST_ENV_") {
			t.Error("A job variable reached the launcher under its own name.")
		}
	}
}

func TestJobRejectsToolsOverlappingState(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	part := filepath.Join(state, "part")
	if err := os.Mkdir(part, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "tool")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{state, part, filepath.Dir(state), link} {
		if _, err := WrapJob("/sandbox", state, []string{part}, []string{path}, "", false, []string{"true"}); err == nil {
			t.Fatalf("accepted job tool %s", path)
		}
	}
}
