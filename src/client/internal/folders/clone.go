package folders

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// CloneLimit is how long one clone may run before it is stopped and refused.
const CloneLimit = 30 * time.Minute

// cloneStagePrefix starts the name of the temporary folder of a clone. The cleanup at the next
// start removes only a folder whose name starts with it.
const cloneStagePrefix = ".lgtm-clone-"

// cloneNotesFolder is the folder in the client's state folder that holds one note for each clone
// that runs. A note is named after the clone's operation and holds the path of its temporary folder.
const cloneNotesFolder = "clones"

const maxCloneLinkBytes = 2048

// ErrCloneUnknown means a clone published its folder, its facts could not be reported, and the
// folder could not be removed again. A fixed refusal would be untrue, so the caller sends no report.
var ErrCloneUnknown = errors.New("The outcome of the clone is unknown.")

// CloneOptions supplies screening, the notes of the clone and its limit.
type CloneOptions struct {
	// SafeKey reports whether a name or a path holds no known secret.
	SafeKey func(string) bool
	// Home is the home folder that Inspect uses for the facts of the clone.
	Home string
	// StateDir is the client's state folder. The note of the temporary folder goes into it.
	StateDir string
	// Limit bounds the run of Git. Zero means CloneLimit.
	Limit time.Duration
	// Git is the Git program. Empty means the one on the client's search path.
	Git string
	// Credentials asks the server for the credentials of a clone of a link on GitHub, with
	// GetPushToken and the operation as clone_operation_id. Nil, a failed call or a reply with
	// machine_credentials clone with the machine's own keys, as before 2026-12-07.
	Credentials func(context.Context) (*linkv1.GetPushTokenResponse, error)
}

// CloneNoteFolder returns the folder of the notes of clones in the client's state folder.
func CloneNoteFolder(stateDir string) string { return filepath.Join(stateDir, cloneNotesFolder) }

