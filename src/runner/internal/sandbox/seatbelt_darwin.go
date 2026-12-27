package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// SandboxExec is the program that applies a Seatbelt profile on macOS (rule 47).
const SandboxExec = "/usr/bin/sandbox-exec"

// envProgram sets HOME and TMPDIR for the first process inside the sandbox (rules 42 and 43).
// Seatbelt cannot show the agent home at the owner's home path, so the variables name it instead.
const envProgram = "/usr/bin/env"

// platformKind is the sandbox of this platform.
const platformKind = KindSeatbelt

// seatbeltProgram is the sandbox program that the probe and Choose take. Tests replace it.
var seatbeltProgram = SandboxExec

// mDNSResponderSocket is the socket through which macOS resolves names.
const mDNSResponderSocket = "/private/var/run/mDNSResponder"

// devices are the devices that the sandbox may write, as /dev on Linux holds only these.
var devices = []string{"/dev/null", "/dev/zero", "/dev/random", "/dev/urandom", "/dev/tty", "/dev/ptmx", "/dev/dtracehelper"}

// SeatbeltCommand returns the command line that starts argv inside a Seatbelt sandbox of plan.
// Seatbelt confines by path and cannot move a folder, so the command differs from bubblewrap's:
//
//   - The profile allows by default, then denies every read under the owner's home folder and the
//     state folder and every write anywhere, and then allows again each row of the plan at its host
//     path, with the same access (rule 44).
//   - HOME names the agent home and TMPDIR the start's temporary folder (rules 42 and 43). The
//     runner copies the Git settings file into the agent home as .gitconfig, and the profile denies
//     writing it.
//   - No descriptor is passed. The caller starts the command in plan.Dir, because sandbox-exec has
//     no option for the working folder.
func SeatbeltCommand(program string, plan *Plan, argv []string) (Command, error) {
	if !filepath.IsAbs(program) || plan == nil || len(argv) == 0 {
		return Command{}, errors.New("sandbox: incomplete command")
	}
	profile, err := seatbeltProfile(plan)
	if err != nil {
		return Command{}, err
	}
	if err := writeAgentGitConfig(plan); err != nil {
		return Command{}, err
	}
	agentHome := plan.HomeFolder
	args := []string{program, "-p", profile, envProgram, "HOME=" + agentHome}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		args = append(args, name+"="+plan.TempFolder)
	}
	if plan.interactive || plan.globalChat {
		// Claude Code creates Bash tool files in its own temporary directory. Without this name it
		// makes a folder in /tmp, which a global chat cannot write, and then does not start.
		args = append(args, "CLAUDE_CODE_TMPDIR="+plan.TempFolder)
	}
	args = append(args, argv...)
	return Command{Path: program, Args: args}, nil
}

// wrapCommand is the platform's command line of a sandbox.
func wrapCommand(program string, plan *Plan, argv []string) (Command, error) {
	return SeatbeltCommand(program, plan, argv)
}

// stateOf returns the state folder of a plan, from its temporary folder: state/sandbox/tmp/<hash>.
func stateOf(plan *Plan) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(plan.TempFolder)))
}

// homeOf returns the owner's home folder of a plan: the target of the row that shows the agent home.
func homeOf(plan *Plan) (string, error) {
	agentHome := plan.HomeFolder
	for _, row := range plan.Rows {
		if row.Kind == RowBind && row.Source == agentHome && row.Target != agentHome {
			return row.Target, nil
		}
	}
	return "", errors.New("sandbox: the plan shows no agent home")
}

// profileWriter collects the lines of a profile. The first path that cannot be named stops it.
type profileWriter struct {
	lines []string
	err   error
}

func (w *profileWriter) line(text string) { w.lines = append(w.lines, text) }

// rule writes "(action operation (filter "path"))" with the path resolved.
func (w *profileWriter) rule(action, operation, filter, path string) {
	literal, err := sbplString(resolvePath(path))
	if err != nil {
		if w.err == nil {
			w.err = err
		}
		return
	}
	w.line("(" + action + " " + operation + " (" + filter + " " + literal + "))")
}

// show allows a path again with the access of its row. A read-only row denies writing, so that it
// lies over a writable row before it, as a read-only mount lies over a writable one.
func (w *profileWriter) show(path string, writable bool) {
	w.rule("allow", "file-read*", "subpath", path)
	if writable {
		w.rule("allow", "file-write*", "subpath", path)
	} else {
		w.rule("deny", "file-write*", "subpath", path)
	}
}

