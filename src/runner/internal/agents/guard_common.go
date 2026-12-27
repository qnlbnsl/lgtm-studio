package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
)

type guardSpec struct {
	Helper       string
	Launch       adapterLaunch
	Directory    *os.File
	Env          []string
	JournalPath  string
	StartupLimit time.Duration
	// Terminal is the pseudo-terminal of a sign-in program (signin_terminal.go). The program uses it
	// as its standard input, output and error, and Input and Output stay nil. The caller keeps it.
	Terminal *os.File
	// CommandFileLimit caps each file written by a one-shot command and records its exit result.
	CommandFileLimit uint64
}

type guardProcess struct {
	Input  io.WriteCloser
	Output io.ReadCloser
	// skippedReadOnlyFolders comes from the leader's mount plan before the adapter starts.
	skippedReadOnlyFolders []string

	control          *os.File
	done             chan struct{}
	result           error
	commandSucceeded bool // Read after GroupGone succeeds.
}

var errGuardStart = errors.New("runner: guard could not start")
var errGuardAdapter = errors.New("runner: adapter is missing or has changed")
var errGuardAdapterWritable = fmt.Errorf("%w: an adapter file is group-writable or world-writable", errGuardAdapter)
var errGuardAdapterLaunch = fmt.Errorf("%w: the launch or its environment is invalid", errGuardAdapter)
var errGuardAdapterVerify = fmt.Errorf("%w: the guard could not verify or execute the adapter", errGuardAdapter)

// guardAdapterRefusal returns the guard's fixed display text without any local error details.
func guardAdapterRefusal(err error) string {
	switch {
	case errors.Is(err, errGuardAdapterWritable):
		return "An adapter file is group-writable or world-writable."
	case errors.Is(err, errGuardAdapterLaunch):
		return "The adapter launch or its environment is invalid."
	case errors.Is(err, errGuardAdapterVerify):
		return "The guard could not verify or execute the adapter."
	default:
		return ""
	}
}

const (
	guardPrepared        = 'p'
	guardAllowSpawn      = 'g'
	guardStarted         = 's'
	guardAdapterFailed   = 'f'
	guardAdapterExited   = 'e'
	guardAdapterWritable = 'w'
	// This exit code reports command failure after the guard has proved the group is gone.
	guardCommandFailedExit = 2

	guardStartupLimit = agentreports.StartLimit
	guardTermGrace    = 250 * time.Millisecond
	guardKillLimit    = 5 * time.Second
	// The handoff can carry environment values that expand when encoded. It travels by pipe.
	guardHandoffLimit = keeperHandoffLimit

	// guardCleanupLimit is the supervisor's one budget from the end of the
	// session to the proof that the group is gone.
	guardCleanupLimit = guardTermGrace + guardKillLimit
	// guardProofReserve is the time left after that budget, within the
	// runner's wait, to write and sync the proof and to exit.
	guardProofReserve = 2 * time.Second
)

// The runner waits acpCleanupLimit for the proof. This constant does not
// compile when the supervisor's budget and its reserve no longer fit inside.
const _ = uint64(acpCleanupLimit - guardCleanupLimit - guardProofReserve)

func guardStartupError(ctx context.Context, fallback error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fallback
}

// Stop closes the only write end of the supervisor's control pipe.
func (p *guardProcess) Stop() error {
	if err := p.control.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return errGuardUnproved
	}
	return nil
}

// GroupGone waits for the supervisor to prove exit and sync the proof.
func (p *guardProcess) GroupGone(ctx context.Context) error {
	select {
	case <-p.done:
		return p.result
	case <-ctx.Done():
		return ctx.Err()
	}
}

type guardPipe struct {
	read  *os.File
	write *os.File
}

func openGuardPipes(pipes ...*guardPipe) error {
	for _, pipe := range pipes {
		var err error
		pipe.read, pipe.write, err = os.Pipe()
		if err != nil {
			for _, pipe := range pipes {
				closeGuardFiles(pipe.read, pipe.write)
			}
			return err
		}
	}
	return nil
}

func closeGuardFiles(files ...*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}

type guardHandoff struct {
	Leader       bool
	ParentPID    int
	JournalPath  string
	Launch       adapterLaunch
	Env          []string
	StartupLimit time.Duration `json:",omitempty"`
	// Terminal says that standard input and output are the pseudo-terminal of a sign-in program,
	// which also takes it as its standard error.
	Terminal         bool   `json:",omitempty"`
	CommandFileLimit uint64 `json:",omitempty"`
}

func readGuardByte(file *os.File) byte {
	var data [1]byte
	if _, err := io.ReadFull(file, data[:]); err != nil {
		return 0
	}
	return data[0]
}

func writeGuardByte(file *os.File, message byte) bool {
	_, err := file.Write([]byte{message})
	return err == nil
}

