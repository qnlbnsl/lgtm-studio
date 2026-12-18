// Package labels keeps the labels of files of each repository on the client: "Personal" hides a
// path from agents, and "Scratch" keeps a path out of Git and ages it out. It is sprint J of part 9
// of stage 2, in docs/specs/2026-12-02-rest-of-the-website-design.md, "Labels on files".
//
// The server sends every label of a repository in the command FileLabels, with a revision. The
// client keeps the newest revision of each repository in its state folder, writes the scratch paths
// into info/exclude of the repository's common Git folder (exclude.go), hides the personal paths in
// the sandbox of each start (sandbox.NewPlan reads Personal), copies a personal file into an agent's
// folder of attached files after the owner allowed it (CopyPersonal), and archives and deletes
// scratch files once an hour (archive.go).
package labels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	// folderName is the folder of the state folder that holds one record per repository.
	folderName = "labels"
	// maxPaths and maxPathBytes are the limits of the command FileLabels and of a path inside a
	// checkout.
	maxPaths     = 2000
	maxPathBytes = 4096
	// maxFolderID bounds the identifier of a folder, which names a file of the state folder.
	maxFolderID = 64
	// gitLimit bounds one run of Git.
	gitLimit = 10 * time.Second
	// personalCopyLimit is the largest personal file that the client copies, as the largest file
	// that the owner attaches to a message (part 8).
	personalCopyLimit = 100 << 20
)

// The words of the labels in a record.
const (
	wordPersonal = "personal"
	wordScratch  = "scratch"
)

// ErrNoCheckout says that the client stored the labels of a repository but knows no main checkout of
// it, so it could not write info/exclude. It happens only for a command without checkout_path.
var ErrNoCheckout = errors.New("labels: the machine knows no main checkout of the repository")

// errInvalid refuses a command whose shape breaks a rule of the contract.
var errInvalid = errors.New("labels: the labels break a rule of the contract")

// Entry is one labelled path of a record.
type Entry struct {
	// Path is relative to the repository's root.
	Path string `json:"path"`
	// Label is "personal" or "scratch".
	Label string `json:"label"`
}

// Record is the newest revision of the labels of one repository.
type Record struct {
	// FolderID is the folder of the repository's main checkout on the server.
	FolderID string `json:"folder_id"`
	Revision uint64 `json:"revision"`
	// Checkout is the resolved path of the main checkout, when the client knows it.
	Checkout string `json:"checkout,omitempty"`
	// GitFolder is the resolved common Git folder of the main checkout, when the client knows it.
	GitFolder string `json:"git_folder,omitempty"`
	// Roots are the root commits of the repository that the main checkout held when its labels
	// arrived, or when the first sweep found them. The sweep touches the checkout only while the
	// rule of identity accepts it for these roots (review of issue 2033).
	Roots []string `json:"roots,omitempty"`
	Paths []Entry  `json:"paths"`
}

// paths returns the paths of one label, sorted.
func (r Record) paths(label string) []string {
	var out []string
	for _, entry := range r.Paths {
		if entry.Label == label {
			out = append(out, entry.Path)
		}
	}
	slices.Sort(out)
	return out
}

// Store keeps the records of a client's state folder. One Store serves the process.
type Store struct {
	state string
	// Git is the Git program. Empty finds git on the search path.
	Git string
	// mu orders the changes of the records, the sweep and the restores.
	mu sync.Mutex
}

// Open returns the store of a state folder. Nothing is created until the first command.
func Open(stateDir string) *Store { return &Store{state: filepath.Clean(stateDir)} }

// recordFolder returns the folder of the records.
func recordFolder(state string) string { return filepath.Join(state, folderName) }

func recordPath(state, folderID string) string {
	return filepath.Join(recordFolder(state), folderID+".json")
}

// ApplyCommand applies the command FileLabels at the folder's path that the command names
// (checkout_path), because the client knows no folder identifiers. The folder must be the attached
// folder that the command's target names, or nothing is kept or written (issue 1718).
//
// The roots that the accepted folder holds bind the record to its repository (review of issue
// 2033). The scratch sweep and the archive touch only a checkout whose roots share one of them.
func (s *Store) ApplyCommand(ctx context.Context, cmd *linkv1.FileLabels) error {
	// info/exclude is written only into the attached folder that the command names (issue 1718).
	held, _, err := folders.OpenAttached(ctx, cmd.GetCheckoutPath(), folders.OnlyAttached(cmd.GetFolderTarget()))
	if held == nil {
		return err
	}
	roots := slices.Clone(held.Roots)
	_ = held.Dir.Close()
	return s.apply(ctx, cmd.GetCheckoutPath(), roots, cmd)
}

