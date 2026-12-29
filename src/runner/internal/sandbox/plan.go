package sandbox

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

// Spec names everything that one start shows inside its sandbox. Every path is absolute and keeps
// its spelling from the host, so that a transcript, a tool result and the server's records name
// the same paths inside and outside.
type Spec struct {
	// GlobalChat confines the runtime to an empty directory and its own sign-in.
	GlobalChat bool
	// ArchitectureTools is true for the global chat of the dedicated Architecture agent (decision of
	// 2026-12-15). It is the only global chat whose sandbox shows a tool socket and the runner
	// program that serves it. A start that is not a global chat never sets it.
	ArchitectureTools bool
	// ReadOnlyCheckout includes the common Git folder of a linked worktree.
	ReadOnlyCheckout bool
	// ModelProxyPort confines outbound IP to the model service relay on macOS.
	ModelProxyPort int
	// StateFolder is the runner's state folder. Only the rows below show parts of it.
	StateFolder string
	// Home is the owner's home folder. Inside the sandbox it shows the agent home.
	Home string
	// StartID names the start. Its temporary folder is TempFolder(StateFolder, StartID).
	StartID string
	// AgentID selects a persistent home for an agent. Other work leaves it empty and gets a home
	// inside the start's temporary folder, removed by the existing start cleanup.
	AgentID string
	// AgentFolder is the checkout that the start opens. It is the only writable checkout.
	AgentFolder string
	// AgentFolderFile is the open descriptor of AgentFolder that the start checked. When it is nil,
	// NewPlan opens the folder itself. The plan does not close a descriptor that it did not open.
	AgentFolderFile *os.File
	// GitFolder is the common Git folder of AgentFolder, or empty when it has none.
	GitFolder string
	// SearchPath is the agent's search path. Its folders inside Home are shown read-only.
	SearchPath string
	// ToolFolders are required installations selected by the runner for this checkout.
	ToolFolders []string
	// Members are the files of the launch: the adapter, Node, the harness program and its companions.
	Members []string
	// RunnerProgram is the runner program, which the harness starts as the tool server.
	RunnerProgram string
	// ToolSocket is t.sock in the keeper's socket folder, or empty for a start without tools.
	ToolSocket string
	// RelaySocket is the socket of the Codex usage relay, or empty without a relay.
	RelaySocket string
	// HookSocket is the keeper's socket of the hooks of an interactive start, or empty.
	HookSocket string
	// AttachmentsFolder is the agent's own folder of attached files, or empty.
	AttachmentsFolder string
	// HarnessFolder is the agent's harness folder of part 6, or empty.
	HarnessFolder string
	// CodexSessionFolder is the Codex session folder of part 6, for a Codex start only.
	CodexSessionFolder string
	// CloudCredentialsFile is the one credential file the agent may read.
	CloudCredentialsFile string
	// SigningKey is the machine's SSH signing key in the state folder, shown read-only when the
	// start signs its commits (2026-12-07), or empty.
	SigningKey string
	// SSHAuthSocket is the socket of SSH_AUTH_SOCK, only when the owner lists it in agent_environment.
	SSHAuthSocket string
	// ReadOnlyFolders are the read-only folders of the agent's project (rules 51a to 51d). A path
	// may begin with ~/, which means Home.
	ReadOnlyFolders []string
	// AntigravityPathFilter excludes automatic workspace customization and protects the
	// runner's generated profile settings. The program can still update its credentials.
	AntigravityPathFilter bool
}

// RowKind is how a row of the plan shows its path.
type RowKind int

const (
	// RowBind mounts the host path Source at Target.
	RowBind RowKind = iota
	// RowBindFD mounts the folder of the open descriptor File at Target.
	RowBindFD
	// RowProc mounts a new view of processes at Target.
	RowProc
	// RowDev mounts a new minimal set of devices at Target.
	RowDev
	// RowSymlink makes Target a symbolic link to Source.
	RowSymlink
	// RowTmpfs mounts a new empty folder at Target. A later RowRemountRO makes it read-only.
	RowTmpfs
	// RowRemountRO makes the mount at Target read-only, without the mounts inside it.
	RowRemountRO
	// RowData shows a read-only file at Target with the content of the open descriptor File. Only
	// bubblewrap has it.
	RowData
)

