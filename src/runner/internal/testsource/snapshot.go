// Package testsource makes the source of a test run on the machine of an agent or of a main
// checkout, and sends it to the server. Stage 2, part 11, rules 15 to 23 of the design of the
// testing runner.
//
// A source is a compressed archive of one Git tree. Without a named commit, the tree holds every
// file that Git would see in the folder: the tracked files and the new files that are not ignored.
// It is built with a temporary index file, so the folder's own index and HEAD never change. With a
// named commit, the tree is that commit's tree.
package testsource

import (
	"bytes"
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
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	// MaxSourceBytes is the largest packed source, by rule 18.
	MaxSourceBytes = 256 << 20
	// DefinitionPath is the test definition of a repository, by rule 24.
	DefinitionPath = ".lgtm/tests.json"
	// DefinitionLimit is the largest test definition that a source carries, by rule 23.
	DefinitionLimit = 16 << 10
	// gitOutputLimit bounds the output of one Git command that the package reads whole.
	gitOutputLimit = 1 << 20
	// emptyTree is the tree identifier of an empty tree in a repository of SHA-1.
	emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
)

// The errors of a snapshot. Each is a sentence that the agent reads as the tool's error.
var (
	ErrNoGit         = errors.New("Git was not found on this machine, so no test source could be packed.")
	ErrNotRepository = errors.New("The folder is not a Git checkout, so no test source could be packed.")
	ErrCommitInvalid = errors.New("The argument commit must be 40 or 64 lowercase hexadecimal characters.")
	ErrCommitMissing = errors.New("The checkout does not hold the named commit, so no run was made.")
	ErrTooLarge      = errors.New("The test source is larger than 256 mebibytes, so no run was made.")
	ErrUnreadable    = errors.New("Git could not read the checkout, so no test source could be packed.")
)

// Options are the settings of a snapshot. Tests set MaxBytes.
type Options struct {
	// Git is the Git program. Empty finds git on the search path.
	Git string
	// TempDir holds the temporary index and the packed source. Empty is the system's folder.
	TempDir string
	// MaxBytes is the largest packed source. Zero is MaxSourceBytes.
	MaxBytes uint64
}

// Source is one packed source. Remove deletes its archive.
type Source struct {
	// BaseCommit is the recorded worktree base used to calculate the diff.
	BaseCommit string
	// TreeID is the identifier of the packed tree.
	TreeID string
	// Commit is HEAD, or the named commit. Empty for a checkout without a commit.
	Commit string
	// WithChanges says that the tree differs from the tree of Commit.
	WithChanges bool
	// Definition is the text of .lgtm/tests.json in the tree, when it is present, at most 16 KiB
	// and valid UTF-8.
	Definition *string
	// Markers are the marker words of the tree's root, sorted, by rule 35.
	Markers []string
	// Archive is the path of the packed source, a tar archive compressed with gzip.
	Archive string
	// Size is the archive's size in bytes, and SHA256 its digest.
	Size   uint64
	SHA256 []byte
	// ChangedPathsKnown says that ChangedPaths holds every path that changed between the base of
	// the folder and the tree, by rule 54. Without a base, or with more than 500 paths or 24 KiB
	// of paths, the changed paths are unknown.
	ChangedPathsKnown bool
	ChangedPaths      []string
	// DeletedPathIndices names Git deletions in the sorted ChangedPaths list.
	DeletedPathIndices []uint32
}

// Remove deletes the source's archive.
func (s *Source) Remove() {
	if s != nil && s.Archive != "" {
		_ = os.Remove(s.Archive)
		s.Archive = ""
	}
}

// Message returns the source in the shape of the link, with its changed paths when they are
// known (rule 54).
func (s *Source) Message() *linkv1.TestSource {
	message := &linkv1.TestSource{
		TreeId: s.TreeID, BaseCommit: s.BaseCommit, WithChanges: s.WithChanges, Definition: s.Definition,
		Markers: append([]string(nil), s.Markers...), ChangedPathsKnown: s.ChangedPathsKnown,
	}
	if s.ChangedPathsKnown {
		message.ChangedPaths = slices.Clone(s.ChangedPaths)
		message.DeletedPathIndices = slices.Clone(s.DeletedPathIndices)
	}
	if s.Commit != "" {
		message.Commit = &s.Commit
	}
	return message
}

