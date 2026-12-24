package agents

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

// This file wires the sandbox of stage 2, part 12 (docs/specs/2026-12-02-isolation-of-agents-design.md)
// into every launch: the probe of the machine and its report in Facts, the refusal of a start on a
// machine without working isolation (rules 27 and 37), the sandbox that a start, a description and a
// sign-in carry to the guard's leader, the Git settings file, and the leader's command line.

// sandboxLaunch is the sandbox of one launch. The runner fills it, and the guard's leader builds the
// plan of the start from it, with the agent's folder from the descriptor that the start checked.
type sandboxLaunch struct {
	// GlobalChat uses only the verified runtime and this chat's managed sign-in.
	GlobalChat bool `json:",omitempty"`
	// ArchitectureTools lets a global chat reach the tool server of its start. Only the start of the
	// dedicated Architecture agent sets it (decision of 2026-12-15). Every other global chat has no
	// tool server and no tool socket.
	ArchitectureTools bool `json:",omitempty"`
	// ExternalCodex is the fixed checkout policy of a verified Seatbelt launch.
	ExternalCodex  string `json:",omitempty"`
	ModelProxyPort int    `json:",omitempty"`
	// Program is the sandbox program. It is a member of the launch, so the guard checks its bytes
	// before the start (rule 4).
	Program string
	// StateFolder is the runner's state folder, and Home the owner's home folder.
	StateFolder string
	Home        string
	// StartID names the start's temporary folder.
	StartID string
	// AgentID keeps an agent's sandbox home stable across starts. Other work leaves it empty.
	AgentID string `json:",omitempty"`
	// AgentFolder is the path of the folder that the start opens.
	AgentFolder string
	// GitFolder is the common Git folder of the agent's folder, when the runner trusts it.
	GitFolder string `json:",omitempty"`
	// RunnerProgram is the runner program, which the harness starts as the tool server.
	RunnerProgram string `json:",omitempty"`
	// ToolSocket is the socket of the start's tool server, or empty without tools.
	ToolSocket string `json:",omitempty"`
	// RelaySocket is the socket of the Codex usage relay or the OpenCode model relay.
	RelaySocket string `json:",omitempty"`
	// HookSocket is the keeper's socket of the hooks of an interactive start (native_gate.go).
	HookSocket string `json:",omitempty"`
	// Development contains only local tool paths and versions, never credentials.
	Development devenv.Selection `json:",omitzero"`
	// ReadOnlyFolders are the read-only folders of the agent's project (rules 51a to 51d).
	ReadOnlyFolders []string `json:",omitempty"`
	// AttachmentsFolder is the agent's folder of attached files in the state folder, which every
	// session of the agent names as an additional directory (attachments.go). The sandbox shows it
	// read-only at its own path.
	AttachmentsFolder string `json:",omitempty"`
	// Scope starts the sandbox in the agents' slice, when the machine has limits (rule 51e).
	Scope *sandboxScope `json:",omitempty"`
	// Pasta gives the sandbox a private network joined by this pasta (sprint B, rule 52). Empty
	// shares the machine's network, on a machine whose private network does not work (rule 57).
	Pasta string `json:",omitempty"`
	// PastaSHA256 checks a pinned copy that is not owned by root.
	PastaSHA256 [32]byte `json:",omitempty"`
}

// sandboxScope is the command line of a systemd user scope in the agents' slice, which comes before
// the sandbox's, and the variables with which systemd-run reaches the user's manager. The scope
// removes those variables before the sandbox starts.
type sandboxScope struct {
	Prefix    []string
	Variables []string `json:",omitempty"`
	Systemctl string   `json:",omitempty"`
	// Unit is assigned by the guard supervisor for this invocation.
	Unit string `json:",omitempty"`
}

// errIsolationUnavailable fails a start on a machine whose sandbox did not pass its probe, or whose
// harness's own sandbox does not start inside it at the start's level (rules 27 and 37).
var errIsolationUnavailable = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE)

// sandboxReadOnlyLimit bounds the read-only folders of a start, as the link does.
const sandboxReadOnlyLimit = 16