// Row is one path that the sandbox shows. A later row lies over an earlier one.
type Row struct {
	Kind     RowKind
	Target   string
	Source   string
	Writable bool
	File     *os.File
}

// Plan is what one start shows, in the order of mounting.
type Plan struct {
	// LoopbackOnly keeps a local harness off the host and public networks.
	LoopbackOnly bool
	// NativeModuleDirs are verified package directories that a module loader can enumerate on macOS.
	NativeModuleDirs []string
	Rows             []Row
	// Dir is the folder where the sandbox's first process starts: the agent's folder.
	Dir string
	// TempFolder is the host folder that the sandbox shows as /tmp.
	TempFolder string
	// HomeFolder is this agent's general home on the host, distinct from its harness folder.
	HomeFolder string
	// Env names the sandbox's temporary folder and prevents the checkout from enabling signing. The
	// runner puts its own settings before these, and the settings of a start that signs with the
	// machine's key after them.
	Env []string
	// Skipped names each read-only folder that does not exist on the machine (rule 51c).
	Skipped []string
	// Refused names each read-only folder that cannot be mounted without exposing a protected path.
	Refused []string

	// Hidden includes Personal paths, harness restrictions and private environment files.
	// Seatbelt denies them and bubblewrap mounts over them.
	Hidden    []string
	Protected []string

	globalChat     bool
	modelProxyPort int
	mainCheckout   string
	opened         []*os.File
	interactive    bool
	managedAccount bool
	// net is the private network of the start (sprint B), or nil on the machine's network.
	net *network
}

// systemPaths are shown read-only when they exist on the host. A link on the host stays a link.
var systemPaths = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc", "/opt",
	"/nix/store", "/run/current-system", "/run/systemd/resolve",
}

// tempVariables name the sandbox's /tmp.
var tempVariables = []string{"TMPDIR=/tmp", "TMP=/tmp", "TEMP=/tmp"}