// seatbeltProfile builds the profile of a plan. A later rule of a profile wins over an earlier one.
func seatbeltProfile(plan *Plan) (string, error) {
	state := stateOf(plan)
	if filepath.Base(filepath.Dir(plan.TempFolder)) != tempName || filepath.Base(Folder(state)) != folderName ||
		filepath.Dir(filepath.Dir(plan.TempFolder)) != Folder(state) {
		return "", errors.New("sandbox: the plan's temporary folder is not in a state folder")
	}
	home, err := homeOf(plan)
	if err != nil {
		return "", err
	}
	agentHome, gitConfig := plan.HomeFolder, GitConfigFile(state)
	w := &profileWriter{}
	w.line("(version 1)")
	w.line("(allow default)")
	// Rules 9 and 10: the owner's home folder and the state folder are hidden.
	hidden := []string{resolvePath(home)}
	w.rule("deny", "file-read*", "subpath", home)
	if !within(resolvePath(state), hidden[0]) {
		hidden = append(hidden, resolvePath(state))
		w.rule("deny", "file-read*", "subpath", state)
	}
	if plan.globalChat {
		// Other agents can read outside the owner and state folders. A global
		// chat can read only the paths that its plan grants below.
		w.line("(deny file-read*)")
		// macOS lists the root folder while it loads any program, and stops the program without
		// this. The grant is for the names in that folder, not for anything below it.
		w.line(`(allow file-read-data (literal "/"))`)
		// These are links of macOS into /private. A path through one of them, such as TMPDIR,
		// resolves only when the link itself can be read. What it leads to keeps its own rule.
		for _, link := range []string{"/etc", "/tmp", "/var", "/private/var/select/sh"} {
			w.line(`(allow file-read* (literal "` + link + `"))`)
		}
		hidden = []string{"/"}
	}
	w.line("(deny file-write*)")
	// Rule 43: macOS has no private /tmp, so the shared temporary folders stay writable.
	if plan.modelProxyPort == 0 && !plan.globalChat {
		w.rule("allow", "file-write*", "subpath", "/private/tmp")
		if folder := userFolder(); folder != "" {
			w.rule("allow", "file-write*", "subpath", folder)
		}

	}
	var shown []string
	for _, row := range plan.Rows {
		switch row.Kind {
		case RowBind:
			switch {
			case row.Source == gitConfig:
				// Rule 42: the copy in the agent home is readable through the agent home, and
				// no write reaches it.
				w.rule("deny", "file-write*", "literal", filepath.Join(agentHome, ".gitconfig"))
			case row.Source == HiddenEntry(state):
				// A personal file is denied by its path below (sprint J of part 9).
			default:
				// The agent home and the start's temporary folder show at their own paths
				// (rules 42 and 43); every other row shows at its host path.
				w.show(row.Source, row.Writable)
				shown = append(shown, row.Source)
			}
		case RowBindFD:
			path := row.Source
			if path == "" {
				path = row.Target
			}
			w.show(path, row.Writable)
			shown = append(shown, path)
		case RowDev:
			for _, device := range devices {
				if plan.globalChat {
					w.rule("allow", "file-read*", "literal", device)
				}
				w.rule("allow", "file-write*", "literal", device)
			}
			w.line(`(allow file-write* (regex #"^/dev/ttys[0-9]+$"))`)
			w.rule("allow", "file-write*", "subpath", "/dev/fd")
		case RowTmpfs:
			if row.Target == plan.mainCheckout {
				// Deny the linked main checkout before the worktree and common Git folder are shown.
				w.rule("deny", "file-read*", "subpath", row.Target)
				w.rule("deny", "file-write*", "subpath", row.Target)
				hidden = append(hidden, resolvePath(row.Target))
			}
		case RowProc, RowSymlink, RowRemountRO:
			// The process list stays shared (rule 51). The links of the host stay as they are.
		default:
			return "", errors.New("sandbox: unknown row")
		}
	}
	// A folder on the way to a shown path shows its metadata, but not its entries, so that a
	// lookup of a real path works.
	ancestors := map[string]bool{}
	for _, path := range shown {
		path = resolvePath(path)
		for _, root := range hidden {
			if !within(path, root) || path == root {
				continue
			}
			for dir := filepath.Dir(path); within(dir, root) && !ancestors[dir]; dir = filepath.Dir(dir) {
				ancestors[dir] = true
				w.rule("allow", "file-read-metadata", "literal", dir)
				if dir == root {
					break
				}
			}
		}
	}
	// Node discovers native libraries by listing directories before opening a verified member.
	// This grant is for the directory entry itself. File reads still require their own rules.
	for _, dir := range plan.NativeModuleDirs {
		literal, err := sbplString(dir)
		if err != nil {
			return "", err
		}
		w.line("(allow file-read-data (require-all (vnode-type DIRECTORY) (literal " + literal + ")))")
	}
	w.line(denyEnvironmentFiles)
	// Sprint J of part 9: each path that the owner labelled "Personal" is denied last, so that no
	// row of the agent's folder shows it again.
	for _, path := range plan.Hidden {
		w.rule("deny", "file-read*", "subpath", path)
		w.rule("deny", "file-write*", "subpath", path)
	}
	for _, path := range plan.Protected {
		w.rule("deny", "file-write*", "subpath", path)
	}
	if plan.managedAccount {
		// A private HOME does not select a private Keychain. Refuse the user's
		// credential store and its dialogs for both login and restored accounts.
		// Secure Transport uses SecurityServer and trustd for HTTPS.
		keychains := filepath.Join(home, "Library", "Keychains")
		w.rule("deny", "file-read*", "subpath", keychains)
		w.rule("deny", "file-write*", "subpath", keychains)
		for _, service := range []string{
			"com.apple.securityd.xpc", "com.apple.securityd", "com.apple.secd",
			"com.apple.security.keychaind", "com.apple.security.agent", "com.apple.security.agent.login",
			"com.apple.security.authhost", "com.apple.authd",
		} {
			w.line(`(deny mach-lookup (global-name "` + service + `"))`)
		}
	}
	// Rule 58: no outbound connection reaches the loopback addresses, or a local socket outside the
	// paths of the paths table. The socket of mDNSResponder stays reachable, because every name
	// lookup of macOS goes through it. Other outbound connections stay allowed.
	if port := plan.modelProxyPort; port != 0 {
		if port < 1024 || port > 65535 {
			return "", errors.New("sandbox: invalid model relay port")
		}
		w.line(`(deny network-outbound (remote ip "*:*"))`)
		w.line(`(allow network-outbound (remote ip "localhost:` + strconv.Itoa(port) + `"))`)
	} else {
		w.line(`(deny network-outbound (remote ip "localhost:*"))`)
	}
	w.line(`(deny network-outbound (remote unix-socket (subpath "/")))`)
	for _, path := range append(shown, mDNSResponderSocket) {
		literal, err := sbplString(resolvePath(path))
		if err != nil {
			if w.err == nil {
				w.err = err
			}
			continue
		}
		w.line("(allow network-outbound (remote unix-socket (subpath " + literal + ")))")
	}
	// Rule 45: a signal reaches only a process of the same sandbox.
	w.line("(deny signal)")
	w.line("(allow signal (target same-sandbox))")
	if w.err != nil {
		return "", w.err
	}
	return strings.Join(w.lines, "\n") + "\n", nil
}

