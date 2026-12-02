package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRunnerEnvironmentSearchPathIsTrusted checks issue 1841: an agent finds its tools only in the
// folders of the service's search path that pass the rule of the harness scan. A folder that
// another account can write, and a folder inside a checkout, leave the agent's search path; the
// order of the others stays.
func TestRunnerEnvironmentSearchPathIsTrusted(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("resolve the fixture folder")
	}
	// The modes are set after the creation mask, which can let the group write.
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal("set the mode of the fixture folder")
	}
	tools := filepath.Join(root, "tools")
	open := filepath.Join(root, "open")
	checkout := filepath.Join(root, "checkout")
	scripts := filepath.Join(checkout, "scripts")
	for _, dir := range []string{tools, open, checkout, filepath.Join(checkout, ".git"), scripts} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal("create a fixture folder")
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal("set the mode of a fixture folder")
		}
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal("let other accounts write the open fixture folder")
	}

	path := strings.Join([]string{tools, open, scripts, "/usr/bin", "relative/bin"}, string(os.PathListSeparator))
	service := map[string]string{"PATH": path, "HOME": root}
	env := runnerEnvironment(func(name string) string { return service[name] }, nil)
	want := "PATH=" + strings.Join([]string{tools, "/usr/bin"}, string(os.PathListSeparator))
	if !slices.Contains(env, want) {
		got := slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return !strings.HasPrefix(entry, "PATH=") })
		t.Errorf("the agents' search path is %q, want %q", got, want)
	}
}