// NewPlan builds the rows of a start, makes its temporary folder and the agent home, and opens the
// descriptors of the agent's folder and of the read-only folders. The caller closes the plan after
// the sandbox started.
func NewPlan(spec Spec) (*Plan, error) {
	if platformKind == KindNone {
		return nil, ErrMissing
	}
	for _, path := range []string{spec.StateFolder, spec.Home, spec.AgentFolder} {
		if !cleanAbsolute(path) {
			return nil, errors.New("sandbox: not a clean absolute path: " + path)
		}
	}
	if spec.StartID == "" {
		return nil, errors.New("sandbox: a start without an identifier")
	}
	if spec.GitFolder != "" && !cleanAbsolute(spec.GitFolder) {
		return nil, errors.New("sandbox: not a clean absolute path: " + spec.GitFolder)
	}
	if spec.GlobalChat {
		if err := checkGlobalChat(spec); err != nil {
			return nil, err
		}
	} else if spec.ArchitectureTools {
		return nil, errors.New("sandbox: the Architecture tools belong to a global chat")
	}
	realHome, realState := resolvePath(spec.Home), resolvePath(spec.StateFolder)
	checkouts := linkedMainCheckoutPaths(spec)
	realAgent := resolvePath(spec.AgentFolder)
	for _, path := range checkouts {
		if within(spec.Home, path) || within(realHome, path) || overlaps(spec.StateFolder, path) || overlaps(realState, path) {
			return nil, errors.New("sandbox: a linked main checkout overlaps the home or state folder: " + path)
		}
		if within(path, realAgent) {
			return nil, errors.New("sandbox: the agent folder contains the linked main checkout: " + path)
		}
	}
	plan := &Plan{
		globalChat:     spec.GlobalChat,
		modelProxyPort: spec.ModelProxyPort,
		Dir:            spec.AgentFolder, TempFolder: TempFolder(spec.StateFolder, spec.StartID),
		Env: append([]string(nil), tempVariables...), interactive: spec.HookSocket != "",
		managedAccount: spec.HarnessFolder != "",
	}
	plan.Env = append(plan.Env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=tag.gpgSign", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=push.gpgSign", "GIT_CONFIG_VALUE_2=false")
	if platformKind == KindSeatbelt && plan.interactive {
		// Keep the helper reset in the plan so the runner merges it with the launch's Git
		// settings before adding the machine's signing key.
		plan.Env = gitenv.AppendConfig(plan.Env, gitenv.Setting{Key: "credential.helper", Value: ""})
	}
	ok := false
	defer func() {
		if !ok {
			plan.Close()
		}
	}()
	if err := prepareFolder(Folder(spec.StateFolder)); err != nil {
		return nil, err
	}
	if err := prepareTempFolder(spec.StateFolder, plan.TempFolder); err != nil {
		return nil, err
	}
	if spec.AgentID != "" {
		plan.HomeFolder = HomeFolder(spec.StateFolder, spec.AgentID)
		if err := preparePrivateFolder(spec.StateFolder, homesName, plan.HomeFolder); err != nil {
			return nil, err
		}
	} else {
		plan.HomeFolder = filepath.Join(plan.TempFolder, "home")
		if err := prepareFolder(plan.HomeFolder); err != nil {
			return nil, err
		}
	}
	paths := systemPaths
	if spec.GlobalChat {
		paths = chatSystemPaths
	}
	for _, path := range paths {
		plan.addHostPath(path)
	}
	plan.Rows = append(plan.Rows,
		Row{Kind: RowProc, Target: "/proc"},
		Row{Kind: RowDev, Target: "/dev", Writable: true},
		Row{Kind: RowBind, Target: "/tmp", Source: plan.TempFolder, Writable: true},
		Row{Kind: RowSymlink, Target: "/var/tmp", Source: "/tmp"},
		Row{Kind: RowBind, Target: spec.Home, Source: plan.HomeFolder, Writable: true},
	)
	// The main checkout of a worktree shows as an empty read-only folder that holds only the Git
	// folder, so that a write into the main checkout fails instead of landing in the agent home.
	if len(checkouts) > 0 {
		plan.mainCheckout = checkouts[0]
	}
	for _, path := range checkouts {
		plan.Rows = append(plan.Rows, Row{Kind: RowTmpfs, Target: path})
	}
	// The read-only folders come right after the agent home, so that every later row lies over
	// them: a read-only folder that holds the agent's folder still shows that folder writable.
	var mounts []Row
	if !spec.GlobalChat {
		first := len(plan.Rows)
		// A missing tool mount could silently fall back to the wrong version.
		// Fail closed, keeping these separate from optional project folders.
		tools := spec
		tools.ReadOnlyFolders = spec.ToolFolders
		plan.addReadOnlyFolders(tools, realHome, realState, checkouts, true)
		if len(plan.Refused)+len(plan.Skipped) > 0 {
			return nil, errors.New("sandbox: required development tool folder is unavailable")
		}
		plan.addReadOnlyFolders(spec, realHome, realState, checkouts, false)
		mounts = append(mounts, plan.Rows[first:]...)
		if exists(GitConfigFile(spec.StateFolder)) {
			plan.bind(filepath.Join(spec.Home, ".gitconfig"), GitConfigFile(spec.StateFolder), false)
		}
		if knownHosts := filepath.Join(spec.Home, ".ssh", "known_hosts"); regularFile(knownHosts) &&
			!checkoutOverlap(checkouts, knownHosts, resolvePath(knownHosts)) {
			plan.bind(knownHosts, knownHosts, false)
		}
		first = len(plan.Rows)
		plan.addSearchPath(spec, realHome, realState, checkouts)
		mounts = append(mounts, plan.Rows[first:]...)
	}
	for _, member := range spec.Members {
		if !cleanAbsolute(member) {
			return nil, errors.New("sandbox: a member of the launch is not a clean absolute path: " + member)
		}
		if checkoutOverlap(checkouts, member, resolvePath(member)) {
			return nil, errors.New("sandbox: a launch member overlaps the linked main checkout: " + member)
		}
		plan.bind(member, member, false)
	}
	for _, row := range []struct {
		path     string
		writable bool
	}{
		{spec.RunnerProgram, false}, {spec.ToolSocket, true}, {spec.RelaySocket, true}, {spec.HookSocket, true}, {spec.HarnessFolder, true},
		{spec.CodexSessionFolder, true}, {spec.SSHAuthSocket, true},
		{spec.CloudCredentialsFile, false}, {spec.SigningKey, false},
	} {
		if row.path == "" {
			continue
		}
		if !cleanAbsolute(row.path) {
			return nil, errors.New("sandbox: not a clean absolute path: " + row.path)
		}
		if checkoutOverlap(checkouts, row.path, resolvePath(row.path)) {
			return nil, errors.New("sandbox: a launch path overlaps the linked main checkout: " + row.path)
		}
		plan.bind(row.path, row.path, row.writable)
	}

	agent := spec.AgentFolderFile
	if agent == nil {
		file, err := openFolder(spec.AgentFolder)
		if err != nil {
			return nil, err
		}
		plan.opened = append(plan.opened, file)
		agent = file
	}
	checkout := Row{Kind: RowBindFD, Target: spec.AgentFolder, File: agent, Writable: !spec.ReadOnlyCheckout}
	plan.Rows = append(plan.Rows, checkout)
	mounts = append(mounts, checkout)
	if spec.GitFolder != "" {
		realGit := resolvePath(spec.GitFolder)
		if !within(spec.GitFolder, spec.AgentFolder) {
			plan.bind(spec.GitFolder, spec.GitFolder, !spec.ReadOnlyCheckout)
			mounts = append(mounts, Row{Target: spec.GitFolder})
		}
		if !spec.ReadOnlyCheckout {
			if err := plan.protectWorktrees(spec); err != nil {
				return nil, err
			}
		}
		// The runner and the owner run Git in this repository outside the sandbox (rule 14).
		for _, name := range []string{"config", "hooks"} {
			if path := filepath.Join(spec.GitFolder, name); exists(path) {
				resolved := resolvePath(path)
				if !within(resolved, realGit) && checkoutOverlap(checkouts, resolved, resolved) {
					return nil, errors.New("sandbox: a Git settings path exposes the linked main checkout: " + path)
				}
				if name == "config" && len(checkouts) > 0 && platformKind == KindBubblewrap {
					if err := plan.showCheckoutConfig(spec, path); err != nil {
						return nil, err
					}
					continue
				}
				plan.bind(path, path, false)
			}
		}
	}
	if !spec.GlobalChat {
		if err := plan.addPersonalPaths(spec); err != nil {
			return nil, err
		}
	}
	if spec.AntigravityPathFilter {
		if err := plan.addAntigravityPathFilter(spec); err != nil {
			return nil, err
		}
	}
	for _, path := range checkouts {
		plan.Rows = append(plan.Rows, Row{Kind: RowRemountRO, Target: path})
	}
	if folder := spec.AttachmentsFolder; folder != "" {
		if !cleanAbsolute(folder) {
			return nil, errors.New("sandbox: not a clean absolute path: " + folder)
		}
		if checkoutOverlap(checkouts, folder, resolvePath(folder)) {
			return nil, errors.New("sandbox: the attachments folder overlaps the linked main checkout: " + folder)
		}
		if info, err := os.Lstat(folder); err == nil && info.IsDir() {
			plan.bind(folder, folder, false)
			mounts = append(mounts, Row{Target: folder})
		}
	}
	if !spec.GlobalChat {
		if err := plan.protectEnvironment(context.Background(), spec.StateFolder, mounts); err != nil {
			return nil, err
		}
	}
	ok = true
	return plan, nil
}

