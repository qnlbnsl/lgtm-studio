package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	antigravityFileStorage   = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1"
	antigravityHarness       = "antigravity"
	antigravityProfileDir    = ".gemini/antigravity-cli"
	antigravitySettings      = antigravityProfileDir + "/settings.json"
	antigravitySkills        = ".gemini/config/skills"
	antigravityRules         = ".gemini/config/rules"
	antigravityOwnerSettings = "lgtm-antigravity-settings.json"
)

var errAntigravityNotAdmitted = fmt.Errorf("%w: Antigravity's pinned target is not admitted", errGuardAdapter)

// A verified installation can still lack evidence for the tool relay on this platform.
var errAntigravityToolsUnavailable = acpDiagnostic{
	acpStartError: acpSetupFailed,
	message:       "Studio has not verified Antigravity tools on this platform. Choose another machine or harness for this project.",
}

var antigravityProfile = &harnessProfile{
	name:             antigravityHarness,
	nativeRegistryID: "antigravity-acp",
	levelModes:       [5]string{"plan", "default", "accept-edits", "accept-edits", "accept-edits"},
	sessionParams:    antigravitySessionParams,
	environment:      antigravityEnvironment,
	resolver:         func(r *Runner) func(context.Context, bool) (adapterLaunch, error) { return r.antigravity },
}

var antigravityXDG = []struct{ variable, folder string }{
	{"XDG_CONFIG_HOME", ".config"}, {"XDG_DATA_HOME", ".local/share"},
	{"XDG_STATE_HOME", ".local/state"}, {"XDG_CACHE_HOME", ".cache"}, {"XDG_RUNTIME_DIR", ".runtime"},
}

func antigravityEnvironment(launch adapterLaunch) []string {
	env := []string{"AGY_CLI_DISABLE_AUTO_UPDATE=true", antigravityFileStorage}
	if launch.SignIn == nil || launch.SignIn.Home == "" {
		return env
	}
	home := launch.SignIn.Home
	env = append(env, "HOME="+home)
	for _, item := range antigravityXDG {
		env = append(env, item.variable+"="+filepath.Join(home, item.folder))
	}
	if launch.Sandbox != nil {
		env = append(env, "GIT_CONFIG_GLOBAL="+filepath.Join(launch.Sandbox.Home, ".gitconfig"))
	}
	return env
}

func prepareAntigravityDirectories(home string) error {
	for _, directory := range []string{".gemini", antigravityProfileDir, ".gemini/config", ".gemini/skills", antigravityProfileDir + "/skills", ".local"} {
		if _, err := privateHarnessFolder(filepath.Join(home, directory)); err != nil {
			return err
		}
	}
	for _, item := range antigravityXDG {
		if _, err := privateHarnessFolder(filepath.Join(home, item.folder)); err != nil {
			return err
		}
	}
	config := antigravityConfigHome(home)
	if config != filepath.Join(home, ".config") {
		for _, dir := range []string{filepath.Dir(config), config} {
			if _, err := privateHarnessFolder(dir); err != nil {
				return err
			}
		}
	}
	_, err := privateHarnessFolder(filepath.Join(config, "antigravity"))
	return err
}

func antigravityToolNames(set linkv1.AgentToolSet) []string {
	switch set {
	case linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD:
		return leadToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER:
		return workerToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY:
		return repositoryToolNames
	default:
		return nil
	}
}

