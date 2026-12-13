// Package config finds the state folder and reads the settings of the client.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sysinfo"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
)

// StateDirVariable names the variable that overrides the state folder.
const StateDirVariable = "LGTM_CLIENT_STATE_DIR"

var (
	ErrNoStateDir      = errors.New("config: no state folder can be found")
	ErrSettingsInvalid = errors.New("config: settings are invalid")
)

// The limits of the setting agent_environment.
const (
	MaxAgentEnvironmentPairs      = 32
	MaxAgentEnvironmentValueBytes = 4096
)

// Settings holds the owner's choices.
type Settings struct {
	RepositoriesFolder string
	AgentLimit         uint32
	// AgentEnvironment holds the owner's pairs for the environment of every agent, each as
	// NAME=value, in the order of the names. It is nil when the owner lists none.
	AgentEnvironment []string
}

// refusedAgentEnvironmentPrefixes start the names that the runner keeps away from an agent on
// purpose: LGTM Studio's own variables, among them the variable of the tools' secret, the
// harnesses' own variables and the keys of an application programming interface. Antigravity
// owns its profile directories and the Google authentication variables. The cloud sign-in
// variables are refused by part 6, rule 79.
var refusedAgentEnvironmentPrefixes = []string{"LGTM_", "CLAUDE_", "CODEX_", "ANTHROPIC_", "OPENAI_",
	"AGY_", "GEMINI_", "GOOGLE_", "XDG_", "CURSOR_", "XAI_", "AWS_", "CLOUD_ML_"}

// RefusedAgentEnvironmentName reports whether an owner may not set the name for the agents. A
// name is refused when it controls the search path, home, session bus or an adapter's
// authentication request. A name
// is also refused when it starts with a refused prefix or is not a portable variable name.
func RefusedAgentEnvironmentName(name string) bool {
	if runtime.GOOS == "windows" {
		name = strings.ToUpper(name)
		switch name {
		case "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "APPDATA", "SYSTEMROOT", "COMSPEC", "PATHEXT", "TEMP", "TMP", "WSLENV":
			return true
		}
	}
	if name == "" || name == "PATH" || name == "HOME" || name == "DBUS_SESSION_BUS_ADDRESS" || name == "DEFAULT_AUTH_REQUEST" {
		return true
	}
	for i, r := range name {
		letter := r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return true
		}
	}
	for _, prefix := range refusedAgentEnvironmentPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func loadAgentEnvironment(value json.RawMessage) ([]string, error) {
	var pairs map[string]json.RawMessage
	if err := json.Unmarshal(value, &pairs); err != nil || pairs == nil {
		return nil, fmt.Errorf("%w: agent_environment must be an object of names and values", ErrSettingsInvalid)
	}
	if len(pairs) > MaxAgentEnvironmentPairs {
		return nil, fmt.Errorf("%w: agent_environment holds more than %d pairs", ErrSettingsInvalid, MaxAgentEnvironmentPairs)
	}
	env := make([]string, 0, len(pairs))
	for name, raw := range pairs {
		if RefusedAgentEnvironmentName(name) {
			return nil, fmt.Errorf("%w: agent_environment may not set %q", ErrSettingsInvalid, name)
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, fmt.Errorf("%w: the value of %q in agent_environment must be text", ErrSettingsInvalid, name)
		}
		if len(text) > MaxAgentEnvironmentValueBytes || strings.ContainsRune(text, 0) {
			return nil, fmt.Errorf("%w: the value of %q in agent_environment must be at most %d bytes without a NUL byte", ErrSettingsInvalid, name, MaxAgentEnvironmentValueBytes)
		}
		env = append(env, name+"="+text)
	}
	slices.SortFunc(env, func(a, b string) int {
		nameA, _, _ := strings.Cut(a, "=")
		nameB, _, _ := strings.Cut(b, "=")
		return strings.Compare(nameA, nameB)
	})
	return env, nil
}