// hiddenCheckoutSetting ends the Git config that an agent sees of a repository whose main checkout is
// hidden. The folder that it names does not exist. Git reads the setting only for the main checkout,
// so that Git refuses "git status" there instead of reporting every hidden file as deleted (issue
// 2572). A linked worktree has a working folder of its own. The setting core.bare would do the same,
// but Git would then let a push move the branch that the main checkout has open.
const hiddenCheckoutSetting = "\n[core]\n\tworktree = /the-main-checkout-is-hidden-from-this-agent\n"

// showCheckoutConfig shows the config of the common Git folder with hiddenCheckoutSetting. A repository
// with the extension worktreeConfig keeps its config as it is, because Git then reads the setting for
// each linked worktree as well. HiddenCheckout tells the agent about the folder in both cases.
func (p *Plan) showCheckoutConfig(spec Spec, path string) error {
	config, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToLower(string(config)), "worktreeconfig") {
		p.bind(path, path, false)
		return nil
	}
	file, err := os.CreateTemp(Folder(spec.StateFolder), "git-config-")
	if err != nil {
		return err
	}
	p.opened = append(p.opened, file)
	if err := os.Remove(file.Name()); err != nil {
		return err
	}
	if _, err := file.WriteString(string(config) + hiddenCheckoutSetting); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	p.Rows = append(p.Rows, Row{Kind: RowData, Target: path, File: file})
	return nil
}

