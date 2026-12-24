package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
)

// TestRunnerEnvironmentOfAgents checks item C10-1 in the runner: the agent supervisor's environment takes the
// user's runtime folder and the session bus from the service, adds the owner's pairs, and leaves
// out a variable that only the service has. An owner's pair replaces the service's value.
func TestRunnerEnvironmentOfAgents(t *testing.T) {
	t.Parallel()
	service := map[string]string{
		"PATH": "/usr/bin:/bin", "HOME": "/home/owner", "TERM": "dumb",
		"XDG_RUNTIME_DIR": "/run/user/1000", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
		"SSH_AUTH_SOCK": "/tmp/forwarded-agent", "SERVICE_ONLY": "x",
	}
	env := runnerEnvironment(func(name string) string { return service[name] },
		[]string{"SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket", "TERM=xterm-256color"})
	for _, want := range []string{
		"PATH=/usr/bin:/bin", "HOME=/home/owner", "XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket", "TERM=xterm-256color",
		agents.AgentEnvironmentVariable + "=SSH_AUTH_SOCK TERM",
	} {
		if !slices.Contains(env, want) {
			t.Errorf("the runner's environment lacks %q", want)
		}
	}
	seen := map[string]bool{}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if seen[name] {
			t.Errorf("the runner's environment holds %s twice", name)
		}
		seen[name] = true
		if name == "SERVICE_ONLY" {
			t.Error("a variable that only the service has reached the runner's environment")
		}
	}

	without := runnerEnvironment(func(name string) string { return map[string]string{"PATH": "/usr/bin"}[name] }, nil)
	for _, entry := range without {
		if strings.HasPrefix(entry, "XDG_RUNTIME_DIR=") || strings.HasPrefix(entry, "DBUS_SESSION_BUS_ADDRESS=") ||
			strings.HasPrefix(entry, agents.AgentEnvironmentVariable+"=") {
			t.Errorf("a service without %s gave the runner one", strings.SplitN(entry, "=", 2)[0])
		}
	}
}