// Snapshot packs the source of folder. Without commit, it packs every file that Git would see, by
// rule 16. With commit, it packs that commit's tree, by rule 17. The caller removes the source.
func Snapshot(ctx context.Context, folder, commit string, opts Options) (*Source, error) {
	git, err := opts.git()
	if err != nil {
		return nil, err
	}
	if commit != "" && !validObject(commit) {
		return nil, ErrCommitInvalid
	}
	if !isCheckout(ctx, git, folder) {
		return nil, ErrNotRepository
	}
	source := &Source{}
	if commit != "" {
		if source.TreeID, err = TreeOf(ctx, folder, commit, opts); err != nil {
			return nil, err
		}
		source.Commit = commit
	} else if err := snapshotWorkTree(ctx, git, folder, opts.TempDir, source); err != nil {
		return nil, err
	}
	if source.Definition, err = ReadDefinition(ctx, git, folder, source.TreeID); err != nil {
		return nil, err
	}
	if source.Markers, err = readMarkers(ctx, git, folder, source.TreeID); err != nil {
		return nil, err
	}
	if err := pack(ctx, git, folder, opts, source); err != nil {
		return nil, err
	}
	source.BaseCommit = RecordedBase(ctx, folder, Options{Git: git})
	if source.ChangedPaths, source.DeletedPathIndices, source.ChangedPathsKnown, err = changedSinceBase(ctx, git, folder, source.BaseCommit, source.TreeID); err != nil {
		source.Remove()
		return nil, err
	}
	return source, nil
}

// TreeOf returns the tree of a commit that folder holds. finish_task names it to the server, by
// rule 57.
func TreeOf(ctx context.Context, folder, commit string, opts Options) (string, error) {
	git, err := opts.git()
	if err != nil {
		return "", err
	}
	if !validObject(commit) {
		return "", ErrCommitInvalid
	}
	held, err := resolve(ctx, git, folder, nil, commit+"^{commit}")
	switch {
	case err != nil:
		return "", err
	case held == "":
		return "", ErrCommitMissing
	}
	tree, err := resolve(ctx, git, folder, nil, commit+"^{tree}")
	if err != nil || tree == "" {
		return "", ErrUnreadable
	}
	return tree, nil
}

// ErrBranchMissing says that a checkout has no branch of the given name.
var ErrBranchMissing = errors.New("The checkout has no such branch, so no test source could be packed.")

// BranchCommit returns the commit at the head of a local branch of folder, for PackTestSource
// (rule 22).
func BranchCommit(ctx context.Context, folder, branch string, opts Options) (string, error) {
	git, err := opts.git()
	if err != nil {
		return "", err
	}
	if branch == "" || len(branch) > 255 || strings.HasPrefix(branch, "-") || branch == "HEAD" || !utf8.ValidString(branch) {
		return "", ErrBranchMissing
	}
	if _, err := runGit(ctx, git, folder, nil, nil, "check-ref-format", "refs/heads/"+branch); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", ErrBranchMissing
	}
	commit, err := resolve(ctx, git, folder, nil, "refs/heads/"+branch+"^{commit}")
	switch {
	case err != nil:
		return "", err
	case commit == "":
		return "", ErrBranchMissing
	}
	return commit, nil
}

// The limits of the changed paths of a source, by rule 54.
const (
	ChangedPathsMax   = 500
	ChangedPathsBytes = 24 << 10
	changedPathMax    = 4096
	// baseFile names the base of a worktree in the worktree's own Git folder, which neither the
	// agent's files nor its index show.
	baseFile = "lgtm-test-base"
)

// RecordBase records the commit from which a worktree starts, so that a later snapshot of the
// worktree names the paths that changed since then (rule 54). It writes into the worktree's own
// Git folder, so the files and the index of the worktree do not change.
func RecordBase(ctx context.Context, folder, commit string, opts Options) error {
	git, err := opts.git()
	if err != nil {
		return err
	}
	if !validObject(commit) {
		return ErrCommitInvalid
	}
	dir, err := gitDir(ctx, git, folder)
	if err != nil {
		return err
	}
	scratch, err := os.CreateTemp(dir, baseFile+"-*")
	if err != nil {
		return ErrUnreadable
	}
	defer os.Remove(scratch.Name())
	_, err = scratch.WriteString(commit + "\n")
	if err = errors.Join(err, scratch.Close()); err != nil {
		return ErrUnreadable
	}
	if err := os.Rename(scratch.Name(), filepath.Join(dir, baseFile)); err != nil {
		return ErrUnreadable
	}
	return nil
}