// HiddenCheckout returns the main checkout that the sandbox of a linked worktree hides, or "".
func HiddenCheckout(agentFolder, gitFolder string) string {
	if paths := linkedMainCheckoutPaths(Spec{AgentFolder: agentFolder, GitFolder: gitFolder}); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// hiddenEntryName is the empty file of the sandbox's folder that nobody may read, which the plan
// mounts over each personal file.
const hiddenEntryName = "hidden-entry"

// HiddenEntry returns the empty file that the plan mounts over each personal file.
func HiddenEntry(state string) string { return filepath.Join(state, folderName, hiddenEntryName) }

// addPersonalPaths hides each path of the agent's repository that the owner labelled "Personal"
// (stage 2, part 9, sprint J, "Personal hides a path from agents"). The labels are those that the
// runner stored last, so a new label reaches an agent at its next start. A labelled folder shows as
// an empty read-only folder, and a labelled file as an empty entry that nobody may read. A path that
// does not exist, or that a link leads to, gets no row: a mount would create the path in the agent's
// folder or follow the link out of it.
func (p *Plan) addPersonalPaths(spec Spec) error {
	paths := labels.Personal(spec.StateFolder, spec.GitFolder, spec.AgentFolder)
	if len(paths) == 0 {
		return nil
	}
	entry := HiddenEntry(spec.StateFolder)
	prepared := false
	for _, rel := range paths {
		target, info, ok := agentEntry(spec.AgentFolder, rel)
		if !ok {
			continue
		}
		switch {
		case info.IsDir():
			p.Rows = append(p.Rows, Row{Kind: RowTmpfs, Target: target}, Row{Kind: RowRemountRO, Target: target})
		case info.Mode().IsRegular():
			if !prepared {
				if err := prepareHiddenEntry(entry); err != nil {
					return err
				}
				prepared = true
			}
			p.bind(target, entry, false)
		default:
			continue
		}
		p.Hidden = append(p.Hidden, target)
	}
	return nil
}

// agentEntry returns the path of rel in the agent's folder and its information, when every folder on
// the way is a folder and not a link, and the entry itself is not a link.
func agentEntry(agentFolder, rel string) (string, os.FileInfo, bool) {
	if labels.ValidPath(rel) != nil {
		return "", nil, false
	}
	current := agentFolder
	elements := strings.Split(rel, "/")
	for i, element := range elements {
		current = filepath.Join(current, element)
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", nil, false
		}
		if i == len(elements)-1 {
			return current, info, true
		}
		if !info.IsDir() {
			return "", nil, false
		}
	}
	return "", nil, false
}

// prepareHiddenEntry makes the empty file with the mode 0000 that the plan mounts over each personal
// file. A file of another shape at its name is replaced.
func prepareHiddenEntry(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() && info.Size() == 0 {
			return os.Chmod(path, 0)
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0)
}

// linkedMainCheckoutPaths returns the parent of the common Git folder of a linked worktree, with
// its resolved spelling if different. Both spellings may be visible through Linux mounts.
func linkedMainCheckoutPaths(spec Spec) []string {
	if spec.GitFolder == "" || within(spec.GitFolder, spec.AgentFolder) {
		return nil
	}
	checkout := filepath.Dir(spec.GitFolder)
	if resolved := resolvePath(checkout); resolved != checkout {
		return []string{checkout, resolved}
	}
	return []string{checkout}
}

func checkoutOverlap(checkouts []string, path, resolved string) bool {
	for _, checkout := range checkouts {
		if overlaps(path, checkout) || overlaps(resolved, checkout) {
			return true
		}
	}
	return false
}

// Close closes the descriptors that the plan opened.
func (p *Plan) Close() {
	if p == nil {
		return
	}
	for _, file := range p.opened {
		_ = file.Close()
	}
	p.opened = nil
	p.net.close()
}

func (p *Plan) bind(target, source string, writable bool) {
	p.Rows = append(p.Rows, Row{Kind: RowBind, Target: target, Source: source, Writable: writable})
}

// addHostPath shows a system path read-only, or as the same link, when it exists.
func (p *Plan) addHostPath(path string) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Readlink(path); err == nil {
			p.Rows = append(p.Rows, Row{Kind: RowSymlink, Target: path, Source: target})
		}
		return
	}
	p.bind(path, path, false)
}