// IsolationOptions say how the runner probes its sandbox and confines its launches.
type IsolationOptions struct {
	// StateFolder is the runner's state folder, and Home the owner's home folder.
	StateFolder, Home string
	// RunnerProgram is the runner program: the probe runs it inside, and a harness starts it as
	// the tool server.
	RunnerProgram string
	// SearchPath is the agents' search path.
	SearchPath string
	// DisableToolInstall restricts tool selection to existing installations.
	DisableToolInstall bool
	// AdapterCacheDir is the runner's adapter cache, which holds the pinned bubblewrap, pasta and Codex.
	// Empty means that no pinned program exists.
	AdapterCacheDir string
	// SystemBubblewrap replaces the system's bubblewrap. Empty means sandbox.SystemBubblewrap.
	SystemBubblewrap string
	// Bubblewrap is a fixed sandbox program, which replaces the system's and the pinned one. Only
	// tests set it.
	Bubblewrap string
	// StandIn reports a working sandbox without a program and confines nothing. Only the scripted
	// runners of tests that do not check isolation set it.
	StandIn bool
	// Limits puts every sandbox into the agents' slice, when the machine has a systemd user session
	// (rules 51e to 51j).
	Limits bool
	// ScopeVariables are XDG_RUNTIME_DIR and DBUS_SESSION_BUS_ADDRESS of the runner, with which
	// systemd-run reaches the user's manager.
	ScopeVariables []string
	// Timeout bounds each run of the probe. Zero means the sandbox package's bound.
	Timeout time.Duration
	// Pasta replaces the system's pasta of the private network. Empty means sandbox.SystemPasta.
	Pasta string
}

// Isolation holds the last probe of the machine's sandbox. The runner probes at the start of each
// run and with each scan of harnesses (rule 30), reports the result in Facts (rule 34), and refuses
// every start while the last probe is not "Works" (rule 37).
type Isolation struct {
	opts    IsolationOptions
	hooks   adapterCacheHooks
	codex   func(context.Context, bool) (adapterLaunch, error)
	pasta   *adapterCache
	limiter *sandbox.Limiter

	probing sync.Mutex
	mu      sync.Mutex
	result  sandbox.Result
	digest  [32]byte
	probed  bool
	notify  []func()
}

// NewIsolation returns the isolation of a runner. It reads the adapter cache's hooks of tests from ctx.
func NewIsolation(ctx context.Context, opts IsolationOptions) *Isolation {
	i := &Isolation{opts: opts}
	i.hooks, _ = ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	if opts.AdapterCacheDir != "" && filepath.IsAbs(opts.AdapterCacheDir) {
		i.codex = newCodexResolver(ctx, filepath.Join(filepath.Clean(opts.AdapterCacheDir), codexHarness))
		if part, ok := pastaPinForPlatform(hostAdapterPlatform()); ok {
			i.pasta = newPastaCache(filepath.Clean(opts.AdapterCacheDir), part)
			if i.hooks.openArchive != nil {
				i.pasta.openArchive = i.hooks.openArchive
			}
		}
	}
	if opts.Limits && !opts.StandIn {
		i.limiter = sandbox.NewLimiter()
	}
	return i
}

// OnChange registers a function that runs after each change of the limits that is large enough to
// report. The caller of a probe sends Facts itself (rule 36).
func (i *Isolation) OnChange(changed func()) {
	if i == nil || changed == nil {
		return
	}
	i.mu.Lock()
	i.notify = append(i.notify, changed)
	i.mu.Unlock()
}

// Ensure probes the machine once, when no probe ran yet.
func (i *Isolation) Ensure(ctx context.Context) {
	if i == nil {
		return
	}
	i.probing.Lock()
	defer i.probing.Unlock()
	i.mu.Lock()
	probed := i.probed
	i.mu.Unlock()
	if !probed && ctx.Err() == nil {
		i.probe(ctx)
	}
}

// Probe checks the sandbox of the machine and keeps the result (rules 30 to 35).
func (i *Isolation) Probe(ctx context.Context) sandbox.Result {
	if i == nil {
		return sandbox.Result{}
	}
	i.probing.Lock()
	defer i.probing.Unlock()
	return i.probe(ctx)
}