// CloneRepository clones the command's link into the folder named after the repository in the
// configured repository folder, as MakeRepository uses that folder, or in the command's parent
// folder when it names one. A parent folder must exist, be a folder the client's user can write
// to, and not hold the name already; the owner decided on 2026-12-07 that a clone may go there.
//
// For a link on GitHub the clone first asks opts.Credentials. A token that it returns reaches Git
// through gitenv.LendToken, for the one clone command, and the origin of the clone is the
// command's link, which holds no token.
//
// Git clones into a temporary folder beside the target, with the client's own Git settings and
// keys, and the folder is renamed into place when the clone is whole. The temporary folder is noted
// in the state folder until it is gone, so that RemoveCutClones removes it at the next start when a
// clone was cut off. Git never asks a question, and its standard error output stays on the machine.
//
// A nil error carries facts or a fixed refusal. A published folder whose facts cannot be read, or
// hold a known secret, is removed again and refused. ErrCloneUnknown means that such a folder could
// not be removed. The context's error means the clone was cut off.
func CloneRepository(ctx context.Context, configured string, command *linkv1.CloneRepository, opts CloneOptions) (
	*linkv1.FolderFacts, linkv1.CloneRefusal, error,
) {
	const (
		none        = linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED
		nameExists  = linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS
		pathRefuse  = linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE
		readRefuse  = linkv1.CloneRefusal_CLONE_REFUSAL_NOT_READABLE
		failed      = linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED
		timedOut    = linkv1.CloneRefusal_CLONE_REFUSAL_TIMED_OUT
		notWritable = linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE
	)
	name := command.GetName()
	if !validRepositoryName(name) || opts.SafeKey == nil || !opts.SafeKey(name) {
		return nil, pathRefuse, nil
	}
	link := command.GetCloneLink()
	if !validCloneLink(link) || opts.StateDir == "" {
		return nil, failed, nil
	}
	var root *os.File
	var canonical, expected string
	if command.ParentFolder != nil {
		var refusal linkv1.CloneRefusal
		configured, root, canonical, refusal = openCloneParent(ctx, command.GetParentFolder(), opts.Home)
		if refusal != none {
			return nil, refusal, nil
		}
		expected = canonical
	} else {
		configured, expected = repositoryRootFor(configured, command.GetExpectedRoot(), command.GetUseWorkspace())
		var err error
		root, canonical, err = OpenRepositoryRoot(ctx, configured)
		if err != nil {
			if errors.Is(err, errFolderUnreadable) {
				return nil, readRefuse, nil
			}
			return nil, pathRefuse, nil
		}
	}
	defer root.Close()
	path := filepath.Join(canonical, name)
	if canonical != expected || len(path) > maxResolvedFolderBytes || !opts.SafeKey(path) {
		return nil, pathRefuse, nil
	}
	rootFD := int(root.Fd())
	var entry unix.Stat_t
	switch err := unix.Fstatat(rootFD, name, &entry, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return nil, nameExists, nil
	case !errors.Is(err, unix.ENOENT):
		return nil, readRefuse, nil
	}
	git := opts.Git
	if git == "" {
		git = FindGit()
	}
	if git == "" {
		return nil, failed, nil
	}

	stageName := cloneStagePrefix + rand.Text()
	stage := filepath.Join(canonical, stageName)
	note := filepath.Join(CloneNoteFolder(opts.StateDir), command.GetOperationId())
	if !validCloneNoteName(command.GetOperationId()) || writeCloneNote(note, stage) != nil {
		return nil, failed, nil
	}
	// retire removes the temporary folder and then its note. A folder that stays keeps its note for
	// the cleanup at the next start.
	retire := func() {
		if removeCloneStage(stage) {
			_ = os.Remove(note)
		}
	}
	if err := unix.Mkdirat(rootFD, stageName, 0o700); err != nil {
		_ = os.Remove(note)
		if command.ParentFolder != nil && (errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EROFS)) {
			return nil, notWritable, nil
		}
		return nil, readRefuse, nil
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = CloneLimit
	}
	cloneCtx, cancel := context.WithTimeout(ctx, limit)
	source, lend, ok := cloneSource(cloneCtx, link, opts.Credentials)
	var code int
	var err error
	if ok {
		_, code, err = runRepositoryGitWith(cloneCtx, git, canonical, true, nil, lend,
			"-c", "protocol.ext.allow=never", "clone", "--quiet", "--", source, stage)
		if err == nil && code == 0 && source != link {
			// The clone came from the HTTPS address of the link. Its origin is the link itself.
			_, code, err = runRepositoryGit(cloneCtx, git, stage, false, nil, "remote", "set-url", "origin", "--", link)
		}
	}
	expired := cloneCtx.Err() != nil
	cancel()
	switch {
	case ctx.Err() != nil:
		retire()
		return nil, none, ctx.Err()
	case expired:
		retire()
		return nil, timedOut, nil
	case !ok || err != nil || code != 0:
		retire()
		return nil, failed, nil
	}

	matches, rootErr := repositoryRootMatches(ctx, configured, canonical, root)
	if ctx.Err() != nil {
		retire()
		return nil, none, ctx.Err()
	}
	if rootErr != nil || !matches {
		retire()
		return nil, pathRefuse, nil
	}
	if err := publishRepository(rootFD, stageName, name); err != nil {
		retire()
		if errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY) {
			return nil, nameExists, nil
		}
		return nil, failed, nil
	}
	// The temporary folder is now the repository. Its note names a path that no longer exists.
	_ = os.Remove(note)
	_ = root.Sync()

	facts, refusal := Inspect(ctx, path, opts.Home)
	if ctx.Err() != nil {
		return nil, none, ctx.Err()
	}
	unusable := none
	switch {
	case refusal != folderOK || facts == nil || facts.GetResolvedPath() != path || facts.GetName() != name:
		unusable = readRefuse
	case !cloneFactsSafe(facts, opts.SafeKey):
		// The link would turn these facts into a refusal, and the folder would block the next set-up.
		unusable = pathRefuse
	}
	if unusable != none {
		// A clone whose facts cannot be reported is taken back into a temporary folder and removed,
		// so that a new set-up can clone again. A folder that cannot be taken back stays unknown.
		if writeCloneNote(note, stage) != nil {
			return nil, none, ErrCloneUnknown
		}
		if unix.Renameat(rootFD, name, rootFD, stageName) != nil {
			_ = os.Remove(note)
			return nil, none, ErrCloneUnknown
		}
		retire()
		return nil, unusable, nil
	}
	return facts, none, nil
}