// gitDir returns the Git folder of the work tree at folder: its own folder for a worktree.
func gitDir(ctx context.Context, git, folder string) (string, error) {
	out, err := runGit(ctx, git, folder, nil, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(out)
	if !filepath.IsAbs(dir) {
		return "", ErrUnreadable
	}
	return dir, nil
}

// RecordedBase reads the runner's worktree marker. A missing or stale
// marker provides no evidence for a comparison.
func RecordedBase(ctx context.Context, folder string, opts Options) string {
	git, err := opts.git()
	if err != nil || folder == "" {
		return ""
	}
	dir, err := gitDir(ctx, git, folder)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, baseFile))
	base := strings.TrimSpace(string(data))
	if err != nil || !validObject(base) {
		return ""
	}
	if held, err := resolve(ctx, git, folder, nil, base+"^{commit}"); err != nil || held != base {
		return ""
	}
	return base
}

// MergeBase pins a project comparison to the fork of the tested head and
// its local target. Never fall back to the attached folder's own marker.
func MergeBase(ctx context.Context, folder, head, target string, opts Options) string {
	git, err := opts.git()
	if err != nil || !validObject(head) {
		return ""
	}
	tip, err := BranchCommit(ctx, folder, target, opts)
	if err != nil {
		return ""
	}
	out, err := runGit(ctx, git, folder, nil, nil, "merge-base", "--all", head, tip)
	base := strings.TrimSpace(out)
	if err != nil || !validObject(base) {
		return ""
	}
	return base
}

// changedSinceBase returns all changed paths and the positions of deletions.
func changedSinceBase(ctx context.Context, git, folder, base, tree string) ([]string, []uint32, bool, error) {
	if base == "" {
		return nil, nil, false, ctx.Err()
	}
	out, err := runGit(ctx, git, folder, nil, nil, "diff-tree", "-r", "-z", "--no-renames", "--name-status", base, tree)
	if err != nil {
		return nil, nil, false, ctx.Err()
	}
	var paths []string
	deleted := make(map[string]bool)
	total := 0
	for out != "" {
		status, rest, ok := strings.Cut(out, "\x00")
		if !ok {
			return nil, nil, false, nil
		}
		path, rest, ok := strings.Cut(rest, "\x00")
		if !ok || path == "" {
			return nil, nil, false, nil
		}
		out = rest
		if status == "D" {
			deleted[path] = true
		}
		total += len(path)
		if len(paths) == ChangedPathsMax || total > ChangedPathsBytes || !validPath(path) {
			return nil, nil, false, nil
		}
		paths = append(paths, path)
	}
	// Git archive can omit changed files with export-ignore. Only a D in
	// the tree diff establishes deletion. Resolve indices after sorting.
	slices.Sort(paths)
	var indices []uint32
	for i, path := range paths {
		if deleted[path] {
			indices = append(indices, uint32(i))
		}
	}
	return paths, indices, true, nil
}