func validGuardLaunch(launch adapterLaunch) bool {
	if _, ok := launch.Members[launch.Program]; !ok {
		return false
	}
	if !validSandboxLaunch(launch) {
		return false
	}
	// A launch names a harness with a profile, or the empty name of Claude Code (stage 2, part 7,
	// rule 2).
	profile := harnessProfileOf(launch.Harness)
	if launch.Harness == openCodeHarness {
		part, ok := openCodePin(hostAdapterPlatform())
		if !ok || launch.Members[filepath.Join(launch.CodexSearchPath, codexRipgrepName)] != openCodeRGPin().MemberSHA256 || launch.Registry || launch.Native != nil || launch.Members[launch.Program] != part.MemberSHA256 ||
			launch.Sandbox == nil || !cleanSandboxPath(launch.Sandbox.RunnerProgram) || !cleanSandboxPath(launch.Sandbox.RelaySocket) ||
			launch.SignIn == nil || !cleanSandboxPath(launch.SignIn.Home) || launch.LocalModel == "" {
			return false
		}
	}
	if launch.Registry {
		return validRegistryLaunch(launch)
	}
	if profile == nil {
		return false
	}
	// A native program is the verified companion of Claude Code's adapter (interactive.go).
	if native := launch.Native; native != nil && (profile.name != claudeHarness ||
		launch.Program != launch.ClaudeOverride || native.KeyVariable != "" && native.KeyVariable != nativeKeyVariable) {
		return false
	}
	for _, override := range []string{launch.ClaudeOverride, launch.CodexOverride} {
		if override == "" {
			continue
		}
		if _, ok := launch.Members[override]; !ok {
			return false
		}
	}
	// The folder that the adapter finds first on its search path holds a verified ripgrep.
	if folder := launch.CodexSearchPath; folder != "" {
		if !profile.searchPath || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
			return false
		}
		if _, ok := launch.Members[filepath.Join(folder, codexRipgrepName)]; !ok {
			return false
		}
	}
	// The harness folder and the token of a sign-in. A token belongs only to Claude Code.
	if signIn := launch.SignIn; signIn != nil {
		if signIn.Home != "" && (!filepath.IsAbs(signIn.Home) || filepath.Clean(signIn.Home) != signIn.Home) {
			return false
		}
		if signIn.ClaudeToken != "" && (!profile.signInToken || !validClaudeToken(signIn.ClaudeToken)) {
			return false
		}
		// The secrets of a start's tool servers (stage 2, part 10, rule 15e).
		if !validStartSecrets(signIn.Secrets) {
			return false
		}
	}
	for path := range launch.Members {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
	}
	// A recorded cache identity belongs to a member whose bytes are also checked.
	for path := range launch.Identities {
		if _, ok := launch.Members[path]; !ok {
			return false
		}
	}
	return true
}

// AgentEnvironmentVariable names the entry of the runner's environment that declares the names of
// the owner's pairs of agent_environment, separated by spaces. The guard passes a declared name
// that the settings allow, and the guard's leader removes the entry before it starts the adapter.
const AgentEnvironmentVariable = "LGTM_AGENT_ENVIRONMENT"

// AgentEnvironment returns the owner's pairs with the entry that declares their names, for the
// runner's environment. It returns nil when the owner lists no pair.
func AgentEnvironment(pairs []string) []string {
	if len(pairs) == 0 {
		return nil
	}
	names := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		name, _, _ := strings.Cut(pair, "=")
		names = append(names, name)
	}
	return append(slices.Clone(pairs), AgentEnvironmentVariable+"="+strings.Join(names, " "))
}

// withoutAgentEnvironmentDeclaration returns the adapter's environment without the declaration.
func withoutAgentEnvironmentDeclaration(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, AgentEnvironmentVariable+"=")
	})
}

