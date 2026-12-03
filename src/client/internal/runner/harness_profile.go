package runner

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

// harnessModeLevel returns the level whose mode the harness names by the identifier, or the
// unspecified level for a mode that no level maps to. Codex's read-only serves two levels, and the
// lower one is its level.
func harnessModeLevel(harness, mode string) linkv1.PermissionLevel {
	for level := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY; level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS; level++ {
		if mode != "" && harnessPermissionMode(harness, level) == mode {
			return level
		}
	}
	return linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
}

// requestOptionMode returns the mode that an option of a request to change the mode sets, or ""
// when the option sets no mode that the runner knows.
//
// The pinned Claude Code adapter 0.113.0 names the options of leaving plan mode exit-plan-default,
// exit-plan-accept-edits, exit-plan-auto and exit-plan-bypass. Its options that also clear the
// context (exit-plan-clear-*) deny the call and start over, so they set no mode here. Its request
// to enter plan mode offers allow-once, which sets plan. An option named by the mode itself, the
// shape of earlier releases, sets that mode.
func requestOptionMode(harness, option string) string {
	switch option {
	case "exit-plan-default":
		return "default"
	case "exit-plan-accept-edits":
		return "acceptEdits"
	case "exit-plan-auto":
		return "auto"
	case "exit-plan-bypass":
		return "bypassPermissions"
	case "allow-once":
		if harness != codexHarness {
			return "plan"
		}
		return ""
	}
	if harnessModeLevel(harness, option) != linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED {
		return option
	}
	return ""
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

// harnessCompactionCommand returns the text of the harness's own compaction command, which the
// runner writes as the prompt of a compaction by hand, or "" for a harness without one. The command
// belongs to the client, never to the server. The pinned Claude Code adapter 0.113.0 passes the
// prompt /compact to Claude Code as its command, and the pinned Codex adapter 2.12.1 runs it as
// the turn command compact (classifyPrompt). Both run it as a turn.
func harnessCompactionCommand(harness string) string {
	switch harness {
	case "", claudeHarness, codexHarness:
		return "/compact"
	}
	return ""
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
//   - mcp_servers: for a start with tools, only the server lgtm, with the time limit of one call.
//
// The pinned Codex adapter 2.12.1 copies only command, args and env of a session's MCP server into
// Codex's configuration (prepareMcpServer). When the session names no MCP server, it passes the
// configuration of CODEX_CONFIG on as it is (createSessionConfig). The runner therefore names no
// MCP server in a Codex session and gives Codex the whole table here, so that a call of lgtm waits
// as long as the client holds it (issue 1861). Codex starts a tool server with an empty
// environment and does not expand a reference, so the table holds the secret's value.
func codexSessionConfig(tools *acpToolServer) string {
	config := map[string]any{
		"notify":                []string{},
		"project_doc_max_bytes": 0,
	}
	if tools != nil {
		config["mcp_servers"] = map[string]any{toolsServerName: map[string]any{
			"command":          tools.Command,
			"args":             append([]string{}, tools.Args...),
			"env":              map[string]string{toolsSecretVariable: tools.Secret},
			"tool_timeout_sec": codexToolTimeout.Seconds(),
		}}
	}
	data, _ := json.Marshal(config)
	return string(data)
}

// codexToolTimeout is the time limit of one call of the server lgtm on Codex. Codex ends a call
// after 300 seconds when its server sets none. The client holds a call for up to 10 minutes while
// the server is away, and the limit leaves the client's own answer time to arrive.
const codexToolTimeout = 12 * time.Minute

// withCodexSearchPath returns the environment with the folder of the pinned ripgrep first on its
// search path, as Codex's own package puts its folder codex-path first (issue 1856). Codex passes
// its search path on to an agent's commands. An environment without a search path keeps the
// system's default, and gets no folder.
func withCodexSearchPath(env []string, folder string) []string {
	if folder == "" {
		return env
	}
	env = slices.Clone(env)
	for i, entry := range env {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			env[i] = "PATH=" + folder + string(filepath.ListSeparator) + value
			break
		}
	}
	return env
}

// codexEnvironment is the fixed environment that a Codex adapter receives beside the
// short list that every adapter receives.
func codexEnvironment(codex string, tools *acpToolServer) []string {
	env := []string{"NO_BROWSER=1", "CODEX_CONFIG=" + codexSessionConfig(tools)}
	if codex != "" {
		env = append(env, "CODEX_PATH="+codex)
	}
	return env
}