func writeAntigravitySettings(home, workspace, server string, level linkv1.PermissionLevel, signIn *harnessSignIn, toolNames []string) error {
	mode := harnessPermissionMode(antigravityHarness, level)
	if mode == "" || !filepath.IsAbs(workspace) {
		return errHarnessHome
	}
	for _, name := range []string{"AGENTS.md", "GEMINI.md"} {
		if err := writePrivateFile(filepath.Join(home, ".gemini"), name, nil); err != nil {
			return err
		}
	}
	permission := "request-review"
	allow := []string{"read_file(" + workspace + ")"}
	ask := []string{}
	deny := []string{"read_file(" + home + ")", "read_url(*)", "execute_url(*)", "unsandboxed(*)"}
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY:
		deny = append(deny, "write_file(*)", "command(*)")
	case linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE:
		ask = append(ask, "write_file(*)", "command(*)")
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW:
		allow = append(allow, "write_file("+workspace+")")
		ask = append(ask, "command(*)")
	case linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		permission = "always-proceed"
		allow = append(allow, "write_file("+workspace+")", "command(*)")
	}
	if server == "" {
		deny = append(deny, "mcp(*)")
	} else {
		for _, name := range toolNames {
			allow = append(allow, "mcp("+server+"/"+name+")")
		}
		// Ask outranks the allow list. The client answers only exact calls from its grant.
		ask = append(ask, "mcp(*)")
	}
	settings := map[string]any{}
	data, err := readPrivateFile(filepath.Join(home, antigravityOwnerSettings), maxAgentFilesPage)
	if err == nil {
		if json.Unmarshal(data, &settings) != nil || settings == nil {
			return errHarnessHome
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Owner settings can customize presentation. Launch policy and discovery sources belong to the client.
	for key := range settings {
		switch key {
		case "colorScheme", "altScreenMode", "notifications", "vimMode", "screenReaderMode":
		default:
			delete(settings, key)
		}
	}
	settings["agentMode"], settings["toolPermission"] = mode, permission
	settings["enableTerminalSandbox"] = true
	settings["trustedWorkspaces"] = []string{workspace}
	settings["permissions"] = map[string][]string{"allow": allow, "ask": ask, "deny": deny}
	if signIn != nil && signIn.APIKey != "" {
		settings["modelProvider"] = "gemini"
	}
	data, err = json.Marshal(settings)
	if err != nil {
		return err
	}
	return writePrivateFile(filepath.Join(home, antigravityProfileDir), "settings.json", data)
}

func antigravitySessionParams(s *acpSession, directory string) map[string]any {
	params := plainSessionParams(s, directory)
	if s.setup.Instructions != "" {
		params["_meta"] = map[string]any{"antigravity": map[string]any{
			"systemPrompt": map[string]string{"append": s.setup.Instructions},
		}}
	}
	if tools := s.setup.Tools; tools != nil {
		params["mcpServers"] = []any{map[string]any{
			"name": s.setup.agyServer, "command": tools.Command,
			"args": append([]string{}, tools.Args...),
			"env":  []map[string]string{{"name": toolsTicketVariable, "value": tools.Ticket}},
		}}
	}
	return params
}

func (s *acpSession) antigravityAllowsTool(name string) bool {
	if s.setup.Tools == nil || s.setup.agyServer == "" {
		return false
	}
	tool, ok := strings.CutPrefix(name, "mcp_"+s.setup.agyServer+"_")
	return ok && slices.Contains(s.setup.agyTools, tool)
}

func newAntigravityToolName() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "lgtm-" + hex.EncodeToString(raw[:]), nil
}

func readAntigravityOptions(d *acpDecoder, depth int) ([]acpConfig, error) {
	var options []acpConfig
	err := acpReadValue(d, depth, func(raw []byte) error {
		if json.Unmarshal(raw, &options) != nil {
			return errACPFrame
		}
		return nil
	})
	return options, err
}

func antigravityCurrentChoices(config []acpConfig) acpCurrentChoices {
	return acpCurrentChoices{
		mode:   selectHarnessConfig(antigravityHarness, config, "mode").Current,
		model:  selectHarnessConfig(antigravityHarness, config, "model").Current,
		effort: selectHarnessConfig(antigravityHarness, config, "thought_level").Current,
	}
}

func (s *acpSession) recordAntigravityOptions(config []acpConfig) {
	if config == nil {
		return
	}
	model := selectHarnessConfig(antigravityHarness, config, "model")
	effort := selectHarnessConfig(antigravityHarness, config, "thought_level")
	c := &s.choices
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.configured && model.offers(model.Current) && s.safeKey(model.Current) {
		c.model, c.effort = model, effort
		c.current.model = model.Current
		c.current.effort = ""
		if effort.offers(effort.Current) && s.safeKey(effort.Current) {
			c.current.effort = effort.Current
		}
	}
}
