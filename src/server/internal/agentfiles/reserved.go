package agentfiles

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// reservedPaths is the one constant list of the keys of each harness's document that belong to
// LGTM Studio (rule 10). A path is a list of keys from the document's root. The names under env
// that the guard refuses, and the tool servers of LGTM Studio, are checked by reservedKey.
var reservedPaths = map[string][][]string{
	HarnessClaude: {
		{"model"}, {"effortLevel"}, {"permissions", "defaultMode"}, {"apiKeyHelper"}, {"forceLoginMethod"},
		{"forceLoginOrgUUID"}, {"enabledPlugins"}, {"extraKnownMarketplaces"}, {"autoMemoryEnabled"},
		{"disableRemoteControl"}, {"remoteControlAtStartup"}, {"disableClaudeAiConnectors"},
	},
	HarnessCodex: {
		{"model"}, {"model_reasoning_effort"}, {"model_provider"}, {"model_providers"}, {"profile"}, {"profiles"},
		{"projects"}, {"approval_policy"}, {"sandbox_mode"}, {"sandbox_workspace_write"}, {"notify"},
		{"cli_auth_credentials_store"}, {"project_doc_max_bytes"}, {"project_doc_fallback_filenames"},
		{"developer_instructions"}, {"model_instructions_file"},
	},
	// The keys that part 7, rule 13, sets, apart from the usage statistics, and the model. The
	// names follow the settings of the Gemini command line program that part 7 pins; its builder
	// confirms them against the pinned release.
	HarnessGemini: {
		{"model"}, {"security", "auth", "selectedType"}, {"context", "fileName"}, {"general", "defaultApprovalMode"},
		{"extensions"}, {"general", "disableAutoUpdate"}, {"mcp", "allowed"},
	},
	HarnessCursor: {
		{"version"}, {"editor"}, {"permissions"}, {"approvalMode"}, {"attribution"}, {"model"},
	},
}

// refusedEnvironmentPrefixes start the names that the client's agent_environment refuses.
var refusedEnvironmentPrefixes = []string{"LGTM_", "CLAUDE_", "CODEX_", "ANTHROPIC_", "OPENAI_"}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// refusedEnvironmentName reports whether the guard refuses the variable in agent_environment:
// PATH, HOME, a name that is not portable, or a refused prefix.
func refusedEnvironmentName(name string) bool {
	if name == "" || name == "PATH" || name == "HOME" || len(name) > 128 || !environmentName.MatchString(name) {
		return true
	}
	for _, prefix := range refusedEnvironmentPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// reservedKey returns the path of the first reserved key that the document sets, in the order of
// the list and then of the names.
func reservedKey(harness string, table map[string]any) (string, bool) {
	for _, path := range reservedPaths[harness] {
		if has(table, path) {
			return strings.Join(path, "."), true
		}
	}
	key := serversKey(harness)
	servers, _ := table[key].(map[string]any)
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if reservedServer(harness, name) {
			return key + "." + name, true
		}
	}
	if harness == HarnessClaude {
		env, _ := table["env"].(map[string]any)
		names := make([]string, 0, len(env))
		for name := range env {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if refusedEnvironmentName(name) {
				return "env." + name, true
			}
		}
	}
	return "", false
}

// reservedServer follows Cursor's loose name matching (part 7, rule 33).
func reservedServer(harness, name string) bool {
	folded := strings.ToLower(name)
	return folded == "lgtm" || harness == HarnessCursor && strings.HasPrefix(folded, "lgtm")
}

// isReservedPath checks the same keys as reservedKey, one path at a time.
func isReservedPath(harness string, path []string) bool {
	for _, reserved := range reservedPaths[harness] {
		if slices.Equal(path, reserved) {
			return true
		}
	}
	if len(path) != 2 {
		return false
	}
	if key := serversKey(harness); key != "" && path[0] == key {
		return reservedServer(harness, path[1])
	}
	return harness == HarnessClaude && path[0] == "env" && refusedEnvironmentName(path[1])
}

// has reports whether the document sets the key at the path.
func has(table map[string]any, path []string) bool {
	current := table
	for i, key := range path {
		value, ok := current[key]
		if !ok {
			return false
		}
		if i == len(path)-1 {
			return true
		}
		next, ok := value.(map[string]any)
		if !ok {
			return false
		}
		current = next
	}
	return false
}