// guardEnvironment returns the adapter's environment: the fixed names below, and the owner's pairs
// that the agent supervisor's environment declares. The runner's own environment, read when the agent supervisor
// gives none, declares nothing. The variables that the guard sets for a harness are always its
// own. The result keeps the declaration, so that the guard's leader passes the same list.
func guardEnvironment(source []string, launch adapterLaunch) ([]string, bool) {
	if box := launch.Sandbox; box != nil && box.GlobalChat {
		// The account selected for this session is supplied separately. No owner
		// configuration, search path, environment secret or forwarded socket.
		source = []string{"HOME=" + box.Home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=xterm-256color"}
	}
	if launch.Registry {
		return registryEnvironment(source, launch)
	}
	chosen := source != nil
	if source == nil {
		source = os.Environ()
	}
	declared := map[string]bool{}
	if chosen {
		for _, value := range source {
			if names, ok := strings.CutPrefix(value, AgentEnvironmentVariable+"="); ok {
				for _, name := range strings.Fields(names) {
					declared[name] = !config.RefusedAgentEnvironmentName(name)
				}
			}
		}
	}
	env := make([]string, 0, len(source)+4)
	for _, value := range source {
		key, val, found := strings.Cut(value, "=")
		if !found {
			continue
		}
		switch key {
		case "PATH":
			for _, entry := range filepath.SplitList(val) {
				if !filepath.IsAbs(entry) {
					return nil, false
				}
			}
			if val == "" {
				return nil, false
			}
		case "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TMPDIR", "TMP", "TEMP", "TZ":
		case "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS":
			// The user's runtime folder and session bus, where a keyring and a socket live.
		case toolsTicketVariable, "LGTM_TOOLS_SECRET":
			// Only the runner's launch can supply a bootstrap ticket.
			continue
		case AgentEnvironmentVariable:
			if !chosen {
				continue
			}
		case "NO_BROWSER", "ENABLE_CLAUDEAI_MCP_SERVERS", "DISABLE_AUTOUPDATER", "CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR":
			continue
		case "CLAUDE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CODE_OAUTH_TOKEN",
			"CURSOR_CONFIG_DIR", "XDG_CONFIG_HOME", "CURSOR_API_KEY":
			// The harness folder and the token or key of a sign-in come only from the runner's
			// launch, never from the service's environment (stage 2, part 6, rule 28, and part 7,
			// rule 19).
			continue
		case "APP_SERVER_LOGS":
			// The Codex adapter 2.12.1 writes a log file into this folder, and its first line holds
			// the whole of CODEX_CONFIG, including the launch ticket (issue 1850).
			continue
		default:
			if !strings.HasPrefix(key, "LC_") && !declared[key] {
				continue
			}
		}
		if strings.ContainsRune(value, 0) {
			return nil, false
		}
		env = append(env, value)
	}
	if launch.Sandbox != nil {
		env = sandboxEnvironment(env)
	}
	if launch.Harness == openCodeHarness {
		if launch.SignIn == nil || launch.Sandbox == nil {
			return nil, false
		}
		env = slices.DeleteFunc(env, func(e string) bool {
			k, _, _ := strings.Cut(e, "=")
			return k == "HOME" || strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "OPENCODE_") || strings.HasPrefix(k, "BUN_") || k == "NODE_OPTIONS" || strings.Contains(strings.ToUpper(k), "PROXY")
		})
		env = withCodexSearchPath(env, launch.CodexSearchPath)
		return append(env, "HOME="+launch.SignIn.Home, "XDG_DATA_HOME="+filepath.Join(launch.SignIn.Home, "data"), "GIT_CONFIG_GLOBAL="+filepath.Join(launch.Sandbox.Home, ".gitconfig")), true
	}
	if launch.Harness == antigravityHarness {
		env = slices.DeleteFunc(env, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return name == "AGY_CLI_FORCE_FILE_TOKEN_STORAGE" || name == "HOME" || name == "DBUS_SESSION_BUS_ADDRESS" || name == "SSH_AUTH_SOCK" ||
				strings.HasPrefix(name, "XDG_")
		})
	}
	if launch.Harness == cursorHarness {
		// These variables belong to the pinned runtime and its private credential store.
		env = slices.DeleteFunc(env, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			switch name {
			case "AGENT_CLI_CREDENTIAL_STORE", "NODE_OPTIONS", "NODE_PATH", "NODE_COMPILE_CACHE", "NO_OPEN_BROWSER":
				return true
			}
			return false
		})
	}
	// The secrets of a start's tool servers come only from the runner's launch (stage 2, part 10,
	// rule 15e).
	if launch.Harness != antigravityHarness {
		env = append(env, startSecretEnvironment(launch.SignIn)...)
	}
	// The fixed variables of the harness come from its profile. A harness without one gets none,
	// and never Claude Code's (stage 2, part 7, rules 1 and 2).
	profile := harnessProfileOf(launch.Harness)
	if profile == nil {
		return nil, false
	}
	if profile.searchPath {
		env = withCodexSearchPath(env, launch.CodexSearchPath)
	}
	if profile.toolTicketInEnvironment && launch.Tools != nil {
		env = append(env, toolsTicketVariable+"="+launch.Tools.Ticket)
	}
	if profile.environment != nil {
		env = append(env, profile.environment(launch)...)
	}
	return env, true
}

type guardProcessInfo struct {
	parent int
	group  int
	start  uint64
	exited bool
}

func nativeGuardIdentity(pid int) (guardIdentity, error) {
	process, err := nativeGuardProcess(pid)
	if err != nil || process.start == 0 || process.group <= 0 {
		return guardIdentity{}, errGuardUnproved
	}
	boot, err := nativeGuardBoot()
	if err != nil {
		return guardIdentity{}, errGuardUnproved
	}
	return guardIdentity{StartTime: process.start, BootIdentity: boot, GroupID: process.group}, nil
}