func (i *Isolation) probe(ctx context.Context) sandbox.Result {
	if !nativeAgentExecution {
		result := sandbox.Result{Kind: sandbox.KindNone, State: sandbox.StateMissing}
		i.record(result)
		return result
	}
	if i.opts.StandIn {
		// The stand-in confines nothing, so Codex's own sandbox starts as it would without one, and
		// the report names Codex as nested. The server then holds no harness back (rule 28), as
		// startLaunch does not.
		result := sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Nested: []string{codexHarness},
			PrivateNetwork: sandbox.StateWorks}
		i.record(result)
		return result
	}
	options := sandbox.ProbeOptions{
		StateFolder: i.opts.StateFolder, Home: i.opts.Home, RunnerProgram: i.opts.RunnerProgram,
		SearchPath: i.opts.SearchPath, SystemBubblewrap: i.opts.SystemBubblewrap, Pinned: i.opts.Bubblewrap,
		Codex: i.codexMembers(ctx), Limiter: i.limiter, Agents: i.runningStarts, Timeout: i.opts.Timeout,
		Pasta: i.opts.Pasta,
	}
	if i.opts.Bubblewrap != "" && options.SystemBubblewrap == "" {
		// A fixed program replaces the system's.
		options.SystemBubblewrap = filepath.Join(sandbox.Folder(i.opts.StateFolder), "no-system-bubblewrap")
	}
	if options.Pinned == "" {
		options.Pinned = i.pinnedBubblewrap(ctx, false)
	}
	if pinned, err := i.pasta.resolve(ctx, false); err == nil {
		options.PinnedPasta = pinned.Program
		options.PinnedPastaSHA256 = pinned.Members[pinned.Program]
	}
	result := sandbox.Probe(ctx, options)
	if result.State == sandbox.StateMissing && i.opts.Bubblewrap == "" {
		// Rule 7: a machine without a trusted system bubblewrap gets the pinned copy.
		if pinned := i.pinnedBubblewrap(ctx, true); pinned != "" {
			options.Pinned = pinned
			result = sandbox.Probe(ctx, options)
		}
	}

	if result.State == sandbox.StateWorks && result.PrivateNetwork == sandbox.StateMissing {
		// Rule 54: a machine without trusted system pasta gets the pinned cache copy.
		if pinned, err := i.pasta.resolve(ctx, true); err == nil {
			options.PinnedPasta = pinned.Program
			options.PinnedPastaSHA256 = pinned.Members[pinned.Program]
			result = sandbox.Probe(ctx, options)
		}
	}
	if ctx.Err() == nil {
		i.record(result)
	}
	return result
}

// record keeps a probe's result with the digest of its program, which every launch checks.
func (i *Isolation) record(result sandbox.Result) {
	var digest [32]byte
	if result.State == sandbox.StateWorks && !i.opts.StandIn {
		program, sum, err := sandboxProgramDigest(result.Program)
		if err != nil {
			result.State = sandbox.StateRefused
		} else {
			result.Program, digest = program, sum
		}
	}
	i.mu.Lock()
	i.result, i.digest, i.probed = result, digest, true
	i.mu.Unlock()
}

func (i *Isolation) changed() {
	i.mu.Lock()
	notify := slices.Clone(i.notify)
	i.mu.Unlock()
	for _, changed := range notify {
		changed()
	}
}

// Facts returns the last probe as the isolation of Facts, or nil before the first probe.
func (i *Isolation) Facts() *linkv1.Isolation {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.probed {
		return nil
	}
	return i.result.Proto()
}

// RunLimits follows the machine's free memory until ctx ends, when the last probe set limits, and
// reports a change that is large enough (rules 51g and 36).
func (i *Isolation) RunLimits(ctx context.Context) {
	if i == nil || i.limiter == nil {
		return
	}
	i.limiter.Loop(ctx, i.runningStarts, func(limits sandbox.Limits) {
		i.mu.Lock()
		if i.result.Limits == nil {
			i.mu.Unlock()
			return
		}
		i.result.Limits = &limits
		i.mu.Unlock()
		i.changed()
	})
}

// runningStarts counts the starts whose temporary folder exists: each running sandbox has one.
func (i *Isolation) runningStarts() int {
	entries, err := os.ReadDir(filepath.Join(sandbox.Folder(i.opts.StateFolder), "tmp"))
	if err != nil {
		return 0
	}
	return len(entries)
}

type launchDevelopment struct {
	ctx        context.Context
	selections []devenv.Selection
}

// startLaunch returns the launch of a start with its sandbox, or errIsolationUnavailable on a machine
// whose last probe is not "Works" (rule 37), and for a Codex start below "Full access" where Codex's
// commands have no verified sandbox (rule 27). A nil isolation and the stand-in of a
// test return the launch as it is.
func (i *Isolation) startLaunch(launch adapterLaunch, startID, agentFolder, toolSocket string, request *linkv1.StartAgent, development ...launchDevelopment) (adapterLaunch, error) {
	if !nativeAgentExecution {
		return adapterLaunch{}, errIsolationUnavailable
	}
	if i == nil || i.opts.StandIn {
		if request.GetGlobalChat() {
			return adapterLaunch{}, errIsolationUnavailable
		}
		return launch, nil
	}
	result, digest, ok := i.startIsolation(request)
	if !ok {
		return adapterLaunch{}, errIsolationUnavailable
	}
	launch, err := i.attach(launch, result, digest, startID, agentFolder, toolSocket, request.GetReadOnlyFolders(), request.GetGlobalChat())
	if err != nil {
		return adapterLaunch{}, err
	}
	if !request.GetGlobalChat() {
		ctx := context.Background()
		if len(development) > 0 {
			ctx = development[0].ctx
		}
		if len(development) > 0 && len(development[0].selections) > 0 {
			launch.Sandbox.Development = development[0].selections[0]
		} else {
			selection, err := i.checkoutDevelopment(ctx, agentFolder, nil)
			if err != nil {
				return adapterLaunch{}, err
			}
			launch.Sandbox.Development = selection
		}
	}
	if externalCodex(result, request) {
		launch.Sandbox.ExternalCodex = codexSeatbeltPolicy(request.GetPermissionLevel())
	}
	if request.GetGlobalChat() {
		if !validGlobalLaunch(launch, request, startID, agentFolder) {
			return adapterLaunch{}, errIsolationUnavailable
		}
		return launch, nil
	}
	launch.Sandbox.AgentID = request.GetAgentId()
	// The session opens after the adapter started, so the folder of the agent's files is made now.
	if folder, err := privateAttachmentFolders(AttachmentsRoot(i.opts.StateFolder), request.GetAgentId()); err == nil {
		launch.Sandbox.AttachmentsFolder = folder
	}
	return launch, nil
}