// cloneFactsSafe reports whether the facts of a clone hold no known secret, as the link's filter
// checks them before it sends them.
func cloneFactsSafe(facts *linkv1.FolderFacts, safe func(string) bool) bool {
	for _, value := range []string{facts.GetResolvedPath(), facts.GetName(), facts.GetMainBranch(),
		facts.GetCheckedOutBranch(), facts.GetFirstCommit(), facts.GetCurrentCommit()} {
		if value != "" && !safe(value) {
			return false
		}
	}
	return true
}

// RemoveCutClones removes the temporary folder of every clone that a stop of the client cut off,
// and the note that names it. It removes only the exact folder that a note names, and only when
// that folder is a temporary folder of a clone. It returns the first error.
func RemoveCutClones(stateDir string) error {
	notes := CloneNoteFolder(stateDir)
	entries, err := os.ReadDir(notes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, entry := range entries {
		note := filepath.Join(notes, entry.Name())
		if !entry.Type().IsRegular() || !validCloneNoteName(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(note)
		if err != nil {
			first = cmpFirst(first, err)
			continue
		}
		stage := string(data)
		if !cloneStagePath(stage) {
			// A note that names no temporary folder of a clone is not followed.
			first = cmpFirst(first, os.Remove(note))
			continue
		}
		if !removeCloneStage(stage) {
			first = cmpFirst(first, errFolderUnreadable)
			continue
		}
		first = cmpFirst(first, os.Remove(note))
	}
	return first
}

func cmpFirst(first, next error) error {
	if first != nil {
		return first
	}
	return next
}

// cloneStagePath accepts an absolute, clean path whose last part is a temporary folder of a clone.
func cloneStagePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) <= maxResolvedFolderBytes &&
		utf8.ValidString(path) && !strings.ContainsRune(path, 0) &&
		strings.HasPrefix(filepath.Base(path), cloneStagePrefix) && len(filepath.Base(path)) > len(cloneStagePrefix)
}

// removeCloneStage removes the temporary folder of a clone and reports whether it is gone. A path
// that is no folder of this user, such as a link put in its place, is left alone.
func removeCloneStage(stage string) bool {
	info, err := os.Lstat(stage)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if os.RemoveAll(stage) != nil {
		return false
	}
	_, err = os.Lstat(stage)
	return errors.Is(err, fs.ErrNotExist)
}

