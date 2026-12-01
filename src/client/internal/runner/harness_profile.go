package runner

import (
	"encoding/json"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The harnesses that the runner can start. An empty name means Claude Code.
const (
	claudeHarness = "claude"
	codexHarness  = "codex"
)

func knownHarness(name string) bool {
	return name == claudeHarness || name == codexHarness
}

// harnessPermissionMode maps a permission level to the mode that the harness's adapter offers.
//
// The modes of the Codex adapter 2.12.1 are read-only, workspace-write, agent and
// agent-full-access. Read-only asks before every change, so it serves both narrow levels.
func harnessPermissionMode(harness string, level linkv1.PermissionLevel) string {
	if harness != codexHarness {
		return permissionMode(level)
	}
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE:
		return "read-only"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING:
		return "workspace-write"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW:
		return "agent"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		return "agent-full-access"
	default:
		return ""
	}
}

// harnessRecognizedMode keeps the modes that a level maps to. Permission profiles of the
// owner's Codex configuration are not reported.
func harnessRecognizedMode(harness string) func(string) bool {
	if harness != codexHarness {
		return recognizedPermissionMode
	}
	return func(id string) bool {
		switch id {
		case "read-only", "workspace-write", "agent", "agent-full-access":
			return true
		}
		return false
	}
}

// harnessDefaultMode is the mode of the default level, Automatic review. A signed-in
// description must offer it.
func harnessDefaultMode(harness string) string {
	return harnessPermissionMode(harness, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
}

// harnessNewSessionParams returns the parameters of session/new for the harness.
// Both send no tool server of their own.
func harnessNewSessionParams(harness, directory string) any {
	if harness != codexHarness {
		return acpNewSessionParams(directory)
	}
	return map[string]any{"cwd": directory, "mcpServers": []any{}}
}

// harnessHasStartReport says whether every turn must begin with the adapter's start report.
// Only the Claude Code adapter sends one. A Codex turn is proved by its written prompt.
func harnessHasStartReport(harness string) bool {
	return harness != codexHarness
}

// codexSessionConfig is the configuration that the Codex adapter merges into every
// session through CODEX_CONFIG. Codex merges tables key by key, so an empty table cannot
// remove the owner's tool servers; these keys replace whole values.
//
//   - notify: no command of the owner runs after a turn.
//   - project_doc_max_bytes: no AGENTS.md of the repository is read, as Claude Code reads no CLAUDE.md.
func codexSessionConfig() string {
	data, _ := json.Marshal(map[string]any{
		"notify":                []string{},
		"project_doc_max_bytes": 0,
	})
	return string(data)
}

// codexEnvironment is the fixed environment that a Codex adapter receives beside the
// short list that every adapter receives.
func codexEnvironment(codex string) []string {
	env := []string{"NO_BROWSER=1", "CODEX_CONFIG=" + codexSessionConfig()}
	if codex != "" {
		env = append(env, "CODEX_PATH="+codex)
	}
	return env
}