// startIsolation checks rules 27 and 37 against the same probe that a launch will use.
func (i *Isolation) startIsolation(request *linkv1.StartAgent) (sandbox.Result, [32]byte, bool) {
	if i == nil || i.opts.StandIn {
		return sandbox.Result{}, [32]byte{}, nativeAgentExecution && !request.GetGlobalChat()
	}
	result, digest, ok := i.working()
	allowsCodex := request.GetHarness() != codexHarness ||
		request.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS ||
		slices.Contains(result.Nested, codexHarness) || externalCodex(result, request)
	return result, digest, ok && allowsCodex
}

// otherLaunch returns the launch of a description, an account read or a sign-in with its sandbox,
// whose agent's folder is the work's own temporary folder (rule 2).
func (i *Isolation) otherLaunch(launch adapterLaunch, startID, agentFolder string) (adapterLaunch, error) {
	if !nativeAgentExecution {
		return adapterLaunch{}, errIsolationUnavailable
	}
	if i == nil || i.opts.StandIn {
		return launch, nil
	}
	result, digest, ok := i.working()
	if !ok {
		return adapterLaunch{}, errIsolationUnavailable
	}
	return i.attach(launch, result, digest, startID, agentFolder, "", nil, false)
}

func (i *Isolation) working() (sandbox.Result, [32]byte, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.result, i.digest, i.probed && i.result.State == sandbox.StateWorks && i.result.Program != ""
}

func (i *Isolation) attach(launch adapterLaunch, result sandbox.Result, digest [32]byte, startID, agentFolder, toolSocket string, readOnly []string, globalChat bool) (adapterLaunch, error) {
	if startID == "" || !cleanSandboxPath(agentFolder) || len(readOnly) > sandboxReadOnlyLimit {
		return adapterLaunch{}, errIsolationUnavailable
	}
	members := make(map[string][32]byte, len(launch.Members)+1)
	for path, sum := range launch.Members {
		members[path] = sum
	}
	members[result.Program] = digest
	launch.Members = members
	box := &sandboxLaunch{
		Program: result.Program, StateFolder: i.opts.StateFolder, Home: i.opts.Home, StartID: startID,
		AgentFolder: agentFolder, GlobalChat: globalChat,
		ToolSocket: toolSocket, ReadOnlyFolders: slices.Clone(readOnly),
	}
	if result.Limits != nil && i.limiter != nil {
		if prefix := i.limiter.Wrap(sandbox.Command{}).Args; len(prefix) > 0 {
			box.Scope = &sandboxScope{Prefix: prefix, Variables: slices.Clone(i.opts.ScopeVariables), Systemctl: i.limiter.ControlProgram()}
		}
	}
	// Sprint B: a machine whose private network works gives each start its own (rules 52 and 57).
	if result.PrivateNetwork == sandbox.StateWorks && result.Pasta != "" {
		box.Pasta = result.Pasta
		box.PastaSHA256 = result.PastaSHA256
		if result.PastaSHA256 != ([32]byte{}) {
			launch.Members[result.Pasta] = result.PastaSHA256
		}
	}
	launch.Sandbox = box
	if globalChat {
		return launch, nil
	}
	if launch.Harness == openCodeHarness {
		box.RelaySocket = launch.LocalSocket
	}
	box.RunnerProgram = i.opts.RunnerProgram
	box.GitFolder = trustedGitFolder(agentFolder, i.opts.StateFolder, i.opts.Home)
	// The sandbox shows this file as ~/.gitconfig. A start without it shows no Git settings.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = writeSandboxGitConfig(ctx, i.opts.StateFolder, i.opts.Home, i.opts.SearchPath)
	return launch, nil
}