// addReadOnlyFolders mounts each read-only folder of the project at its own path, from a descriptor
// opened after its links were resolved (rule 51c).
func (p *Plan) addReadOnlyFolders(spec Spec, realHome, realState string, checkouts []string, selectedTools bool) {
	for _, given := range spec.ReadOnlyFolders {
		path, ok := expandHome(given, spec.Home)
		candidate := selectedTools && (toolsets.ManagedVersion(filepath.Join(spec.StateFolder, "tools"), path) ||
			toolsets.ManagedVersion(filepath.Join(realState, "tools"), path))
		if !ok || !candidate && !safeReadOnly(path, spec.Home, spec.StateFolder) || checkoutOverlap(checkouts, path, path) {
			p.Refused = append(p.Refused, given)
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if errors.Is(err, os.ErrNotExist) {
			p.Skipped = append(p.Skipped, given)
			continue
		}
		managed := candidate && managedToolPath(path, resolved, spec.StateFolder, realState)
		if err != nil || candidate && !managed || !candidate && (!safeReadOnly(resolved, spec.Home, spec.StateFolder) ||
			!safeReadOnly(resolved, realHome, realState)) || checkoutOverlap(checkouts, path, resolved) {
			p.Refused = append(p.Refused, given)
			continue
		}
		file, err := openFolder(resolved)
		if err != nil {
			p.Skipped = append(p.Skipped, given)
			continue
		}
		p.opened = append(p.opened, file)
		p.Rows = append(p.Rows, Row{Kind: RowBindFD, Target: path, Source: resolved, File: file})
	}
}

// managedToolPath allows a selected version below the real state directory.
// A configured alias for the state directory must preserve the relative path.
func managedToolPath(path, real, state, realState string) bool {
	if !toolsets.ManagedVersion(filepath.Join(realState, "tools"), real) {
		return false
	}
	rel, err := filepath.Rel(state, path)
	return real == path || err == nil && filepath.IsLocal(rel) && filepath.Join(realState, rel) == real
}

// safeReadOnly refuses a folder that is the root, that holds the owner's home folder, or that
// holds or lies inside a state folder (rule 51b, and the folders that hold them).
func safeReadOnly(path, home, state string) bool {
	return cleanAbsolute(path) && path != "/" && !within(home, path) && !overlapsState(path, home, state)
}

// overlapsState reports whether path holds or lies inside the runner's state folder or a folder that
// held the same keys under the runner's former name. The runner never opens a former folder itself.
func overlapsState(path, home, state string) bool {
	former := []string{filepath.Join(home, ".local", "state", "lgtm-client")}
	parent := filepath.Dir(state)
	if filepath.Base(state) == "runner" {
		// The desktop and the Windows program keep the state in a folder of this name.
		former = append(former, filepath.Join(parent, "client"))
	}
	if filepath.Base(parent) == "runners" {
		// The desktop keeps one folder for each remote server.
		former = append(former, filepath.Join(filepath.Dir(parent), "clients"))
	}
	return overlaps(path, state) || slices.ContainsFunc(former, func(folder string) bool { return overlaps(path, folder) })
}

// expandHome turns ~/ into the owner's home folder and refuses a path with a component "..".
func expandHome(path, home string) (string, bool) {
	if path == "~" {
		return home, true
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = home + "/" + rest
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", false
		}
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	return filepath.Clean(path), true
}

// addSearchPath shows each folder of the search path inside the owner's home, and the folder of
// each link in it that points elsewhere inside the owner's home, read-only.
func (p *Plan) addSearchPath(spec Spec, realHome, realState string, checkouts []string) {
	shown := map[string]bool{}
	allowed := func(dir, home, state string) bool {
		return cleanAbsolute(dir) && within(dir, home) && dir != home && !overlapsState(dir, home, state)
	}
	show := func(dir string) {
		if !shown[dir] {
			shown[dir] = true
			p.bind(dir, dir, false)
		}
	}
	for _, dir := range filepath.SplitList(spec.SearchPath) {
		if !allowed(dir, spec.Home, spec.StateFolder) {
			continue
		}
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil || !allowed(realDir, realHome, realState) || checkoutOverlap(checkouts, dir, realDir) {
			continue
		}
		info, err := os.Stat(realDir)
		if err != nil || !info.IsDir() {
			continue
		}
		show(dir)
		entries, err := os.ReadDir(realDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			target, err := filepath.EvalSymlinks(filepath.Join(realDir, entry.Name()))
			if err != nil {
				continue
			}
			folder := filepath.Dir(target)
			if !allowed(folder, realHome, realState) {
				continue
			}
			// Keep the home spelling used by the other rows of the plan.
			mount := filepath.Join(spec.Home, strings.TrimPrefix(folder, realHome))
			if allowed(mount, spec.Home, spec.StateFolder) && !within(mount, dir) && !checkoutOverlap(checkouts, mount, folder) {
				show(mount)
			}
		}
	}
}

// resolvePath resolves a path's links and preserves missing components below the nearest existing
// folder. Seatbelt needs this for socket paths that do not exist yet (rule 47).
func resolvePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolvePath(parent), filepath.Base(path))
}