// rebinds says whether an accepted observation of roots may become the record's binding. A saved
// binding is never replaced by a history that shares no root with it, also when the same revision
// is sent again after a reconnect with an empty target: that observation is refused. A record
// without roots is bound by the label's own application, a revision that the store did not hold,
// or by an observation that matches roots the server knows (review of the scratch sweep, issue
// 2033). An observation without roots binds nothing and keeps the saved binding.
func rebinds(saved, observed, serverRoots []string, ownApplication bool) (bool, error) {
	switch {
	case len(observed) == 0:
		return false, nil
	case len(saved) > 0:
		for _, root := range observed {
			if slices.Contains(saved, root) {
				return true, nil
			}
		}
		return false, folders.ErrOtherRepository
	}
	return ownApplication || len(serverRoots) > 0, nil
}

// apply keeps the labels of cmd for the main checkout at checkout, and writes the scratch paths into
// info/exclude of the repository. An older revision than the stored one keeps its paths. Done means
// that the revision is stored and info/exclude is written.
//
// The record's roots are the roots observed in the accepted folder, written under the store's lock
// under the rule of rebinds. A refused observation changes nothing: the record, info/exclude and the
// archive stay as they are, and the sweep moves and deletes nothing until an accepted observation
// binds the record.
func (s *Store) apply(ctx context.Context, checkout string, roots []string, cmd *linkv1.FileLabels) error {
	entries, err := validCommand(cmd)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, found, err := readRecord(s.state, cmd.GetFolderId())
	if err != nil {
		return err
	}
	record := Record{FolderID: cmd.GetFolderId(), Revision: cmd.GetRevision(), Paths: entries}
	if found && stored.Revision > cmd.GetRevision() {
		// The newest revision stays. Its info/exclude was written when it arrived.
		record = stored
	}
	if found {
		record.Checkout, record.GitFolder, record.Roots = stored.Checkout, stored.GitFolder, stored.Roots
	}
	resolved, git, err := s.mainCheckout(ctx, checkout)
	if err != nil {
		return err
	}
	own := !found || cmd.GetRevision() > stored.Revision
	bind, err := rebinds(record.Roots, roots, cmd.GetFolderTarget().GetRootCommits(), own)
	if err != nil {
		return err
	}
	if bind {
		record.Roots = slices.Clone(roots)
	}
	record.Checkout, record.GitFolder = resolved, git
	if record.GitFolder != "" {
		if err := WriteExclude(record.GitFolder, record.paths(wordScratch)); err != nil {
			return err
		}
	}
	if err := writeRecord(s.state, record); err != nil {
		return err
	}
	if record.GitFolder == "" {
		return ErrNoCheckout
	}
	return nil
}

// Record returns the stored record of a folder.
func (s *Store) Record(folderID string) (Record, bool, error) {
	if !validFolderID(folderID) {
		return Record{}, false, errInvalid
	}
	return readRecord(s.state, folderID)
}

// records reads every record of the state folder. A record that cannot be read is skipped.
func records(state string) []Record {
	entries, err := os.ReadDir(recordFolder(state))
	if err != nil {
		return nil
	}
	var out []Record
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !entry.Type().IsRegular() || !validFolderID(id) {
			continue
		}
		if record, found, err := readRecord(state, id); err == nil && found {
			out = append(out, record)
		}
	}
	return out
}

// Personal returns the paths labelled "Personal" of the repository whose common Git folder is
// gitFolder, whose main checkout is agentFolder, or whose main checkout records agentFolder as one of
// its worktrees. The paths are relative to the repository's root and sorted. The sandbox's plan hides
// each of them in the agent's folder.
//
// The last match does not trust the agent's folder: an agent can rewrite the .git file of its
// worktree, and the client then trusts no Git folder of it, but the main checkout's record of the
// worktree lies outside the agent's reach.
func Personal(stateDir, gitFolder, agentFolder string) []string {
	git, agent := resolved(gitFolder), resolved(agentFolder)
	for _, record := range records(filepath.Clean(stateDir)) {
		if (git != "" && record.GitFolder == git) || (agent != "" && record.Checkout == agent) ||
			recordsWorktree(record.GitFolder, agent) {
			return record.paths(wordPersonal)
		}
	}
	return nil
}