// codexMembers returns the members of the installed Codex for the nested check of the probe: the
// Codex program first. It returns nil when Codex is not installed.
func (i *Isolation) codexMembers(ctx context.Context) []string {
	if i.codex == nil {
		return nil
	}
	launch, err := i.codex(ctx, false)
	if err != nil || launch.CodexOverride == "" {
		return nil
	}
	members := []string{launch.CodexOverride}
	for path := range launch.Members {
		if path != launch.CodexOverride {
			members = append(members, path)
		}
	}
	slices.Sort(members[1:])
	return members
}

// pinnedBubblewrap returns the pinned bubblewrap of the adapter cache. With install set, it installs
// the entry when it is missing (rule 7).
func (i *Isolation) pinnedBubblewrap(ctx context.Context, install bool) string {
	if i.opts.AdapterCacheDir == "" || !filepath.IsAbs(i.opts.AdapterCacheDir) {
		return ""
	}
	part, ok := bubblewrapPinForPlatform(hostAdapterPlatform())
	if !ok {
		return ""
	}
	cache := newBubblewrapCache(filepath.Clean(i.opts.AdapterCacheDir), part)
	if i.hooks.openArchive != nil {
		cache.openArchive = i.hooks.openArchive
	}
	launch, err := cache.resolve(ctx, install)
	if err != nil {
		return ""
	}
	return launch.Program
}

// sandboxProgramDigest resolves the links of the sandbox program, so that the guard opens the file
// itself, and returns its SHA-256.
func sandboxProgramDigest(program string) (string, [32]byte, error) {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return "", [32]byte{}, err
	}
	file, err := os.Open(resolved)
	if err != nil {
		return "", [32]byte{}, err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", [32]byte{}, err
	}
	return resolved, [32]byte(hash.Sum(nil)), nil
}

// sandboxStartGuard starts every launch of a runner that carries no sandbox yet in one: a
// description, an account read and a sign-in, each in its own temporary folder (rule 2).
func sandboxStartGuard(isolation *Isolation, start func(context.Context, guardSpec) (*guardProcess, error)) func(context.Context, guardSpec) (*guardProcess, error) {
	return func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		if spec.Launch.Sandbox == nil && spec.Directory != nil {
			isolation.Ensure(ctx)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			startID := strings.TrimSuffix(filepath.Base(spec.JournalPath), ".json")
			launch, err := isolation.otherLaunch(spec.Launch, startID, spec.Directory.Name())
			if err != nil {
				return nil, err
			}
			spec.Launch = launch
		}
		return start(ctx, spec)
	}
}

// validSandboxLaunch checks the sandbox of a launch for the guard.
func validSandboxLaunch(launch adapterLaunch) bool {
	box := launch.Sandbox
	if box == nil {
		return true
	}
	if box.GlobalChat && (launch.Native != nil || launch.Registry || !validGlobalChatTools(launch) ||
		box.ExternalCodex == "workspaceWrite" || box.AgentID != "" || box.GitFolder != "" ||
		box.HookSocket != "" || box.AttachmentsFolder != "" || len(box.ReadOnlyFolders) > 0) {
		return false
	}
	if !box.GlobalChat && box.ArchitectureTools {
		return false
	}
	if box.ExternalCodex != "" || box.ModelProxyPort != 0 {
		if runtime.GOOS != "darwin" || launch.Harness != codexHarness || launch.Registry ||
			(box.ExternalCodex != "readOnly" && box.ExternalCodex != "workspaceWrite") ||
			box.ModelProxyPort < 1024 || box.ModelProxyPort > 65535 || box.RelaySocket == "" {
			return false
		}
	}
	if _, ok := launch.Members[box.Program]; !ok {
		return false
	}
	for _, path := range []string{box.StateFolder, box.Home, box.AgentFolder} {
		if !cleanSandboxPath(path) {
			return false
		}
	}
	for _, path := range []string{box.GitFolder, box.RunnerProgram, box.ToolSocket, box.RelaySocket, box.HookSocket} {
		if path != "" && !cleanSandboxPath(path) {
			return false
		}
	}
	if box.StartID == "" || len(box.ReadOnlyFolders) > sandboxReadOnlyLimit {
		return false
	}
	toolCount := len(toolsets.Names())
	// A selected executable contributes one search directory and at most two
	// mounts: its installation and the package containing its linked script.
	if len(box.Development.Bins) > toolCount || len(box.Development.ReadOnly) > 2*toolCount {
		return false
	}
	for _, path := range slices.Concat(box.Development.Bins, box.Development.ReadOnly) {
		if !cleanSandboxPath(path) || path == "/" || strings.ContainsRune(path, os.PathListSeparator) {
			return false
		}
	}
	for _, folder := range box.ReadOnlyFolders {
		if len(folder) > 1024 || strings.ContainsRune(folder, 0) {
			return false
		}
	}
	if scope := box.Scope; scope != nil {
		if len(scope.Prefix) == 0 || !cleanSandboxPath(scope.Prefix[0]) ||
			scope.Systemctl != "" && !cleanSandboxPath(scope.Systemctl) {
			return false
		}
	}
	if box.PastaSHA256 != ([32]byte{}) && (box.Pasta == "" || launch.Members[box.Pasta] != box.PastaSHA256) {
		return false
	}
	if box.Pasta != "" && !cleanSandboxPath(box.Pasta) {
		return false
	}
	if folder := box.AttachmentsFolder; folder != "" &&
		(!cleanSandboxPath(folder) || filepath.Dir(folder) != AttachmentsRoot(box.StateFolder)) {
		return false
	}
	return true
}

