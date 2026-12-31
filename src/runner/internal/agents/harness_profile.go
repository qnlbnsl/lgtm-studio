package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

// The harnesses that the runner can start. An empty name means Claude Code.
const (
	claudeHarness = "claude"
	codexHarness  = "codex"
)

// harnessPermissionMode maps a permission level to the mode that the harness's profile names, or
// "" for a harness without a profile.
func harnessPermissionMode(harness string, level linkv1.PermissionLevel) string {
	return harnessProfileOf(harness).levelMode(level)
}

// harnessRecognizedMode keeps the modes that a level maps to. Other modes, such as the permission
// profiles of the owner's Codex configuration, are not reported.
func harnessRecognizedMode(harness string) func(string) bool {
	profile := harnessProfileOf(harness)
	return func(id string) bool {
		if profile == nil || id == "" {
			return false
		}
		for _, mode := range profile.levelModes {
			if mode == id {
				return true
			}
		}
		return false
	}
}

// harnessModeLevel returns the level whose mode the harness names by the identifier, or the
// unspecified level for a mode that no level maps to. A mode that serves several levels, such as
// Cursor's agent, has the lowest of them as its level.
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
		if profile := harnessProfileOf(harness); profile != nil {
			return profile.allowOnceMode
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

// harnessNewSessionParams returns the parameters of session/new of a session without a start's
// tools, instructions or attachments.
func harnessNewSessionParams(harness, directory string) any {
	profile := harnessProfileOf(harness)
	if profile == nil {
		return nil
	}
	return newSessionParams(profile, &acpSession{harness: harness}, directory)
}

// newSessionParams returns the parameters of session/new for the profile.
func newSessionParams(profile *harnessProfile, s *acpSession, directory string) map[string]any {
	if profile.sessionParams == nil {
		return plainSessionParams(s, directory)
	}
	return profile.sessionParams(s, directory)
}

// harnessCompactionCommand returns the text of the harness's own compaction command, which the
// agent supervisor writes as the prompt of a compaction by hand, or "" for a harness without one. The command
// belongs to the runner, never to the server. The pinned Claude Code adapter 0.113.0 passes the
// prompt /compact to Claude Code as its command, and the pinned Codex adapter 2.12.1 runs it as
// the turn command compact (classifyPrompt). Both run it as a turn.
func harnessCompactionCommand(harness string) string {
	if profile := harnessProfileOf(harness); profile != nil {
		return profile.compactionCommand
	}
	return ""
}

// harnessHasStartReport says whether every turn must begin with the adapter's start report.
// Only the Claude Code adapter sends one. A Codex turn is proved by its written prompt.
func harnessHasStartReport(harness string) bool {
	profile := harnessProfileOf(harness)
	return profile != nil && profile.startReport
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
// configuration of CODEX_CONFIG on as it is (createSessionConfig). The agent supervisor therefore names no
// MCP server in a Codex session and gives Codex the whole table here, so that a call of lgtm waits
// as long as the runner holds it (issue 1861). Codex starts a tool server with an empty
// environment and does not expand a reference, so the table holds the launch ticket's value.
func codexSessionConfig(tools *acpToolServer) string {
	return codexLaunchConfig(tools, false)
}

func codexLaunchConfig(tools *acpToolServer, globalChat bool) string {
	// Codex 0.172.0 treats multi_agent as the version 1 fallback. A model
	// can select another version, and version 2 overrides agents.enabled.
	features := map[string]bool{"multi_agent": false, "multi_agent_v2": false, "multi_agent_v2_dynamic_tools": false}
	config := map[string]any{
		"agents":                      map[string]bool{"enabled": false},
		"features":                    features,
		"notify":                      []string{},
		"project_doc_max_bytes":       0,
		"check_for_update_on_startup": false,
	}
	if globalChat {
		features["shell_tool"], features["unified_exec"] = false, false
		config["web_search"] = "disabled"
		config["shell_environment_policy"] = map[string]string{"inherit": "none"}
	}
	// Only the Architecture and starter chats receive their scoped tool servers.
	// Its shell, its search and its other agents stay off.
	if tools != nil {
		config["mcp_servers"] = map[string]any{toolsServerName: map[string]any{
			"command":          tools.Command,
			"args":             append([]string{}, tools.Args...),
			"env":              map[string]string{toolsTicketVariable: tools.Ticket},
			"tool_timeout_sec": codexToolTimeout.Seconds(),
		}}
	}
	data, _ := json.Marshal(config)
	return string(data)
}

// codexToolTimeout is the time limit of one call of the server lgtm on Codex. Codex ends a call
// after 300 seconds when its server sets none. The runner holds a call for up to 10 minutes while
// the server is away, and the limit leaves the runner's own answer time to arrive.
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
func codexEnvironment(codex string, tools *acpToolServer, globalChat bool) []string {
	env := []string{"NO_BROWSER=1", "CODEX_CONFIG=" + codexLaunchConfig(tools, globalChat)}
	if codex != "" {
		env = append(env, "CODEX_PATH="+codex)
	}
	return env
}

// codexLaunchEnvironment is the fixed environment of a Codex launch: the harness folder of its
// sign-in, and the variables of codexEnvironment.
func codexLaunchEnvironment(launch adapterLaunch) []string {
	var env []string
	if signIn := launch.SignIn; signIn != nil && signIn.Home != "" {
		env = append(env, "CODEX_HOME="+signIn.Home)
	}
	return append(env, codexEnvironment(launch.CodexOverride, launch.Tools, launch.Sandbox != nil && launch.Sandbox.GlobalChat)...)
}

// Claude Code calls its launcher Agent in model requests and Task in
// the initial tool list. A workflow can launch helpers independently.
// SendMessage can resume an earlier helper.
func claudeHelperTools() []string {
	return []string{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage"}
}

// claudeEnvironment is the fixed environment of a Claude Code launch: the harness folder and the
// token of its sign-in, the pinned Claude Code, and the settings that keep the owner's memory,
// connectors and updates away from an agent.
func claudeEnvironment(launch adapterLaunch) []string {
	var env []string
	if signIn := launch.SignIn; signIn != nil {
		if signIn.Home != "" {
			env = append(env, "CLAUDE_CONFIG_DIR="+signIn.Home)
		}
		if signIn.ClaudeToken != "" {
			env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+signIn.ClaudeToken)
		}
	}
	if launch.ClaudeOverride != "" {
		env = append(env, "CLAUDE_CODE_EXECUTABLE="+launch.ClaudeOverride)
	}
	// A command may use a subdirectory, but every new ACP turn must
	// prove the original checkout. Keep native terminal navigation unchanged.
	if launch.Native == nil {
		env = append(env, "CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=1")
	}
	return append(env,
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		// Claude Code 2.1.331 checks this for both explicit and automatic background
		// launches. Adapter 0.113.0 gates task updates on asyncTasks, which we do
		// not negotiate. A shell exit after a turn cannot reliably wake the lead.
		"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1",
		"CLAUDE_CODE_DISABLE_WORKFLOWS=1",
		"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=0",
		"ENABLE_CLAUDEAI_MCP_SERVERS=false",
		"DISABLE_AUTOUPDATER=1",
	)
}

// claudeCreditSetting is the setting of the pinned Claude Code that turns its credit lines off: the
// attribution texts of a commit and of a pull request, both empty. The companion of the adapter
// 0.113.0 reads attribution.commit and attribution.pr from its merged settings, and an empty text
// leaves out the Co-Authored-By: trailer of a commit and the "Generated with" line of a pull
// request. Its older setting includeCoAuthoredBy is deprecated there.
//
// The setting travels in the session's own settings (`_meta.claudeCode.options.settings`), which
// Claude Code reads as the settings of its command line, even when a session
// without agent files has no settings sources.
func claudeCreditSetting() map[string]string {
	return map[string]string{"commit": "", "pr": ""}
}

// claudeSessionSettings applies to both the adapter and interactive Claude Code.
// Enabling the user source for a managed profile also lets Claude Code 2.1.331
// load skills and plugins from the signed-in account. Turn off that sync at
// launch so only the pinned and explicitly managed skills can load (issue 2205).
func claudeSessionSettings(removeCredits bool) map[string]any {
	settings := map[string]any{
		"disableRemoteControl":      true,
		"remoteControlAtStartup":    false,
		"disableClaudeAiConnectors": true,
		"syncClaudeAiSkills":        false,
		"syncClaudeAiPlugins":       false,
		"autoMemoryEnabled":         false,
	}
	if removeCredits {
		settings["attribution"] = claudeCreditSetting()
	}
	return settings
}

// withGitIdentity returns the agent supervisor's environment of a start with the identity of the account that
// pushes, which the guard passes to the adapter because the declaration names it. When the identity
// asks for signing and keyPath names the machine's signing key, the environment also signs commits
// and tags with that key through GIT_CONFIG_COUNT, after any settings that the owner's pairs hold;
// the owner decided on 2026-12-07 that Studio's commits are signed this way, not through the
// repository's settings. A start without an identity keeps the environment as it is, and the
// checkout's own Git identity stays. An environment that the agent supervisor does not choose is the
// runner's own, without a declaration of its own.
func withGitIdentity(env []string, identity *linkv1.GitIdentity, keyPath string) []string {
	if identity == nil || !folders.ValidIdentity(identity) {
		return env
	}
	if env == nil {
		env = withoutAgentEnvironmentDeclaration(os.Environ())
	}
	declared := ""
	if value, ok := gitenv.Lookup(env, AgentEnvironmentVariable); ok {
		declared = value
	}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, AgentEnvironmentVariable+"=")
	})
	result := signing.IdentityEnvironment(env, identity, keyPath)
	names := strings.Fields(declared)
	added := slices.Clone(signing.IdentityNames)
	if count, ok := gitenv.Lookup(result, "GIT_CONFIG_COUNT"); ok && identity.GetSign() && keyPath != "" {
		// The guard passes only declared names, so every setting is declared with its count.
		added = append(added, "GIT_CONFIG_COUNT")
		n, _ := strconv.Atoi(count)
		for i := range n {
			added = append(added, "GIT_CONFIG_KEY_"+strconv.Itoa(i), "GIT_CONFIG_VALUE_"+strconv.Itoa(i))
		}
	}
	for _, name := range added {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return append(result, AgentEnvironmentVariable+"="+strings.Join(names, " "))
}