// recordsWorktree reports whether the common Git folder gitFolder records the worktree at agent: a
// file worktrees/<name>/gitdir that names agent's .git.
func recordsWorktree(gitFolder, agent string) bool {
	if gitFolder == "" || agent == "" {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(gitFolder, "worktrees"))
	if err != nil {
		return false
	}
	want := filepath.Join(agent, ".git")
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(gitFolder, "worktrees", entry.Name(), "gitdir"))
		if err != nil {
			continue
		}
		named := strings.TrimSpace(string(data))
		if named == want || resolved(named) == want {
			return true
		}
	}
	return false
}

// mainCheckout resolves a main checkout and its common Git folder. A path that is not the top of a
// Git working tree is refused.
func (s *Store) mainCheckout(ctx context.Context, checkout string) (string, string, error) {
	path := resolved(checkout)
	if path == "" {
		return "", "", errInvalid
	}
	top, err := s.git(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel")
	if err != nil || resolved(top) != path {
		return "", "", errors.New("labels: the main checkout is not the top of a Git working tree")
	}
	git, err := s.commonGitFolder(ctx, path)
	if err != nil {
		return "", "", err
	}
	return path, git, nil
}

// commonGitFolder returns the resolved common Git folder of a checkout.
func (s *Store) commonGitFolder(ctx context.Context, path string) (string, error) {
	out, err := s.git(ctx, path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	git := resolved(out)
	if git == "" {
		return "", errors.New("labels: no common Git folder")
	}
	return git, nil
}

// git runs Git in dir without the Git variables of the client's environment and returns its first
// line of output.
func (s *Store) git(ctx context.Context, dir string, args ...string) (string, error) {
	program := s.Git
	if program == "" {
		program = "git"
	}
	ctx, cancel := context.WithTimeout(ctx, gitLimit)
	defer cancel()
	out, err := execGit(ctx, program, dir, args...).Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), nil
}

// execGit returns a run of Git in dir, without the Git variables of the client's environment and
// without a file system monitor.
func execGit(ctx context.Context, program, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = gitEnvironment()
	return cmd
}

// gitEnvironment is the client's environment without the variables that point Git elsewhere.
func gitEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "GIT_") || runtime.GOOS == "windows" && len(entry) >= 4 && strings.EqualFold(entry[:4], "GIT_")
	})
}

// validCommand checks a command's shape and returns its entries sorted by path: a folder, at most
// 2,000 paths, each valid, with a label, and no path twice.
func validCommand(cmd *linkv1.FileLabels) ([]Entry, error) {
	if cmd == nil || !validFolderID(cmd.GetFolderId()) || len(cmd.GetPaths()) > maxPaths {
		return nil, errInvalid
	}
	entries := make([]Entry, 0, len(cmd.GetPaths()))
	seen := make(map[string]bool, len(cmd.GetPaths()))
	for _, labelled := range cmd.GetPaths() {
		path := labelled.GetPath()
		if ValidPath(path) != nil || seen[path] {
			return nil, errInvalid
		}
		seen[path] = true
		switch labelled.GetLabel() {
		case linkv1.FileLabel_FILE_LABEL_PERSONAL:
			entries = append(entries, Entry{Path: path, Label: wordPersonal})
		case linkv1.FileLabel_FILE_LABEL_SCRATCH:
			entries = append(entries, Entry{Path: path, Label: wordScratch})
		default:
			return nil, errInvalid
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return entries, nil
}

// ValidPath checks a path relative to a repository's root by the rules of "A checkout and its
// paths": `/` between elements, at most 4,096 bytes, no empty, `.` or `..` element, no element
// `.git` in any spelling, and no zero byte. A label also holds no line break, which info/exclude
// cannot express.
func ValidPath(path string) error {
	if path == "" || len(path) > maxPathBytes || strings.ContainsAny(path, "\x00\n\r") || strings.HasPrefix(path, "/") {
		return outside()
	}
	for element := range strings.SplitSeq(path, "/") {
		if !validComponent(element) || element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return outside()
		}
	}
	return nil
}

// validFolderID accepts an identifier of lowercase letters, digits and dashes, which names a file.
func validFolderID(id string) bool {
	if id == "" || len(id) > maxFolderID || id[0] == '-' {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func readRecord(state, folderID string) (Record, bool, error) {
	data, err := os.ReadFile(recordPath(state, folderID))
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil || record.FolderID != folderID {
		return Record{}, false, errors.New("labels: a damaged record")
	}
	return record, true, nil
}

// writeRecord replaces a record at once: a temporary file of the folder, flushed and renamed.
func writeRecord(state string, record Record) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := privateFolder(recordFolder(state)); err != nil {
		return err
	}
	return replaceFile(recordPath(state, record.FolderID), data, 0o600)
}

// privateFolder makes a folder with the mode 0700, with its parents, when it is missing.
func privateFolder(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return os.Chmod(path, 0o700)
}

// replaceFile writes data into a temporary file beside path, flushes it, and renames it over path.
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, werr := temp.Write(data)
	if werr == nil {
		werr = temp.Sync()
	}
	if cerr := temp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, mode)
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}

