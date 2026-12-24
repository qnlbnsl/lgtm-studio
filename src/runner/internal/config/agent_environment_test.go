package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestAgentEnvironmentSetting checks item C10-1: the setting agent_environment is an object of
// names and values, which the runner keeps in the order of the names.
func TestAgentEnvironmentSetting(t *testing.T) {
	t.Parallel()
	got, err := LoadSettings(writeSettings(t, `{"version":1,"agent_environment":{"SSH_AUTH_SOCK":"/run/user/1000/ssh-agent.socket","GIT_SSH_COMMAND":"ssh -o BatchMode=yes","EMPTY":""}}`), "/home/u")
	if err != nil {
		t.Fatalf("a valid agent_environment was refused: %v", err)
	}
	want := []string{"EMPTY=", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket"}
	if !slices.Equal(got.AgentEnvironment, want) {
		t.Fatalf("agent_environment: got %q, want %q", got.AgentEnvironment, want)
	}
	if got.AgentLimit != DefaultSettings("/home/u").AgentLimit || got.RepositoriesFolder != "/home/u/studio-test" {
		t.Fatalf("agent_environment changed the other defaults: %+v", got)
	}

	if got, err := LoadSettings(writeSettings(t, `{"version":1}`), "/home/u"); err != nil || got.AgentEnvironment != nil {
		t.Fatalf("without the setting: got %q, %v; want no pairs", got.AgentEnvironment, err)
	}

	max := make([]string, 0, MaxAgentEnvironmentPairs)
	for i := range MaxAgentEnvironmentPairs {
		max = append(max, fmt.Sprintf(`"NAME_%02d":"%s"`, i, strings.Repeat("v", MaxAgentEnvironmentValueBytes)))
	}
	if got, err := LoadSettings(writeSettings(t, `{"version":1,"agent_environment":{`+strings.Join(max, ",")+`}}`), "/home/u"); err != nil || len(got.AgentEnvironment) != MaxAgentEnvironmentPairs {
		t.Fatalf("32 pairs of 4 KiB values were refused: %v", err)
	}
}

// TestAgentEnvironmentRefusals checks that a refused name, a malformed name and a pair past
// the limits stop the settings from loading, and that the error names the refused name.
func TestAgentEnvironmentRefusals(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"PATH", "HOME", "LGTM_TOOLS_SECRET", "LGTM_RUNNER_STATE_DIR",
		"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_HOME", "ANTHROPIC_API_KEY", "OPENAI_API_KEY",
	} {
		_, err := LoadSettings(writeSettings(t, `{"version":1,"agent_environment":{"SSH_AUTH_SOCK":"/s","`+name+`":"x"}}`), "/home/u")
		if !errors.Is(err, ErrSettingsInvalid) || !strings.Contains(err.Error(), name) {
			t.Errorf("the name %s: got %v; want a refusal that names it", name, err)
		}
	}

	over := make([]string, 0, MaxAgentEnvironmentPairs+1)
	for i := range MaxAgentEnvironmentPairs + 1 {
		over = append(over, fmt.Sprintf(`"NAME_%02d":"v"`, i))
	}
	bad := map[string]string{
		"empty name":        `{"":"v"}`,
		"name with equals":  `{"A=B":"v"}`,
		"name with a digit": `{"1A":"v"}`,
		"name with a space": `{"A B":"v"}`,
		"value not text":    `{"A":1}`,
		"value with NUL":    `{"A":"x\u0000y"}`,
		"value over 4 KiB":  `{"A":"` + strings.Repeat("v", MaxAgentEnvironmentValueBytes+1) + `"}`,
		"33 pairs":          `{` + strings.Join(over, ",") + `}`,
		"not an object":     `["A=v"]`,
	}
	for label, object := range bad {
		if got, err := LoadSettings(writeSettings(t, `{"version":1,"agent_environment":`+object+`}`), "/home/u"); !errors.Is(err, ErrSettingsInvalid) {
			t.Errorf("%s: got %q, %v; want ErrSettingsInvalid", label, got.AgentEnvironment, err)
		}
	}
}

// TestAgentEnvironmentNameRule checks the rule that the runner's guard shares with the settings.
func TestAgentEnvironmentNameRule(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"SSH_AUTH_SOCK", "GIT_SSH_COMMAND", "_X", "lower_case", "LGTMX", "CLAUDE"} {
		if RefusedAgentEnvironmentName(name) {
			t.Errorf("the name %s was refused", name)
		}
	}
	for _, name := range []string{"", "PATH", "HOME", "LGTM_TOOLS_SECRET", "LGTM_", "CLAUDE_X", "CODEX_X", "ANTHROPIC_X", "OPENAI_X", "A=B", "9A", "A-B", "A\x00"} {
		if !RefusedAgentEnvironmentName(name) {
			t.Errorf("the name %q was allowed", name)
		}
	}
}