// validGlobalChatTools checks the tools of a global chat's launch for the guard. A global chat has
// no tool server and no tool socket. The one exception is the dedicated Architecture agent: its
// tool server is the runner program in the role tools, on the socket that its sandbox shows, and
// its harness is one of the two that a global chat may use.
func validGlobalChatTools(launch adapterLaunch) bool {
	box, tools := launch.Sandbox, launch.Tools
	if !box.ArchitectureTools {
		return tools == nil && box.ToolSocket == ""
	}
	// The empty harness name is Claude Code's, as everywhere in a launch.
	profile := harnessProfileOf(launch.Harness)
	return tools != nil && profile != nil && (profile.name == claudeHarness || profile.name == codexHarness) &&
		validToolsSocket(box.ToolSocket) && cleanSandboxPath(box.RunnerProgram) && tools.Command == box.RunnerProgram &&
		len(tools.Args) == 2 && tools.Args[0] == ToolsRole && tools.Args[1] == box.ToolSocket && validToolsSecret(tools.Ticket)
}

func cleanSandboxPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

// sandboxEnvironment changes the adapter's environment for a launch in the sandbox (rules 15 to 18):
// the user's runtime folder and the session bus are removed, and TMPDIR, TMP and TEMP name /tmp.
// HOME keeps the owner's home path, and SSH_AUTH_SOCK passes only as a declared pair.
func sandboxEnvironment(env []string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "TMPDIR", "TMP", "TEMP":
			return true
		}
		return false
	})
	if runtime.GOOS == "linux" {
		env = append(env, "TMPDIR=/tmp", "TMP=/tmp", "TEMP=/tmp")
	}
	return env
}