// validPath says whether a changed path can travel as text: valid UTF-8 of at most 4 KiB without
// control characters.
func validPath(path string) bool {
	if len(path) > changedPathMax || !utf8.ValidString(path) {
		return false
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// snapshotWorkTree writes the tree of every file that Git would see into the folder's objects,
// through a temporary index: read-tree of HEAD, add -A, and write-tree.
func snapshotWorkTree(ctx context.Context, git, folder, tempDir string, source *Source) error {
	head, err := resolve(ctx, git, folder, nil, "HEAD^{commit}")
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp(tempDir, "test-index-")
	if err != nil {
		return ErrUnreadable
	}
	defer os.RemoveAll(scratch)
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(scratch, "index")}
	read := []string{"read-tree", "--empty"}
	headTree := emptyTree
	if head != "" {
		read = []string{"read-tree", head}
		if headTree, err = resolve(ctx, git, folder, nil, head+"^{tree}"); err != nil || headTree == "" {
			return ErrUnreadable
		}
	}
	if _, err := runGit(ctx, git, folder, index, nil, read...); err != nil {
		return err
	}
	if _, err := runGit(ctx, git, folder, index, nil, "add", "--all", "--", ":/"); err != nil {
		return err
	}
	out, err := runGit(ctx, git, folder, index, nil, "write-tree")
	if err != nil {
		return err
	}
	tree := strings.TrimSpace(out)
	if !validObject(tree) {
		return ErrUnreadable
	}
	source.TreeID, source.Commit = tree, head
	source.WithChanges = tree != headTree
	return nil
}

// pack writes git archive of the tree into a file of TempDir, with its size and SHA-256. A source
// over its limit is an error, and its file is removed.
func pack(ctx context.Context, git, folder string, opts Options, source *Source) error {
	limit := opts.MaxBytes
	if limit == 0 {
		limit = MaxSourceBytes
	}
	file, err := os.CreateTemp(opts.TempDir, "test-source-*.tar.gz")
	if err != nil {
		return ErrUnreadable
	}
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = os.Remove(file.Name())
		}
	}()
	digest := sha256.New()
	out := &limitedWriter{writer: io.MultiWriter(file, digest), limit: limit}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitCommand(ctx, git, folder, nil, "archive", "--format=tar.gz", source.TreeID)
	cmd.Stdout = out
	err = executeGit(cmd)
	switch {
	case out.over:
		return ErrTooLarge
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return ErrUnreadable
	}
	if err := file.Sync(); err != nil {
		return ErrUnreadable
	}
	source.Archive, source.Size, source.SHA256 = file.Name(), out.written, digest.Sum(nil)
	keep = true
	return nil
}

// ReadDefinition returns a regular UTF-8 test file of at most 16 KiB from the specified Git tree.
func ReadDefinition(ctx context.Context, git, folder, tree string) (*string, error) {
	data, found, err := readBlob(ctx, git, folder, tree, DefinitionPath, DefinitionLimit)
	if err != nil || !found || !utf8.Valid(data) {
		return nil, err
	}
	text := string(data)
	return &text, nil
}

// readBlob reads one file of a tree up to limit bytes. A file that is not a regular file, or that
// is larger than limit, is reported as not found.
func readBlob(ctx context.Context, git, folder, tree, path string, limit int) ([]byte, bool, error) {
	out, err := runGit(ctx, git, folder, nil, nil, "ls-tree", "-z", "-l", "--full-tree", tree, "--", path)
	if err != nil {
		return nil, false, err
	}
	entry := strings.TrimSuffix(out, "\x00")
	meta, name, cut := strings.Cut(entry, "\t")
	fields := strings.Fields(meta)
	if !cut || name != path || len(fields) != 4 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
		return nil, false, nil
	}
	size, err := strconv.Atoi(fields[3])
	if err != nil || size > limit || !validObject(fields[2]) {
		return nil, false, nil
	}
	data, err := runGit(ctx, git, folder, nil, nil, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, false, err
	}
	return []byte(data), true, nil
}

// isCheckout says whether folder is the top of a Git work tree.
func isCheckout(ctx context.Context, git, folder string) bool {
	if !filepath.IsAbs(folder) {
		return false
	}
	out, err := runGit(ctx, git, folder, nil, nil, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	return err == nil && out == "true\n\n"
}

// resolve returns the object that name resolves to in folder, or an empty string when it does
// not exist.
func resolve(ctx context.Context, git, folder string, env []string, name string) (string, error) {
	cmd := gitCommand(ctx, git, folder, env, "rev-parse", "--verify", "--quiet", "--end-of-options", name)
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{writer: &out, limit: gitOutputLimit}
	err := executeGit(cmd)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.As(err, &exit) && exit.ExitCode() == 1 && out.Len() == 0:
		return "", nil
	case err != nil:
		return "", ErrUnreadable
	}
	object := strings.TrimSpace(out.String())
	if !validObject(object) {
		return "", ErrUnreadable
	}
	return object, nil
}

