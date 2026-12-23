package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSignInSourceReadsTheAgentsFile checks issue 1791: the guard takes CLAUDE_CONFIG_DIR away from
// every agent, so an agent's Claude Code reads the sign-in file in the folder .claude of its home
// folder. The output filter must screen that file, also when the runner's service names another
// folder in CLAUDE_CONFIG_DIR.
func TestSignInSourceReadsTheAgentsFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	other := filepath.Join(home, "service-config")
	agents := filepath.Join(home, ".claude")
	for _, dir := range []string{other, agents} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	read := strings.Join([]string{"planted", "agent", "sign", "in"}, "-")
	unread := strings.Join([]string{"planted", "service", "sign", "in"}, "-")
	requireSprint5CredentialFile(t, filepath.Join(agents, ".credentials.json"), read, read+"-refresh")
	requireSprint5CredentialFile(t, filepath.Join(other, ".credentials.json"), unread, unread+"-refresh")
	service := map[string]string{"HOME": home, "CLAUDE_CONFIG_DIR": other}
	getenv := func(name string) string { return service[name] }

	env := runnerEnvironment(getenv, nil)
	for _, entry := range env {
		if strings.HasPrefix(entry, "CLAUDE_CONFIG_DIR=") {
			t.Fatal("the agents' environment carries CLAUDE_CONFIG_DIR, so this test's premise changed")
		}
	}
	if !slices.Contains(env, "HOME="+home) {
		t.Fatal("the agents' environment lacks the service's home folder")
	}

	values, err := runnerSignInSource(Options{Getenv: getenv})()
	if err != nil {
		t.Fatalf("the sign-in source failed: %v", err)
	}
	if !slices.Contains(values, read) || !slices.Contains(values, read+"-refresh") {
		t.Error("the sign-in source did not read the file that the agent reads")
	}
	if slices.Contains(values, unread) {
		t.Error("the sign-in source read the file of CLAUDE_CONFIG_DIR, which no agent reads")
	}
	if got := claudeSignInReader(getenv)(); !slices.Contains(got, read) || slices.Contains(got, unread) {
		t.Error("the direct sign-in reader did not read the file that the agent reads")
	}
}

// TestRunnerEnvironmentLocaleFromOneSource checks the second half of issue 1791: the names and the
// values of the locale variables come from the same lookup, so a locale that the lookup knows
// reaches the agent although the process environment lacks it.
func TestRunnerEnvironmentLocaleFromOneSource(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("LC_MESSAGES", "")
	if err := os.Unsetenv("LC_MESSAGES"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LC_FIXTURE_ONLY_IN_PROCESS", "x")
	service := map[string]string{"PATH": "/usr/bin", "LC_MESSAGES": "C", "LC_ALL": "C.UTF-8"}
	env := runnerEnvironment(func(name string) string { return service[name] }, nil)
	for _, want := range []string{"LC_MESSAGES=C", "LC_ALL=C.UTF-8"} {
		if !slices.Contains(env, want) {
			t.Errorf("the agents' environment lacks %q, which its lookup holds", want)
		}
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "LC_FIXTURE_ONLY_IN_PROCESS=") {
			t.Error("a locale name of the process environment reached the agents")
		}
	}
}