// resolved returns a clean absolute path with its links resolved, the path itself when it does not
// exist, or "" for a path that is not absolute.
func resolved(path string) string {
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// CopyPersonal copies the file at path of the checkout into dir, the agent's folder of attached files
// (part 8), after the owner allowed the request "Personal file". The copy lies in a folder of its own
// named by the tool call, keeps the file's name, and is readable only by the owner's user. A path that
// leaves the checkout, a link that leads out of it, a folder and a file of more than 100 MiB are
// refused.
func CopyPersonal(dir, checkout, path, callID string) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !validFolderID(callID) {
		return "", errInvalid
	}
	if err := ValidPath(path); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(checkout)
	if err != nil {
		return "", notFound()
	}
	defer root.Close()
	// An approved Personal file must not redirect the copy into a protected file.
	var named os.FileInfo
	var prefix string
	for part := range strings.SplitSeq(path, "/") {
		if PrivateEnvironmentName(part) {
			return "", outside()
		}
		prefix = filepath.Join(prefix, part)
		named, err = root.Lstat(prefix)
		if err != nil {
			return "", notFound()
		}
		if named.Mode()&os.ModeSymlink != 0 {
			return "", outside()
		}
	}
	if named == nil || !SingleFile(named) {
		return "", notFound()
	}
	source, err := root.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", notFound()
		}
		return "", outside()
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !SingleFile(info) || !os.SameFile(named, info) {
		return "", notFound()
	}
	if info.Size() > personalCopyLimit {
		return "", refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The file is larger than 100 MiB.")
	}
	folder := filepath.Join(dir, "personal", callID)
	if err := privateFolder(dir); err != nil {
		return "", err
	}
	if err := privateFolder(folder); err != nil {
		return "", err
	}
	target := filepath.Join(folder, filepath.Base(path))
	temp, err := os.CreateTemp(folder, ".copy-*")
	if err != nil {
		return "", err
	}
	name := temp.Name()
	_, werr := io.Copy(temp, io.LimitReader(source, personalCopyLimit+1))
	if werr == nil {
		werr = temp.Sync()
	}
	if cerr := temp.Close(); werr == nil {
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
		return "", werr
	}
	return target, nil
}

// Error is a refusal of a machine call with its kind and fixed sentence.
type Error struct {
	Kind   linkv1.CallErrorKind
	Detail string
}

func (e *Error) Error() string { return e.Detail }

// CallError returns the contract's form of the refusal.
func (e *Error) CallError() *linkv1.CallError {
	return &linkv1.CallError{Kind: e.Kind, Detail: e.Detail}
}

func refuse(kind linkv1.CallErrorKind, detail string) *Error {
	return &Error{Kind: kind, Detail: detail}
}

func notFound() *Error {
	return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The path does not exist.")
}

// folderChanged refuses a checkout that does not hold the folder's repository, with the sentence of
// the rule of identity.
func folderChanged(err error) *Error {
	return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED, err.Error())
}

// isKind says whether err is a refusal of the kind.
func isKind(err error, kind linkv1.CallErrorKind) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Kind == kind
}

func outside() *Error {
	return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, "The path is not valid.")
}