// StateDir returns the configured state folder or the default under HOME.
func StateDir(getenv func(string) string) (string, error) {
	if dir := getenv(StateDirVariable); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("%w: %s must be an absolute path", ErrNoStateDir, StateDirVariable)
		}
		return dir, nil
	}
	if runtime.GOOS == "windows" {
		if dir := getenv("LOCALAPPDATA"); filepath.IsAbs(dir) {
			return filepath.Join(dir, "LGTM Studio", "client"), nil
		}
		return "", ErrNoStateDir
	}
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", ErrNoStateDir
	}
	return filepath.Join(home, ".local", "state", "lgtm-client"), nil
}

// defaultAgentLimit leaves one complete 256 MiB block for the machine and
// counts two agents for each other complete block. Keep the previous default
// when the system cannot report its memory.
func defaultAgentLimit(memoryBytes uint64) uint32 {
	if memoryBytes == 0 {
		return 4
	}
	blocks := memoryBytes / (256 << 20)
	if blocks < 2 {
		return 1
	}
	return uint32(min((blocks-1)*2, agentcapacity.Max))
}

// DefaultSettings returns the choices of a new install when the owner omits them. The owner
// decided on 2026-12-10 that the default repositories folder is ~/studio-test.
func DefaultSettings(home string) Settings {
	facts, _ := sysinfo.ReadFacts("")
	settings := Settings{AgentLimit: defaultAgentLimit(facts.MemoryBytes)}
	if filepath.IsAbs(home) {
		settings.RepositoriesFolder = filepath.Join(home, "studio-test")
	}
	return settings
}

// LegacyRepositoriesFolder returns the default repositories folder of installs before 2026-12-07,
// ~/lgtm/repositories, or an empty string without an absolute home.
func LegacyRepositoriesFolder(home string) string {
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "lgtm", "repositories")
}

// defaultRepositoriesFolder returns the repositories folder of a client whose settings name none.
// An existing install that used the earlier default keeps it: when ~/lgtm/repositories is a
// folder, it stays the repositories folder. Every other client uses ~/studio-test.
func defaultRepositoriesFolder(home, fallback string) string {
	if legacy := LegacyRepositoriesFolder(home); legacy != "" {
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			return legacy
		}
	}
	return fallback
}

// LoadSettings reads the versioned settings file and fills in omitted choices. Without
// repositories_folder, the folder is the one that defaultRepositoriesFolder chooses.
func LoadSettings(path, home string) (Settings, error) {
	settings := DefaultSettings(home)
	settings.RepositoriesFolder = defaultRepositoriesFolder(home, settings.RepositoriesFolder)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return Settings{}, err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrSettingsInvalid, err)
	}
	var version int
	if err := json.Unmarshal(fields["version"], &version); err != nil || version != 1 {
		return Settings{}, fmt.Errorf("%w: version must be 1", ErrSettingsInvalid)
	}
	for name, value := range fields {
		switch name {
		case "version":
		case "repositories_folder":
			var folder string
			if err := json.Unmarshal(value, &folder); err != nil {
				return Settings{}, fmt.Errorf("%w: repositories_folder must be a path", ErrSettingsInvalid)
			}
			if relative, ok := strings.CutPrefix(folder, "~/"); ok && filepath.IsAbs(home) {
				folder = filepath.Join(home, relative)
			}
			if !filepath.IsAbs(folder) {
				return Settings{}, fmt.Errorf("%w: repositories_folder must resolve to an absolute path", ErrSettingsInvalid)
			}
			settings.RepositoriesFolder = folder
		case "agent_limit":
			var limit uint32
			if err := json.Unmarshal(value, &limit); err != nil || limit < 1 || limit > agentcapacity.Max {
				return Settings{}, fmt.Errorf("%w: agent_limit must be from 1 to %d", ErrSettingsInvalid, agentcapacity.Max)
			}
			settings.AgentLimit = limit
		case "agent_environment":
			env, err := loadAgentEnvironment(value)
			if err != nil {
				return Settings{}, err
			}
			settings.AgentEnvironment = env
		default:
			return Settings{}, fmt.Errorf("%w: unknown field %q", ErrSettingsInvalid, name)
		}
	}
	return settings, nil
}
