package agents

import (
	"slices"
	"strings"
	"testing"
)

// TestGuardEnvironmentOfAgents checks item C10-1 in the guard: the runner's environment keeps
// the user's runtime folder, the session bus and the owner's declared pairs, and it still loses
// an undeclared variable, the harness's own variables, keys of an application programming
// interface and LGTM Studio's variables, even when they are declared. A second pass, as in the
// guard's leader, gives the same list without doubles.
func TestGuardEnvironmentOfAgents(t *testing.T) {
	t.Parallel()
	source := append([]string{
		"PATH=/usr/bin:/bin", "HOME=/home/owner",
		"XDG_RUNTIME_DIR=/run/user/1000", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"OPENAI_API_KEY=secret", "CLAUDE_CONFIG_DIR=/elsewhere", "CODEX_HOME=/elsewhere",
		"LGTM_RUNNER_STATE_DIR=/state", "UNDECLARED=x",
	}, AgentEnvironment([]string{
		"SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket", "GIT_SSH_COMMAND=ssh -o BatchMode=yes",
		"ANTHROPIC_API_KEY=secret", "DISABLE_AUTOUPDATER=0",
		"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=0",
	})...)
	kept := []string{
		"PATH=/usr/bin:/bin", "HOME=/home/owner",
		"XDG_RUNTIME_DIR=/run/user/1000", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket", "GIT_SSH_COMMAND=ssh -o BatchMode=yes",
	}
	for _, launch := range []adapterLaunch{
		{}, {Harness: claudeHarness}, {Harness: claudeHarness, Native: &nativeLaunch{}}, {Harness: codexHarness},
	} {
		first, ok := guardEnvironment(source, launch)
		if !ok {
			t.Fatalf("the guard refused the environment of harness %q", launch.Harness)
		}
		const flag = "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"
		claude := launch.Harness == "" || launch.Harness == claudeHarness
		if slices.Contains(first, flag+"=0") || slices.Contains(first, flag+"=1") != claude {
			t.Errorf("the background task setting is wrong for harness %q (native %t)", launch.Harness, launch.Native != nil)
		}
		for _, want := range kept {
			if !slices.Contains(first, want) {
				t.Errorf("harness %q: the environment lacks %q", launch.Harness, strings.SplitN(want, "=", 2)[0])
			}
		}
		for _, entry := range first {
			name, _, _ := strings.Cut(entry, "=")
			if strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "OPENAI_") || name == "CLAUDE_CONFIG_DIR" ||
				name == "CODEX_HOME" || name == "LGTM_RUNNER_STATE_DIR" || name == "UNDECLARED" || entry == "DISABLE_AUTOUPDATER=0" {
				t.Errorf("harness %q: the environment carries %q", launch.Harness, name)
			}
		}
		second, ok := guardEnvironment(first, launch)
		if !ok || !slices.Equal(first, second) {
			t.Errorf("harness %q: the leader's pass changed the environment:\n first %q\nsecond %q", launch.Harness, first, second)
		}
		for _, entry := range withoutAgentEnvironmentDeclaration(second) {
			if strings.HasPrefix(entry, AgentEnvironmentVariable+"=") {
				t.Errorf("harness %q: the adapter would see the declaration", launch.Harness)
			}
		}
	}
}

// TestGuardEnvironmentWithoutDeclaration checks that an owner's variable that the runner's
// environment does not declare stays away from the adapter, as before sprint 10.
func TestGuardEnvironmentWithoutDeclaration(t *testing.T) {
	t.Parallel()
	env, ok := guardEnvironment([]string{"PATH=/usr/bin", "SSH_AUTH_SOCK=/run/agent"}, adapterLaunch{})
	if !ok || slices.Contains(env, "SSH_AUTH_SOCK=/run/agent") {
		t.Fatalf("an undeclared variable passed: %q", env)
	}
}

// TestGuardEnvironmentOfTheRunner checks that the runner's own environment, which the guard reads
// when the agent supervisor gives none, still passes only the fixed names and the two variables of the
// service.
func TestGuardEnvironmentOfTheRunner(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/forwarded-agent")
	t.Setenv(AgentEnvironmentVariable, "SSH_AUTH_SOCK")
	env, ok := guardEnvironment(nil, adapterLaunch{})
	if !ok {
		t.Fatal("the guard refused the runner's environment")
	}
	if !slices.Contains(env, "XDG_RUNTIME_DIR=/run/user/1000") {
		t.Error("the runner's environment lost the user's runtime folder")
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "SSH_AUTH_SOCK=") || strings.HasPrefix(entry, AgentEnvironmentVariable+"=") {
			t.Errorf("the runner's own environment passed %q", strings.SplitN(entry, "=", 2)[0])
		}
	}
}