// sandboxCommand returns the command that starts the launch inside its sandbox, for the guard's
// leader, and the plan, whose descriptors the caller closes after the start. The agent's folder is
// mounted from dir, the folder that the start checked.
func sandboxCommand(launch adapterLaunch, env []string, dir *os.File) (*exec.Cmd, *sandbox.Plan, error) {
	box := launch.Sandbox
	named, nameErr := os.Stat(box.AgentFolder)
	opened, openErr := dir.Stat()
	if nameErr != nil || openErr != nil || !opened.IsDir() || !os.SameFile(named, opened) {
		return nil, nil, errors.New("runner: the agent's folder changed")
	}
	var members []string
	for path := range launch.Members {
		if path != box.Program && path != box.Pasta {
			members = append(members, path)
		}
	}
	if launch.Registry && launch.RegistryBundle != "" {
		members = append(members, launch.RegistryBundle)
	}
	if launch.Registry && launch.RegistryRuntime != "" {
		members = append(members, launch.RegistryRuntime)
	}
	slices.Sort(members)
	spec := sandbox.Spec{
		GlobalChat: box.GlobalChat, ReadOnlyCheckout: box.GlobalChat || box.ExternalCodex == "readOnly", ModelProxyPort: box.ModelProxyPort,
		ArchitectureTools: box.ArchitectureTools,
		StateFolder:       box.StateFolder, Home: box.Home, StartID: box.StartID, AgentID: box.AgentID,
		AgentFolder: box.AgentFolder, AgentFolderFile: dir, GitFolder: box.GitFolder,
		SearchPath: environmentValue(env, "PATH"), Members: members, ToolFolders: box.Development.ReadOnly,
		RunnerProgram: box.RunnerProgram, ToolSocket: box.ToolSocket, ReadOnlyFolders: box.ReadOnlyFolders,
		AttachmentsFolder: box.AttachmentsFolder, RelaySocket: box.RelaySocket, HookSocket: box.HookSocket,
		AntigravityPathFilter: launch.Harness == antigravityHarness,
	}
	if signIn := launch.SignIn; signIn != nil {
		spec.HarnessFolder = signIn.Home
		spec.CloudCredentialsFile = signIn.CloudFile
		if launch.Harness == codexHarness {
			// The links of a Codex harness folder lead to the machine's session (signin_codex.go).
			spec.CodexSessionFolder = signIn.CodexSession
		}
		if launch.Harness == cursorHarness {
			spec.CodexSessionFolder = signIn.CursorSession
		}
	}
	// SSH_AUTH_SOCK reaches the adapter's environment only as the owner's pair (rule 18).
	if socket := environmentValue(env, "SSH_AUTH_SOCK"); cleanSandboxPath(socket) {
		if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			spec.SSHAuthSocket = socket
		}
	}
	spec.SigningKey = sandboxSigningKey(env, box.StateFolder)
	plan, err := sandbox.NewPlan(spec)
	if err != nil {
		return nil, nil, err
	}
	// Sprint B: the private network checks its pasta again, and the start fails rather than share
	// the machine's network that the probe did not choose.
	if launch.Harness == openCodeHarness {
		plan.LoopbackOnly = true
	} else if box.Pasta != "" {
		var err error
		if box.PastaSHA256 != ([32]byte{}) {
			err = plan.UsePinnedPrivateNetwork(box.Pasta, box.PastaSHA256)
		} else {
			err = plan.UsePrivateNetwork(box.Pasta)
		}
		if err != nil {
			plan.Close()
			return nil, nil, err
		}
	}
	if runtime.GOOS == "darwin" && launch.Harness == cursorHarness && !launch.Registry {
		plan.NativeModuleDirs = nativeModuleDirectories(box.StateFolder, launch)
	}
	// Keep the normal guard allowlist. Apply only the verified local
	// installation paths and fixed tool settings after filtering.
	env = box.Development.Apply(env)
	argv := append([]string{launch.Program}, launch.Args...)
	if launch.Harness == openCodeHarness {
		argv = []string{box.RunnerProgram, OpenCodeRole, launch.Program, box.RelaySocket, launch.LocalModel, strconv.Itoa(int(launch.LocalContext)), box.AttachmentsFolder}
	} else if launch.Registry {
		argv, err = registryArgv(launch, argv)
		if err != nil {
			plan.Close()
			return nil, nil, err
		}
	} else if runtime.GOOS == "darwin" && spec.HarnessFolder != "" && slices.Contains(env, "HOME="+spec.HarnessFolder) {
		// Seatbelt's wrapper sets HOME to the general agent home. Apply the native
		// profile's private harness home inside it, as registry launches already do.
		argv = append([]string{"/usr/bin/env", "HOME=" + spec.HarnessFolder}, argv...)
	}
	command, err := sandbox.Wrap(box.Program, plan, argv)
	if err != nil {
		plan.Close()
		return nil, nil, err
	}
	// The join waits for the sandbox's start, which the guard's leader makes next, and ends the
	// sandbox when pasta fails. A sandbox that never starts ends the wait when the plan closes.
	plan.JoinNetwork()
	if scope := box.Scope; scope != nil {
		command.Args = append(scope.commandPrefix(), command.Args...)
		command.Path = scope.Prefix[0]
		// systemd-run reaches the user's manager through these, and the scope removes them inside.
		env = append(slices.Clone(env), scope.Variables...)
	}
	// The plan names the sandbox's temporary folder for the platform (rules 17 and 43).
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "TMPDIR" || name == "TMP" || name == "TEMP"
	})
	env = sandboxGitSettings(env, plan.Env, spec.SigningKey)
	if box.ExternalCodex != "" {
		env = codexProxyEnv(env, box.ModelProxyPort)
	}
	cmd := &exec.Cmd{Path: command.Path, Args: command.Args, Env: env, ExtraFiles: command.ExtraFiles}
	return cmd, plan, nil
}

// Native Node modules are located by enumerating the distribution's prebuild folders.
func nativeModuleDirectories(state string, launch adapterLaunch) []string {
	root := filepath.Dir(launch.Program)
	if filepath.Dir(root) != filepath.Join(state, "adapter", cursorHarness) {
		return nil
	}
	dirs := map[string]bool{}
	for path := range launch.Members {
		if filepath.Ext(path) != ".node" || filepath.Clean(path) != path || !strings.HasPrefix(path, root+string(filepath.Separator)) {
			continue
		}
		dir := filepath.Dir(path)
		if dir == root {
			continue
		}
		dirs[dir] = true
		if platformList := filepath.Dir(dir); filepath.Base(platformList) == "prebuilds" {
			dirs[platformList] = true
		}
	}
	var names []string
	for dir := range dirs {
		names = append(names, dir)
	}
	slices.Sort(names)
	return names
}

// sandboxSigningKey returns the machine's signing key when the adapter's environment signs with it,
// as withGitIdentity sets it for an identity that signs, and the key is ready. Only that one file
// of the state folder is ever shown for signing.
func sandboxSigningKey(env []string, stateFolder string) string {
	key := signing.ReadyKey(stateFolder)
	if key == "" {
		return ""
	}
	named := ""
	for _, setting := range gitenv.Settings(env) {
		if strings.EqualFold(setting.Key, "user.signingKey") {
			named = setting.Value
		}
	}
	if named != key {
		return ""
	}
	return key
}