// writeAgentGitConfig copies the Git settings file into the agent home as .gitconfig (rule 42),
// when the plan shows the file. The copy replaces whatever an agent left at that name.
func writeAgentGitConfig(plan *Plan) error {
	state := stateOf(plan)
	source := GitConfigFile(state)
	shown := false
	for _, row := range plan.Rows {
		if row.Kind == RowBind && row.Source == source {
			shown = true
		}
	}
	if !shown {
		return nil
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	agentHome := plan.HomeFolder
	target := filepath.Join(agentHome, ".gitconfig")
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	}
	temp, err := os.CreateTemp(agentHome, ".gitconfig-")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, werr := temp.Write(data)
	cerr := temp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, target)
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}

// sbplString quotes a path as a string of the profile language. A control character could end the
// string or the line, so a path that holds one is refused.
func sbplString(path string) (string, error) {
	for _, c := range path {
		if c < 0x20 || c == 0x7f {
			return "", errors.New("sandbox: a path with a control character: " + strings.ToValidUTF8(path, "?"))
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`, nil
}

var (
	userFolderOnce  sync.Once
	userFolderValue string
)

// userFolder returns the user's folder under /private/var/folders, which holds the user's temporary
// folder and caches of macOS (rule 43). It is empty when it cannot be found.
func userFolder() string {
	userFolderOnce.Do(func() {
		temp := ""
		if out, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output(); err == nil {
			temp = strings.TrimSpace(string(out))
		}
		if temp == "" {
			temp = os.TempDir()
		}
		folder := resolvePath(filepath.Dir(filepath.Clean(temp)))
		if strings.HasPrefix(folder, "/private/var/folders/") {
			userFolderValue = folder
		}
	})
	return userFolderValue
}

// Match new files too. Exclude templates from this deny without granting access
// to templates inside a folder already denied by a different rule.
const denyEnvironmentFiles = `(deny file-read* file-write*
 (require-all (regex #"/[.][eE][nN][vV]([.][^/]*)?$")
 (require-not (regex #"/[.][eE][nN][vV][.]([eE][xX][aA][mM][pP][lL][eE]|[sS][aA][mM][pP][lL][eE])$"))))`
