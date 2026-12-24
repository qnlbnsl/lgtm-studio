package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

const (
	cursorHarness        = "cursor"
	cursorConfigName     = "cli-config.json"
	cursorMCPName        = "mcp.json"
	cursorServerNameFile = "lgtm-server-name"
)

var cursorProfile = &harnessProfile{
	name:                    cursorHarness,
	levelModes:              [5]string{"ask", "agent", "agent", "agent", "agent"},
	allowOnceMode:           "ask",
	setModelMethod:          "session/set_model",
	environment:             cursorEnvironment,
	toolTicketInEnvironment: true,
	questionInTitle:         true,
	noTurnUsage:             true,
	resolver:                func(r *Runner) func(context.Context, bool) (adapterLaunch, error) { return r.cursor },
}

// HarnessModelAllowed screens fast model variants at every entry that knows the harness.
func HarnessModelAllowed(harness, model string) bool {
	if harness == antigravityHarness {
		variant := strings.ToLower(model)
		return !slices.Contains(strings.FieldsFunc(variant, func(r rune) bool {
			return r == '-' || r == '_' || r == '.' || r == '[' || r == ']' || r == ',' || r == '='
		}), "fast")
	}
	if harness != cursorHarness {
		return true
	}
	_, parameters, found := strings.Cut(model, "[")
	if !found {
		return true
	}
	for parameter := range strings.SplitSeq(strings.TrimSuffix(parameters, "]"), ",") {
		key, value, _ := strings.Cut(parameter, "=")
		if strings.EqualFold(strings.TrimSpace(key), "fast") && strings.EqualFold(strings.TrimSpace(value), "true") {
			return false
		}
	}
	return true
}

func cursorEnvironment(launch adapterLaunch) []string {
	signIn := launch.SignIn
	if signIn == nil || signIn.Home == "" {
		return nil
	}
	home := signIn.Home
	env := []string{
		"HOME=" + home,
		"CURSOR_CONFIG_DIR=" + home,
		"CURSOR_DATA_DIR=" + home,
		"NODE_COMPILE_CACHE=" + filepath.Join(home, "compile-cache"),
	}
	if launch.Sandbox != nil {
		env = append(env, "GIT_CONFIG_GLOBAL="+filepath.Join(launch.Sandbox.Home, ".gitconfig"))
	}
	if runtime.GOOS == "linux" {
		env = append(env, "XDG_CONFIG_HOME="+filepath.Join(home, "xdg"))
	}
	if signIn.APIKey != "" {
		env = append(env, "AGENT_CLI_CREDENTIAL_STORE=memory", "CURSOR_API_KEY="+signIn.APIKey)
	} else {
		env = append(env, "AGENT_CLI_CREDENTIAL_STORE=file")
	}
	if cursorLoginLaunch(launch) {
		env = append(env, "NO_BROWSER=1", "NO_OPEN_BROWSER=1")
	}
	return env
}

// Cursor's ACP authenticate method opens a browser on the runner host. Its login
// subcommand prints an approval link and waits for the same account in the terminal.
func cursorRegistryBrowserLogin(launch adapterLaunch, method acpAuthMethod) bool {
	return launch.Registry && launch.Harness == cursorHarness && launch.RegistryBundle != "" &&
		filepath.Base(launch.Program) == "cursor-agent" && slices.Equal(launch.Args, []string{"acp"}) &&
		method.Type == "agent" && method.ID == "cursor_login"
}

func localizeCursorRegistryHome(doc registryhome.Document) bool {
	if doc.Agent != cursorHarness {
		return true
	}
	local, foreign := ".config/cursor/auth.json", ".cursor/auth.json"
	if runtime.GOOS == "darwin" {
		local, foreign = foreign, local
	}
	return moveRegistryFile(doc, local, foreign)
}

func cursorLoginAddress(address string) bool {
	u, err := url.Parse(address)
	if err != nil || !registryWebAddress(address) || u.Host != "cursor.com" || u.Path != "/loginDeepControl" || u.Fragment != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Get("challenge") == "" || q.Get("uuid") == "" {
		return false
	}
	for key := range q {
		switch key {
		case "challenge", "uuid", "mode", "redirectTarget", "supportsSelectedTeamLogin":
		default:
			return false
		}
	}
	return true
}

func cursorLoginLaunch(launch adapterLaunch) bool {
	return len(launch.Args) == 1 && launch.Args[0] == "login"
}

func cursorApproval(level linkv1.PermissionLevel) (string, []string) {
	allow := []string{}
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		return "unrestricted", allow
	case linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW:
		return "auto-review", allow
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING:
		allow = append(allow, "Write(**)")
	}
	return "allowlist", allow
}

func cursorMCPNameFor(home string) (string, error) {
	path := filepath.Join(home, cursorServerNameFile)
	data, err := readPrivateFile(path, 64)
	if errors.Is(err, os.ErrNotExist) {
		var id [16]byte
		rand.Read(id[:])
		name := "lgtm-" + hex.EncodeToString(id[:])
		if err := writePrivateFile(home, cursorServerNameFile, []byte(name)); err != nil {
			return "", err
		}
		return name, nil
	}
	name := string(data)
	if id, ok := strings.CutPrefix(name, "lgtm-"); ok && len(id) == 32 {
		if _, decodeErr := hex.DecodeString(id); err == nil && decodeErr == nil {
			return name, nil
		}
	}
	return "", errHarnessHome
}