// sandboxGitSettings returns the adapter's environment with the plan's variables. The settings of
// Git keep one count: the adapter's own settings first, then the plan's, which turn off the
// checkout's signing, and last the settings that sign with the machine's key when key names it.
func sandboxGitSettings(env, planEnv []string, key string) []string {
	settings := append(gitenv.Settings(env), gitenv.Settings(planEnv)...)
	if key != "" {
		settings = append(settings, signing.KeySettings(key)...)
	}
	return gitenv.AppendConfig(append(gitenv.WithoutConfig(env), gitenv.WithoutConfig(planEnv)...), settings...)
}

// removeSandboxTemp removes the temporary folder of a sandboxed launch after the guard proved its
// end (rule 23).
func removeSandboxTemp(launch adapterLaunch) {
	if box := launch.Sandbox; box != nil && cleanSandboxPath(box.StateFolder) && box.StartID != "" {
		_ = sandbox.RemoveTempFolder(box.StateFolder, box.StartID)
	}
}

// writeSandboxGitConfig copies the owner's global Git name and email and turns off signing.
// The sandbox shows the result as ~/.gitconfig.
func writeSandboxGitConfig(ctx context.Context, state, home, searchPath string) error {
	git := findProgram("git", searchPath)
	var text strings.Builder
	if git != "" {
		var values []string
		for _, key := range []string{"name", "email"} {
			cmd := exec.CommandContext(ctx, git, "config", "--global", "--get", "user."+key)
			cmd.Env = []string{"HOME=" + home, "PATH=" + searchPath, "GIT_CONFIG_NOSYSTEM=1"}
			out, err := cmd.Output()
			value := strings.TrimSuffix(string(out), "\n")
			if err != nil || value == "" || strings.ContainsAny(value, "\n\x00") {
				continue
			}
			values = append(values, "\t"+key+" = "+gitConfigQuote(value)+"\n")
		}
		if len(values) > 0 {
			text.WriteString("[user]\n")
			for _, value := range values {
				text.WriteString(value)
			}
		}
	}
	text.WriteString("[commit]\n\tgpgSign = false\n[tag]\n\tgpgSign = false\n[push]\n\tgpgSign = false\n")
	folder := sandbox.Folder(state)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(folder, ".gitconfig-")
	if err != nil {
		return err
	}
	_, err = file.WriteString(text.String())
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// A running sandbox keeps the file that it mounted. The next start gets the new one.
		err = os.Rename(file.Name(), sandbox.GitConfigFile(state))
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// gitConfigQuote writes a value of Git's settings in double quotes.
func gitConfigQuote(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return `"` + value + `"`
}

// findProgram returns the first executable file of the name on the search path.
func findProgram(name, searchPath string) string {
	for _, dir := range filepath.SplitList(searchPath) {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// trustedGitFolder returns the common Git folder of the agent's folder, or "" when it has none or
// the runner does not trust it. The agent can rewrite its .git file, so a Git folder outside the
// agent's folder is shown only when the worktree's own Git folder names the agent's folder back,
// and the common folder holds neither the owner's home folder nor the state folder.
func trustedGitFolder(agent, state, home string) string {
	common, err := sandbox.GitCommonFolder(agent)
	if err != nil || !cleanSandboxPath(common) {
		return ""
	}
	if within(common, agent) {
		return common
	}
	line, err := firstFileLine(filepath.Join(agent, ".git"))
	private, ok := strings.CutPrefix(line, "gitdir: ")
	if err != nil || !ok || !filepath.IsAbs(private) {
		return ""
	}
	private = filepath.Clean(private)
	back, err := firstFileLine(filepath.Join(private, "gitdir"))
	if err != nil || filepath.Clean(back) != filepath.Join(agent, ".git") {
		return ""
	}
	if filepath.Dir(filepath.Dir(private)) != common || filepath.Base(filepath.Dir(private)) != "worktrees" {
		return ""
	}
	if common == "/" || within(home, common) || within(state, common) || within(common, state) {
		return ""
	}
	if info, err := os.Lstat(common); err != nil || !info.IsDir() {
		return ""
	}
	return common
}

// within reports whether path is folder or lies inside it.
func within(path, folder string) bool {
	return path == folder || folder == "/" || strings.HasPrefix(path, folder+"/")
}

func firstFileLine(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, 4096))
	if scanner.Scan() {
		return strings.TrimSpace(scanner.Text()), nil
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", errors.New("runner: an empty file")
}