// validCloneNoteName accepts an operation identifier as a plain file name.
func validCloneNoteName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func writeCloneNote(note, stage string) error {
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(note, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(stage)
	err = errors.Join(err, file.Sync(), file.Close())
	if err != nil {
		_ = os.Remove(note)
		return err
	}
	dir, err := os.Open(filepath.Dir(note))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// validCloneLink accepts an HTTPS or SSH link to a repository, with an optional user name and
// without a password: https://host/path, ssh://[user@]host[:port]/path, or [user@]host:path.
func validCloneLink(link string) bool {
	if link == "" || len(link) > maxCloneLinkBytes || !utf8.ValidString(link) || strings.HasPrefix(link, "-") ||
		strings.ContainsFunc(link, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) ||
		strings.Contains(link, "::") {
		return false
	}
	if scheme, _, ok := strings.Cut(link, "://"); ok {
		switch strings.ToLower(scheme) {
		case "https", "ssh":
		default:
			return false
		}
		parsed, err := url.Parse(link)
		if err != nil || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return false
		}
		if _, hasPassword := parsed.User.Password(); hasPassword {
			return false
		}
		if parsed.User != nil && parsed.User.Username() == "" {
			return false
		}
		if !validOriginHost(strings.TrimSuffix(strings.TrimPrefix(parsed.Hostname(), "["), "]")) || !validOriginPort(parsed.Port()) {
			return false
		}
		return strings.Trim(parsed.Path, "/") != ""
	}
	// The short form of SSH: the host ends at the first colon, and no slash comes before it.
	authority, path, ok := strings.Cut(link, ":")
	if !ok || strings.Contains(authority, "/") || path == "" || strings.HasPrefix(path, "-") {
		return false
	}
	host := authority
	if user, rest, hasUser := strings.Cut(authority, "@"); hasUser {
		if user == "" || strings.ContainsAny(user, ":@[]") {
			return false
		}
		host = rest
	}
	return validOriginHost(host) && strings.Trim(path, "/") != ""
}

// FindGit returns the resolved absolute path of the Git program on the client's search path, or
// an empty string.
func FindGit() string {
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

const maxRepositoryGitOutput = 1 << 20

var errRepositoryGitOutput = errors.New("Git wrote more output than the client reads.")

// runRepositoryGit runs one Git command in dir and returns its standard output and exit status.
//
// own selects the client's own Git settings and keys: the user's configuration, credential
// helpers and SSH keys stay in use. Without it Git reads no global or system configuration.
// Either way the repository's hooks and file system monitor are off, Git asks no question, and its
// standard error output is dropped. Variables of Git in the client's environment never reach it,
// so no command is pointed at another repository.
//
// The error is the context's error when the context ended, and another error when Git could not run
// or wrote too much. A nonzero exit status is returned with a nil error.
func runRepositoryGit(ctx context.Context, git, dir string, own bool, stdin []byte, args ...string) (string, int, error) {
	return runRepositoryGitWith(ctx, git, dir, own, stdin, nil, args...)
}

// runRepositoryGitWith is runRepositoryGit with lend, which may give the command a credential
// through gitenv.LendToken before it starts. Nil lends nothing.
func runRepositoryGitWith(ctx context.Context, git, dir string, own bool, stdin []byte, lend lender, args ...string) (string, int, error) {
	prefix := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}
	cmd := exec.CommandContext(ctx, git, append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = repositoryGitEnvironment(own)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if lend != nil {
		release, err := lend(cmd)
		if err != nil {
			return "", -1, err
		}
		defer release()
	}
	var stdout limitedGitOutput
	cmd.Stdout = &stdout
	// A new session has no terminal, so neither Git nor SSH can ask a question there.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", -1, ctx.Err()
	}
	if stdout.overflow {
		return "", -1, errRepositoryGitOutput
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return stdout.String(), exit.ExitCode(), nil
	}
	if err != nil {
		return "", -1, err
	}
	return stdout.String(), 0, nil
}

// repositoryGitEnvironment returns the environment of Git. The client's own environment keeps its
// search path, home folder and SSH agent, without any variable of Git or of an askpass program.
func repositoryGitEnvironment(own bool) []string {
	fixed := []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_MERGE_AUTOEDIT=no", "SSH_ASKPASS_REQUIRE=never"}
	if !own {
		return append(fixed, "PATH="+os.Getenv("PATH"), "HOME="+os.DevNull, "XDG_CONFIG_HOME="+os.DevNull,
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_ATTR_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	}
	env := make([]string, 0, 32)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch {
		case strings.HasPrefix(name, "GIT_"), name == "SSH_ASKPASS", name == "SSH_ASKPASS_REQUIRE",
			name == "LC_ALL", name == "DISPLAY", name == "WAYLAND_DISPLAY":
			continue
		}
		env = append(env, entry)
	}
	return append(env, fixed...)
}

type limitedGitOutput struct {
	bytes.Buffer
	overflow bool
}

func (out *limitedGitOutput) Write(p []byte) (int, error) {
	if len(p) > maxRepositoryGitOutput-out.Len() {
		out.overflow = true
		return 0, errRepositoryGitOutput
	}
	return out.Buffer.Write(p)
}

// validGitBranch follows Git's rules for a branch name of at most 255 bytes. A name that Git would
// read as an option or as HEAD is refused as well.
func validGitBranch(ctx context.Context, git, branch string) bool {
	if branch == "" || len(branch) > 255 || !utf8.ValidString(branch) || strings.HasPrefix(branch, "-") || branch == "HEAD" {
		return false
	}
	_, code, err := runRepositoryGit(ctx, git, "/", false, nil, "check-ref-format", "refs/heads/"+branch)
	return err == nil && code == 0
}

// gitCommit returns the commit that ref names in dir, or an empty string when the ref does not exist.
func gitCommit(ctx context.Context, git, dir, ref string, own bool) (string, error) {
	out, code, err := runRepositoryGit(ctx, git, dir, own, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	switch {
	case err != nil:
		return "", err
	case code == 1 && out == "":
		return "", nil
	case code != 0:
		return "", errFolderUnreadable
	}
	commit := strings.TrimSuffix(out, "\n")
	if !validGitObject(commit) {
		return "", errFolderUnreadable
	}
	return commit, nil
}

func validGitObject(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := strconv.ParseUint(id[:8], 16, 64)
	return err == nil && strings.Trim(id, "0123456789abcdef") == ""
}