// runGit runs one Git command and returns its standard output, at most 1 MiB. A failure of Git is
// ErrUnreadable.
func runGit(ctx context.Context, git, folder string, env []string, stdin io.Reader, args ...string) (string, error) {
	cmd := gitCommand(ctx, git, folder, env, args...)
	cmd.Stdin = stdin
	var out bytes.Buffer
	limited := &limitedWriter{writer: &out, limit: gitOutputLimit}
	cmd.Stdout = limited
	err := executeGit(cmd)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil || limited.over:
		return "", ErrUnreadable
	}
	return out.String(), nil
}

// gitCommand makes one Git command in folder. The folder's hooks, its file system monitor, a split
// index and the automatic collection of garbage are off, Git asks no question, and its standard
// error is dropped. The user's own Git settings stay in use, so that the ignore rules are the ones
// that the agent's Git sees. No variable of Git from the runner's environment reaches it, except
// those that env names.
func gitCommand(ctx context.Context, git, folder string, env []string, args ...string) *exec.Cmd {
	prefix := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
		"-c", "core.splitIndex=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}
	cmd := exec.CommandContext(ctx, git, append(prefix, args...)...)
	cmd.Dir = folder
	cmd.Env = gitEnvironment(env)
	cmd.WaitDelay = time.Second
	return cmd
}

func executeGit(cmd *exec.Cmd) error {
	release, err := startGit(cmd)
	if err != nil {
		return err
	}
	defer release()
	return cmd.Wait()
}

// gitEnvironment returns the runner's environment without any variable of Git or of an askpass
// program, with fixed settings and extra.
func gitEnvironment(extra []string) []string {
	env := make([]string, 0, 40)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		switch {
		case strings.HasPrefix(name, "GIT_"), name == "SSH_ASKPASS", name == "SSH_ASKPASS_REQUIRE",
			name == "LC_ALL", name == "DISPLAY", name == "WAYLAND_DISPLAY":
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	return append(env, extra...)
}

func (o Options) git() (string, error) {
	if o.Git != "" {
		return o.Git, nil
	}
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		return "", ErrNoGit
	}
	return path, nil
}

// validObject says whether id is an object identifier: 40 or 64 lowercase hexadecimal characters.
func validObject(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// limitedWriter passes at most limit bytes and then fails every write.
type limitedWriter struct {
	writer  io.Writer
	limit   uint64
	written uint64
	over    bool
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.over || uint64(len(p)) > w.limit-w.written {
		w.over = true
		return 0, ErrTooLarge
	}
	n, err := w.writer.Write(p)
	w.written += uint64(n)
	return n, err
}

// UnreportedChanges returns the paths of a worker who reported neither a
// commit nor files at completion. Only managed checkouts have a recorded base.
// Include untracked work and staged deletions. The server still requires a
// commit and a real held run before accepting changes when tests are enabled.
func UnreportedChanges(ctx context.Context, folder string, opts Options) ([]string, error) {
	git, err := opts.git()
	if err != nil {
		return nil, err
	}
	dir, err := gitDir(ctx, git, folder)
	if err != nil {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, baseFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	base := strings.TrimSpace(string(data))
	if err != nil || !validObject(base) {
		return nil, ErrUnreadable
	}
	committed, err := runGit(ctx, git, folder, nil, nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", base, "HEAD")
	if err != nil {
		return nil, err
	}
	// Compare HEAD to the base separately. A local edit that happens to
	// restore the base must not hide a committed change, or vice versa.
	status, err := runGit(ctx, git, folder, []string{"GIT_OPTIONAL_LOCKS=0"}, nil,
		"status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	paths := strings.Split(committed, "\x00")
	for row := range strings.SplitSeq(status, "\x00") {
		if row == "" {
			continue
		}
		if len(row) < 4 || row[2] != ' ' {
			return nil, ErrUnreadable
		}
		paths = append(paths, row[3:])
	}
	slices.Sort(paths)
	var files []string
	total := 0
	for _, name := range slices.Compact(paths) {
		if name == "" {
			continue
		}
		// Fit the finish request. Even one observed path removes the
		// no-change exemption. The held run independently covers the diff.
		if !validPath(name) || len(name) > 1024 || strings.TrimSpace(name) == "" {
			return nil, ErrUnreadable
		}
		if len(files) == 256 || total+len(name) > 8192 {
			break
		}
		files = append(files, name)
		total += len(name)
	}
	return files, nil
}