// protectWorktrees keeps Git's registry readable for branch checks. Its
// children include future worktrees and legacy checkouts with no lock. Only
// the agent's own index, HEAD and other private state need to be writable.
func (p *Plan) protectWorktrees(spec Spec) error {
	registry := filepath.Join(spec.GitFolder, "worktrees")
	// A repository agent can start before the first team. Give its sandbox
	// a read-only mount point now, so it also covers worktrees added later.
	if spec.GitFolder == filepath.Join(spec.AgentFolder, ".git") {
		if err := os.Mkdir(registry, 0755); err != nil && !os.IsExist(err) {
			return err
		}
	}
	if info, err := os.Lstat(registry); err != nil || !info.IsDir() {
		return errors.New("sandbox: invalid Git worktree registry")
	}
	p.bind(registry, registry, false)
	if within(spec.GitFolder, spec.AgentFolder) {
		return nil // The main checkout has no private worktree entry.
	}
	dot := filepath.Join(spec.AgentFolder, ".git")
	if fi, err := os.Lstat(dot); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	line, err := firstLine(dot)
	private, ok := strings.CutPrefix(line, "gitdir: ")
	if err != nil || !ok || !cleanAbsolute(private) || filepath.Dir(private) != registry {
		return nil
	}
	back, err := firstLine(filepath.Join(private, "gitdir"))
	if err != nil || filepath.Clean(back) != dot {
		return nil
	}
	// Pin the directory when the plan is built. A worker must never be
	// granted write access to another registration through a replaced path.
	file, err := openFolder(private)
	if err != nil {
		return err
	}
	p.opened = append(p.opened, file)
	p.Rows = append(p.Rows, Row{Kind: RowBindFD, Target: private, File: file, Writable: true})
	for _, path := range []string{dot, filepath.Join(private, "gitdir"), filepath.Join(private, "commondir"), filepath.Join(private, "locked")} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && filepath.Base(path) == "locked" {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("sandbox: invalid Git worktree registration")
		}
		p.bind(path, path, false)
	}
	return nil
}

// GitCommonFolder returns the common Git folder of a checkout: its .git folder, or for a worktree
// the folder that the worktree's Git folder names in commondir.
func GitCommonFolder(folder string) (string, error) {
	dot := filepath.Join(folder, ".git")
	info, err := os.Lstat(dot)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return dot, nil
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("sandbox: .git is neither a folder nor a file: " + dot)
	}
	gitdir, err := firstLine(dot)
	if err != nil {
		return "", err
	}
	gitdir, ok := strings.CutPrefix(gitdir, "gitdir: ")
	if !ok || gitdir == "" {
		return "", errors.New("sandbox: .git names no Git folder: " + dot)
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(folder, gitdir)
	}
	gitdir = filepath.Clean(gitdir)
	common, err := firstLine(filepath.Join(gitdir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		return gitdir, nil
	}
	if err != nil || common == "" {
		return "", errors.New("sandbox: unreadable commondir in " + gitdir)
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitdir, common)
	}
	return filepath.Clean(common), nil
}

func firstLine(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if scanner.Scan() {
		return strings.TrimSpace(scanner.Text()), nil
	}
	return "", scanner.Err()
}

func cleanAbsolute(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

// within reports whether path is folder or lies inside it.
func within(path, folder string) bool {
	return path == folder || folder == "/" || strings.HasPrefix(path, folder+"/")
}

func overlaps(path, folder string) bool {
	return within(path, folder) || within(folder, path)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func regularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