func writeCursorConfig(home, server string, level linkv1.PermissionLevel) error {
	config, err := readCursorComposed(home, cursorConfigName)
	if err != nil {
		return err
	}
	mode, allow := cursorApproval(level)
	if server != "" {
		allow = append(allow, "Mcp("+server+":*)")
	}
	// LGTM Studio's own keys win over the levels' composition (stage 2, part 10, rule 15).
	config["version"] = 1
	config["editor"] = map[string]bool{"vimMode": false}
	config["approvalMode"] = mode
	config["permissions"] = map[string][]string{"allow": allow, "deny": {}}
	config["attribution"] = map[string]bool{"attributeCommitsToAgent": false, "attributePRsToAgent": false}
	delete(config, "model")
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	return writePrivateFile(home, cursorConfigName, data)
}

// readCursorComposed reads a JSON object that the agent files of the start wrote into the folder,
// or an empty object when the start has none. The file is never followed through a link.
func readCursorComposed(home, name string) (map[string]any, error) {
	data, err := readPrivateFile(filepath.Join(home, name), maxAgentFilesBytes)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	var document map[string]any
	if err != nil || json.Unmarshal(data, &document) != nil || document == nil {
		return nil, errHarnessHome
	}
	return document, nil
}

// cursorOwnerServers returns the tool servers of the start's composed mcp.json, without any server
// whose name Cursor would match to LGTM Studio's own (part 7, rule 33).
func cursorOwnerServers(home string) (map[string]any, error) {
	document, err := readCursorComposed(home, cursorMCPName)
	if err != nil {
		return nil, err
	}
	servers := map[string]any{}
	listed, ok := document["mcpServers"].(map[string]any)
	if !ok && len(document) != 0 {
		return nil, errAgentFileServers
	}
	for name, server := range listed {
		if strings.HasPrefix(strings.ToLower(name), "lgtm") {
			continue
		}
		entry, _ := server.(map[string]any)
		command, _ := entry["command"].(string)
		address, _ := entry["url"].(string)
		if !acpIdentifier(name, 256) || command == "" && address == "" {
			return nil, errAgentFileServers
		}
		servers[name] = server
	}
	return servers, nil
}

// prepareCursorLaunch writes the settings before the guard starts. It merges LGTM Studio's keys over
// the composed cli-config.json and its tool server into the composed mcp.json of the start's agent
// files. The tool file names the single-use ticket by reference, so the ticket lives only in the
// guard's environment.
func prepareCursorLaunch(launch adapterLaunch, level linkv1.PermissionLevel) error {
	if launch.SignIn == nil || launch.SignIn.Home == "" {
		return errHarnessHome
	}
	home := launch.SignIn.Home
	// The owner's tool servers of the levels stay beside LGTM Studio's own (stage 2, part 10, rule 18).
	servers, err := cursorOwnerServers(home)
	if err != nil {
		return err
	}
	server := ""
	if tools := launch.Tools; tools != nil {
		server, err = cursorMCPNameFor(home)
		if err != nil {
			return err
		}
		servers[server] = map[string]any{
			"command": tools.Command, "args": tools.Args,
			"env": map[string]string{toolsTicketVariable: "${" + toolsTicketVariable + "}"},
		}
	}
	if len(servers) != 0 {
		data, err := json.Marshal(map[string]any{"mcpServers": servers})
		if err != nil {
			return err
		}
		if err := writePrivateFile(home, cursorMCPName, data); err != nil {
			return err
		}
	} else if err := os.Remove(filepath.Join(home, cursorMCPName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := exposeCursorMCPConfig(home, len(servers) != 0); err != nil {
		return err
	}
	return writeCursorConfig(home, server, level)
}

// The pinned ACP loader reads the user server list under HOME, separately from its CLI settings.
// A Darwin session links this directory to its machine credentials, so it must stay free of an
// agent's server configuration.
func exposeCursorMCPConfig(home string, enabled bool) error {
	dir := filepath.Join(home, ".cursor")
	info, err := os.Lstat(dir)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) && !enabled {
		return nil
	}
	if _, err := privateHarnessFolder(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, cursorMCPName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if enabled {
		return os.Symlink(filepath.Join("..", cursorMCPName), path)
	}
	return nil
}

func permittedModelOptions(harness string, config acpConfig) acpConfig {
	var allowed []acpConfigChoice
	config.choices(func(choice acpConfigChoice) bool {
		if HarnessModelAllowed(harness, choice.ID) {
			allowed = append(allowed, choice)
		}
		return false
	})
	config.Options = allowed
	return config
}

// cursorPromptBlocks puts the role instructions before the first prompt of a program. Cursor takes no
// system prompt, so a resumed session and a session whose conversation was compacted get them again
// with the next prompt.
func (s *acpSession) cursorPromptBlocks(blocks []map[string]string) []map[string]string {
	if s.harness != cursorHarness || s.cursorRoleSent.Load() || s.setup.Instructions == "" {
		return blocks
	}
	role := map[string]string{"type": "text", "text": "[Role instructions] " + s.setup.Instructions}
	return slices.Insert(blocks, 0, role)
}
