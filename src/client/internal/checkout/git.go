package checkout

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/signing"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Limits of Git, from the rules of "Git".
const (
	maxChanges      = 2000
	maxPatchBytes   = 2 << 20
	maxContext      = 20
	maxLogPage      = 30
	maxSubjectBytes = 512
	maxAuthorBytes  = 256
	maxRefs         = 8
	maxBodyBytes    = 4096
	maxCommitFiles  = 300
	maxNamedPaths   = 500
	maxOnlyPaths    = 100
	maxMessageBytes = 4096
	maxConflicted   = 500
	// messageLimit is the link's limit of one message. A reply keeps room for its frame.
	messageLimit = 65536 - 1024
)

// gitEnvironment is the environment of every Git command: the client's own without Git's variables,
// so that no setting of the process points Git at another repository, and without prompts.
func gitEnvironment() []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_MERGE_AUTOEDIT=no", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
}

// gitSafety turns off every program that a repository's settings could start for a command of the
// owner: hooks, the file system monitor and external diff drivers.
var gitSafety = []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}

// findGit finds Git on the search path. Tests replace it.
var findGit = func() string {
	path, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	return path
}

// gitTimeout bounds one Git command of a call.
const gitTimeout = 50 * time.Second

// gitOutput runs Git in dir and returns its standard output. A non-zero exit is an error.
func gitOutput(ctx context.Context, git, dir string, stdin []byte, args ...string) ([]byte, error) {
	out, code, err := gitRun(ctx, git, dir, stdin, -1, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return out, &exitError{code: code}
	}
	return out, nil
}

type exitError struct{ code int }

func (e *exitError) Error() string { return "checkout: git exited with " + strconv.Itoa(e.code) }

// gitRun runs Git and returns its output, cut after limit bytes when limit is not negative, and its
// exit code.
func gitRun(ctx context.Context, git, dir string, stdin []byte, limit int, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, append(append([]string{}, gitSafety...), args...)...)
	cmd.Dir, cmd.Env = dir, gitEnvironment()
	cmd.Stderr = io.Discard
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, err
	}
	var reader io.Reader = stdout
	if limit >= 0 {
		reader = io.LimitReader(stdout, int64(limit)+1)
	}
	out, readErr := io.ReadAll(reader)
	if limit >= 0 && len(out) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return out, 0, nil
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, 0, readErr
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return out, exit.ExitCode(), nil
	}
	if waitErr != nil {
		return nil, 0, waitErr
	}
	return out, 0, nil
}

func (c *Checkout) gitRead(ctx context.Context, args ...string) ([]byte, error) {
	return gitOutput(ctx, c.git, c.Path, nil, args...)
}

// validObjectName accepts a full hexadecimal object name of SHA-1 or SHA-256.
func validObjectName(name string) bool {
	if len(name) != 40 && len(name) != 64 {
		return false
	}
	for _, r := range name {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// resolveCommit resolves a ref or a commit name to the full name of a commit. A name that starts
// with "-" is never read as an option.
func (c *Checkout) resolveCommit(ctx context.Context, ref string) (string, bool) {
	if ref == "" || len(ref) > 1024 || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\n") {
		return "", false
	}
	out, err := c.gitRead(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(out))
	return name, validObjectName(name)
}

func parseUint(text string) uint64 {
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func fitsMessage(message proto.Message) bool { return proto.Size(message) <= messageLimit }

// statusEntry is one record of `git status --porcelain=v2 -z`.
type statusEntry struct {
	kind     byte
	xy       string
	path     string
	original string
}

// mark returns the Git mark of the entry for a listing.
func (e statusEntry) mark() linkv1.GitMark {
	switch e.kind {
	case '?':
		return linkv1.GitMark_GIT_MARK_UNTRACKED
	case '!':
		return linkv1.GitMark_GIT_MARK_IGNORED
	case 'u':
		return linkv1.GitMark_GIT_MARK_CONFLICTED
	case '2':
		return linkv1.GitMark_GIT_MARK_RENAMED
	}
	switch {
	case len(e.xy) == 2 && e.xy[0] == 'A':
		return linkv1.GitMark_GIT_MARK_ADDED
	case strings.Contains(e.xy, "D"):
		return linkv1.GitMark_GIT_MARK_DELETED
	default:
		return linkv1.GitMark_GIT_MARK_MODIFIED
	}
}

type statusReport struct {
	head, oid, upstream string
	ahead, behind       int64
	hasAB               bool
	entries             []statusEntry
}

// parseStatus reads the output of `git status --porcelain=v2 -z --branch`.
func parseStatus(out []byte) statusReport {
	var report statusReport
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		line := string(fields[i])
		if line == "" {
			continue
		}
		if header, ok := strings.CutPrefix(line, "# "); ok {
			key, value, _ := strings.Cut(header, " ")
			switch key {
			case "branch.oid":
				report.oid = value
			case "branch.head":
				report.head = value
			case "branch.upstream":
				report.upstream = value
			case "branch.ab":
				var a, b int64
				for part := range strings.FieldsSeq(value) {
					n, _ := strconv.ParseInt(part[1:], 10, 64)
					if part[0] == '+' {
						a = n
					} else {
						b = n
					}
				}
				report.ahead, report.behind, report.hasAB = a, b, true
			}
			continue
		}
		entry := statusEntry{kind: line[0]}
		switch line[0] {
		case '1':
			parts := strings.SplitN(line, " ", 9)
			if len(parts) == 9 {
				entry.xy, entry.path = parts[1], parts[8]
			}
		case '2':
			parts := strings.SplitN(line, " ", 10)
			if len(parts) == 10 {
				entry.xy, entry.path = parts[1], parts[9]
			}
			if i+1 < len(fields) {
				i++
				entry.original = string(fields[i])
			}
		case 'u':
			parts := strings.SplitN(line, " ", 11)
			if len(parts) == 11 {
				entry.xy, entry.path = parts[1], parts[10]
			}
		case '?', '!':
			entry.xy, entry.path = line[:1]+line[:1], strings.TrimPrefix(line[1:], " ")
		}
		if entry.path != "" {
			report.entries = append(report.entries, entry)
		}
	}
	return report
}

// numstat reads `git diff --numstat -z` into the added and deleted lines of each path. A binary
// change has no counts.
type lineCount struct {
	added, deleted uint32
	binary         bool
}

func parseNumstat(out []byte) map[string]lineCount {
	counts := make(map[string]lineCount)
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		line := string(fields[i])
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		name := parts[2]
		if name == "" && i+2 < len(fields) {
			// A rename: the old and the new path follow.
			name = string(fields[i+2])
			i += 2
		}
		count := lineCount{binary: parts[0] == "-"}
		if !count.binary {
			count.added, count.deleted = uint32(parseUint(parts[0])), uint32(parseUint(parts[1]))
		}
		counts[name] = count
	}
	return counts
}

func statusLetter(letter byte) string {
	if letter == '.' {
		return " "
	}
	return string(letter)
}

// Status reads the status of the checkout: its branch, head, distance from its parent, changes with
// line counts, and an open merge with its conflicted paths. Without a parent ref, the distance is
// the one from the branch's upstream.
func (c *Checkout) Status(ctx context.Context, request *linkv1.GitStatus) (*linkv1.GitStatusReply, error) {
	out, err := c.gitRead(ctx, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return nil, gitFailed()
	}
	report := parseStatus(out)
	reply := &linkv1.GitStatusReply{}
	if report.head != "" && report.head != "(detached)" {
		reply.Branch = proto.String(report.head)
		if target := c.upstream(ctx, report.head); target.Remote != "" {
			reply.Upstream = &linkv1.GitUpstream{Remote: target.Remote, Ref: target.Ref}
		}
	}
	if validObjectName(report.oid) {
		reply.Head = report.oid
	}
	if request.ParentRef != nil {
		if parent, ok := c.resolveCommit(ctx, request.GetParentRef()); ok && reply.Head != "" {
			if counts, err := c.gitRead(ctx, "rev-list", "--left-right", "--count", "HEAD..."+parent); err == nil {
				parts := strings.Fields(string(counts))
				if len(parts) == 2 {
					reply.Ahead, reply.Behind = proto.Uint32(uint32(parseUint(parts[0]))), proto.Uint32(uint32(parseUint(parts[1])))
				}
			}
		}
	} else if report.hasAB {
		reply.Ahead, reply.Behind = proto.Uint32(uint32(max(report.ahead, 0))), proto.Uint32(uint32(max(report.behind, 0)))
	}
	staged, _ := c.gitRead(ctx, "diff", "--cached", "--numstat", "-z", "-M", "--no-ext-diff", "--no-textconv")
	unstaged, _ := c.gitRead(ctx, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv")
	stagedCounts, unstagedCounts := parseNumstat(staged), parseNumstat(unstaged)
	var conflicted []string
	var conflictsTruncated bool
	for _, entry := range report.entries {
		if entry.kind == '!' {
			continue
		}
		if entry.kind == 'u' {
			if len(conflicted) < maxConflicted {
				conflicted = append(conflicted, entry.path)
			} else {
				conflictsTruncated = true
			}
		}
		if len(reply.Changes) == maxChanges {
			reply.Truncated = true
			continue
		}
		change := &linkv1.GitChange{Path: entry.path, Index: statusLetter(entry.xy[0]), Worktree: statusLetter(entry.xy[1])}
		if entry.original != "" {
			change.OldPath = proto.String(entry.original)
		}
		first, inStaged := stagedCounts[entry.path]
		second, inUnstaged := unstagedCounts[entry.path]
		if inStaged || inUnstaged {
			change.Binary = first.binary || second.binary
			if !change.Binary {
				change.Added, change.Deleted = proto.Uint32(first.added+second.added), proto.Uint32(first.deleted+second.deleted)
			}
		}
		reply.Changes = append(reply.Changes, change)
	}
	if merging, ok := c.mergeHead(ctx); ok {
		reply.Merge = &linkv1.GitMergeState{FromRef: c.mergeSource(ctx, merging), Conflicted: conflicted}
		reply.Truncated = reply.Truncated || conflictsTruncated
	}
	if fitsMessage(reply) {
		return reply, nil
	}
	reply.Truncated = true
	if reply.Merge != nil {
		// Size the conflict list on its own before spending the remaining space on changes.
		changes := reply.Changes
		reply.Changes = nil
		for len(reply.Merge.Conflicted) > 0 && !fitsMessage(reply) {
			reply.Merge.Conflicted = reply.Merge.Conflicted[:len(reply.Merge.Conflicted)*9/10]
		}
		reply.Changes = changes
	}
	for !fitsMessage(reply) {
		if len(reply.Changes) == 0 {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The Git status is too large to send.")
		}
		reply.Changes = reply.Changes[:len(reply.Changes)*9/10]
	}
	return reply, nil
}

// mergeHead returns the commit that an open merge brings in.
func (c *Checkout) mergeHead(ctx context.Context) (string, bool) {
	out, err := c.gitRead(ctx, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(out))
	return name, validObjectName(name)
}

// mergeSource names the branch that points at the merged commit, or the commit itself.
func (c *Checkout) mergeSource(ctx context.Context, commit string) string {
	out, err := c.gitRead(ctx, "for-each-ref", "--format=%(refname:short)", "--points-at", commit, "refs/heads/")
	if err == nil {
		if name, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); name != "" {
			return name
		}
	}
	return commit
}

// Diff is one file's patch with its facts.
type Diff struct {
	Reply *linkv1.GitDiffReply
	Patch []byte
}

// Diff reads one file's patch: the staged change, the unstaged change, or the change of a commit
// against its first parent. A patch of more than 2 MiB is marked large and holds no bytes, and so
// does a binary change.
func (c *Checkout) Diff(ctx context.Context, request *linkv1.GitDiff) (*Diff, error) {
	name := request.GetPath()
	if err := ValidPath(name); err != nil {
		return nil, err
	}
	if request.GetContext() > maxContext {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The context is not valid.")
	}
	unified := "-U" + strconv.Itoa(int(request.GetContext()))
	common := []string{"--no-color", "--no-ext-diff", "--no-textconv", unified}
	var args []string
	switch request.GetSide() {
	case linkv1.DiffSide_DIFF_SIDE_STAGED:
		args = append([]string{"diff", "--cached", "-M"}, common...)
		args = append(args, "--", name)
	case linkv1.DiffSide_DIFF_SIDE_UNSTAGED:
		if c.untracked(ctx, name) {
			if err := c.beneath(name); err != nil {
				return nil, err
			}
			args = append([]string{"diff", "--no-index"}, common...)
			args = append(args, "--", "/dev/null", name)
		} else {
			args = append([]string{"diff"}, common...)
			args = append(args, "--", name)
		}
	case linkv1.DiffSide_DIFF_SIDE_COMMIT:
		commit, ok := c.resolveCommit(ctx, request.GetCommit())
		if !ok || !validObjectName(request.GetCommit()) {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
		}
		args = []string{"diff-tree", "-p", "-r", "--root", "-m", "--first-parent", "-M"}
		args = append(args, common...)
		args = append(args, commit, "--", name)
	default:
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The side is not valid.")
	}
	out, code, err := gitRun(ctx, c.git, c.Path, nil, maxPatchBytes, append([]string{"--literal-pathspecs"}, args...)...)
	if err != nil || code > 1 {
		return nil, gitFailed()
	}
	reply := &linkv1.GitDiffReply{Size: uint64(len(out))}
	switch {
	case len(out) > maxPatchBytes:
		reply.Large, out = true, nil
	case isBinaryPatch(out):
		reply.Binary, out = true, nil
	}
	if reply.Large {
		reply.Size = maxPatchBytes + 1
	}
	return &Diff{Reply: reply, Patch: out}, nil
}

// untracked says whether Git does not track a path.
func (c *Checkout) untracked(ctx context.Context, name string) bool {
	_, err := c.gitRead(ctx, "--literal-pathspecs", "ls-files", "--error-unmatch", "--", name)
	return err != nil
}

func isBinaryPatch(patch []byte) bool {
	for line := range bytes.SplitSeq(patch, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("Binary files ")) || bytes.HasPrefix(line, []byte("GIT binary patch")) {
			return true
		}
		if bytes.HasPrefix(line, []byte("@@")) {
			return false
		}
	}
	return false
}

// logFormat names the fields of a commit, separated by the unit separator.
const logFormat = "--format=%H%x1f%P%x1f%an%x1f%at%x1f%s%x1f%D"

var decorateRefs = []string{"--decorate-refs=refs/heads/", "--decorate-refs=refs/tags/"}

// parseCommit reads one record of logFormat.
func parseCommit(record string) (*linkv1.GitCommitInfo, []string, bool) {
	fields := strings.Split(record, "\x1f")
	if len(fields) < 6 || !validObjectName(fields[0]) {
		return nil, fields, false
	}
	seconds, _ := strconv.ParseInt(fields[3], 10, 64)
	info := &linkv1.GitCommitInfo{
		Hash: fields[0], Parents: strings.Fields(fields[1]),
		AuthorName: cutText(fields[2], maxAuthorBytes), AuthorTime: timestamppb.New(time.Unix(seconds, 0)),
		Subject: cutText(fields[4], maxSubjectBytes),
	}
	for ref := range strings.SplitSeq(fields[5], ", ") {
		ref = strings.TrimPrefix(strings.TrimPrefix(ref, "HEAD -> "), "tag: ")
		if ref == "" || ref == "HEAD" || len(info.Refs) == maxRefs {
			continue
		}
		info.Refs = append(info.Refs, cutText(ref, 256))
	}
	return info, fields, true
}

// cutText cuts a text to at most limit bytes at a whole character, and keeps only valid UTF-8.
func cutText(text string, limit int) string {
	text = strings.ToValidUTF8(text, "�")
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// Log reads a page of the commits of the head, newest first. With after, the page starts after
// that commit in the same order.
func (c *Checkout) Log(ctx context.Context, request *linkv1.GitLog) (*linkv1.GitLogReply, error) {
	limit := int(request.GetLimit())
	if limit < 1 || limit > maxLogPage {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The page is not valid.")
	}
	after := request.GetAfter()
	if request.After != nil && !validObjectName(after) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	}
	if _, err := c.gitRead(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		// An unborn branch has no history.
		return &linkv1.GitLogReply{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	args := append(append([]string{}, gitSafety...), "log", "-z", logFormat)
	args = append(append(args, decorateRefs...), "HEAD", "--")
	cmd := exec.CommandContext(ctx, c.git, args...)
	cmd.Dir, cmd.Env, cmd.Stderr = c.Path, gitEnvironment(), io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, gitFailed()
	}
	if err := cmd.Start(); err != nil {
		return nil, gitFailed()
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	scanner.Split(splitNull)
	reply := &linkv1.GitLogReply{}
	collecting := request.After == nil
	for scanner.Scan() {
		info, _, ok := parseCommit(strings.TrimPrefix(scanner.Text(), "\n"))
		if !ok {
			continue
		}
		if !collecting {
			collecting = info.Hash == after
			continue
		}
		if len(reply.Commits) == limit {
			reply.More = true
			break
		}
		reply.Commits = append(reply.Commits, info)
	}
	const tooLarge = "A commit in the Git history is too large to send."
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, tooLarge)
		}
		return nil, gitFailed()
	}
	for !fitsMessage(reply) {
		if len(reply.Commits) <= 1 {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, tooLarge)
		}
		reply.Commits, reply.More = reply.Commits[:len(reply.Commits)-1], true
	}
	return reply, nil
}

func splitNull(data []byte, atEOF bool) (int, []byte, error) {
	if index := bytes.IndexByte(data, 0); index >= 0 {
		return index + 1, data[:index], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// ShowCommit reads one commit with its message and its changed files with line counts.
func (c *Checkout) ShowCommit(ctx context.Context, request *linkv1.GitShowCommit) (*linkv1.GitShowCommitReply, error) {
	if !validObjectName(request.GetCommit()) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	}
	commit, ok := c.resolveCommit(ctx, request.GetCommit())
	if !ok {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	}
	args := append([]string{"show", "-s", logFormat + "%x1f%b"}, decorateRefs...)
	out, err := c.gitRead(ctx, append(args, commit, "--")...)
	if err != nil {
		return nil, gitFailed()
	}
	info, fields, ok := parseCommit(strings.TrimSuffix(string(out), "\n"))
	if !ok {
		return nil, gitFailed()
	}
	reply := &linkv1.GitShowCommitReply{Commit: info}
	if len(fields) > 6 {
		reply.Body = cutText(strings.TrimSpace(strings.Join(fields[6:], "\x1f")), maxBodyBytes)
	}
	treeArgs := []string{"diff-tree", "-r", "-z", "--root", "-M", "-m", "--first-parent", "--no-commit-id", "--no-ext-diff", "--no-textconv"}
	names, err := c.gitRead(ctx, append(append(treeArgs, "--name-status"), commit)...)
	if err != nil {
		return nil, gitFailed()
	}
	numbers, _ := c.gitRead(ctx, append(append(treeArgs, "--numstat"), commit)...)
	counts := parseNumstat(numbers)
	fieldsOfNames := bytes.Split(names, []byte{0})
	for i := 0; i < len(fieldsOfNames); i++ {
		status := string(fieldsOfNames[i])
		if status == "" || i+1 >= len(fieldsOfNames) {
			continue
		}
		change := &linkv1.GitChange{Index: status[:1], Worktree: " "}
		if status[0] == 'R' || status[0] == 'C' {
			if i+2 >= len(fieldsOfNames) {
				break
			}
			change.OldPath, change.Path = proto.String(string(fieldsOfNames[i+1])), string(fieldsOfNames[i+2])
			i += 2
		} else {
			change.Path = string(fieldsOfNames[i+1])
			i++
		}
		if count, ok := counts[change.Path]; ok {
			change.Binary = count.binary
			if !count.binary {
				change.Added, change.Deleted = proto.Uint32(count.added), proto.Uint32(count.deleted)
			}
		}
		if len(reply.Files) == maxCommitFiles {
			reply.Truncated = true
			break
		}
		reply.Files = append(reply.Files, change)
	}
	for !fitsMessage(reply) {
		if len(reply.Files) == 0 {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The commit details are too large to send.")
		}
		reply.Files, reply.Truncated = reply.Files[:len(reply.Files)*9/10], true
	}
	return reply, nil
}

// checkPaths checks the named paths of a change: at most limit of them, each a valid path.
func checkPaths(paths []string, limit int) error {
	if len(paths) > limit {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The call names too many paths.")
	}
	for _, name := range paths {
		if err := ValidPath(name); err != nil {
			return err
		}
	}
	return nil
}

// unborn says whether the checkout's branch has no commit yet.
func (c *Checkout) unborn(ctx context.Context) bool {
	_, err := c.gitRead(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return err != nil
}

// Stage stages, or unstages, the named paths or every change.
func (c *Checkout) Stage(ctx context.Context, request *linkv1.GitStage) error {
	if err := c.writable(); err != nil {
		return err
	}
	if err := checkPaths(request.GetPaths(), maxNamedPaths); err != nil {
		return err
	}
	paths := request.GetPaths()
	if request.GetAll() {
		paths = []string{"."}
	}
	if len(paths) == 0 {
		return nil
	}
	var args []string
	switch {
	case !request.GetUnstage():
		args = []string{"--literal-pathspecs", "add", "-A", "--"}
	case c.unborn(ctx):
		args = []string{"--literal-pathspecs", "rm", "--cached", "-r", "-q", "--ignore-unmatch", "--"}
	default:
		args = []string{"--literal-pathspecs", "restore", "--staged", "--"}
	}
	if _, err := c.gitRead(ctx, append(args, paths...)...); err != nil {
		return gitFailed()
	}
	return nil
}

// Discard restores the working tree's version of the named tracked paths, or of every tracked path,
// from the index. It never deletes an untracked file.
func (c *Checkout) Discard(ctx context.Context, request *linkv1.GitDiscard) error {
	if err := c.writable(); err != nil {
		return err
	}
	if err := checkPaths(request.GetPaths(), maxNamedPaths); err != nil {
		return err
	}
	out, err := c.gitRead(ctx, "diff", "--name-only", "-z", "--no-ext-diff")
	if err != nil {
		return gitFailed()
	}
	changed := make(map[string]bool)
	for field := range bytes.SplitSeq(out, []byte{0}) {
		if len(field) > 0 {
			changed[string(field)] = true
		}
	}
	var restore []string
	if request.GetAll() {
		for name := range changed {
			restore = append(restore, name)
		}
	} else {
		for _, name := range request.GetPaths() {
			if changed[name] {
				restore = append(restore, name)
			}
		}
	}
	if len(restore) == 0 {
		return nil
	}
	if _, err := c.gitRead(ctx, append([]string{"--literal-pathspecs", "restore", "--worktree", "--"}, restore...)...); err != nil {
		return gitFailed()
	}
	return nil
}

// Commit commits the staged changes, or, with only paths, those paths alone as the working tree
// holds them. Git runs no hook of the repository.
func (c *Checkout) Commit(ctx context.Context, request *linkv1.GitCommit) (*linkv1.GitCommitReply, error) {
	if err := c.writable(); err != nil {
		return nil, err
	}
	message := request.GetMessage()
	if message == "" || len(message) > maxMessageBytes || !utf8.ValidString(message) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The message is not valid.")
	}
	if err := checkPaths(request.GetOnlyPaths(), maxOnlyPaths); err != nil {
		return nil, err
	}
	identity, err := identityArgs(request.GetIdentity())
	if err != nil {
		return nil, err
	}
	messageFile, remove, err := signing.MessageFile([]byte(message))
	if err != nil {
		return nil, gitFailed()
	}
	defer remove()
	only := request.GetOnlyPaths()
	args := append(identity, "commit", "--no-verify", "-q", "--cleanup=strip", "-F", messageFile)
	if len(only) > 0 {
		if _, err := c.gitRead(ctx, append([]string{"--literal-pathspecs", "add", "-A", "--"}, only...)...); err != nil {
			return nil, gitFailed()
		}
		args = append(append([]string{"--literal-pathspecs"}, args...), append([]string{"--only", "--"}, only...)...)
	}
	if err := c.gitSigning(ctx, request.GetIdentity(), args...); err != nil {
		return nil, signingCallError(err)
	}
	head, err := c.gitRead(ctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, gitFailed()
	}
	return &linkv1.GitCommitReply{Commit: strings.TrimSpace(string(head))}, nil
}

func (c *Checkout) gitSigning(ctx context.Context, identity *linkv1.GitIdentity, args ...string) error {
	env := gitEnvironment()
	prefix := append([]string(nil), gitSafety...)
	var wanted bool
	key := ""
	if identity.GetSign() && !signing.Bot(identity) {
		key = signing.ReadyKey(c.stateDir)
	}
	switch {
	case signing.Bot(identity):
		prefix = append(prefix, "-c", "commit.gpgSign=false")
	case key != "":
		// The identity signs with the machine's key, through the environment (2026-12-07).
		env, wanted = gitenv.AppendConfig(env, signing.KeySettings(key)...), true
	default:
		var err error
		wanted, err = signing.Wanted(ctx, c.git, c.Path, env)
		if err != nil {
			return err
		}
	}
	_, err := signing.Run(ctx, c.git, c.Path, env, append(prefix, args...)...)
	if !wanted && errors.Is(err, signing.ErrUnlock) {
		return gitFailed()
	}
	return err
}

func signingCallError(err error) error {
	if errors.Is(err, signing.ErrUnlock) {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, signing.Message(""))
	}
	return gitFailed()
}

// identityArgs returns the settings that make the account that pushes the author and the committer
// of the owner's commit or update (stage 2, part 9). Without an identity, the checkout's own Git
// identity stays.
func identityArgs(identity *linkv1.GitIdentity) ([]string, error) {
	if identity == nil {
		return nil, nil
	}
	if !folders.ValidIdentity(identity) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The identity is not valid.")
	}
	return folders.IdentityArgs(identity), nil
}

// dirty says whether a tracked file of the checkout has a change, or a merge is open.
func (c *Checkout) dirty(ctx context.Context) (bool, error) {
	out, err := c.gitRead(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=no")
	if err != nil {
		return false, gitFailed()
	}
	if len(bytes.TrimSpace(out)) > 0 {
		return true, nil
	}
	_, merging := c.mergeHead(ctx)
	return merging, nil
}

// MergeRef merges a ref into the checkout's branch, without hooks. A checkout with uncommitted
// changes is refused. A merge with conflicts stays open for the conflicts view.
func (c *Checkout) MergeRef(ctx context.Context, request *linkv1.GitMergeRef) (*linkv1.GitMergeReply, error) {
	if err := c.writable(); err != nil {
		return nil, err
	}
	if len(request.GetMessage()) > maxMessageBytes || !utf8.ValidString(request.GetMessage()) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The message is not valid.")
	}
	identity, err := identityArgs(request.GetIdentity())
	if err != nil {
		return nil, err
	}
	ref, ok := c.resolveCommit(ctx, request.GetRef())
	if !ok {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The branch does not exist.")
	}
	message := request.GetMessage()
	if request.GetRemoveCredits() {
		message = folders.WithoutCredits(message, folders.RepositoryPeople(func(args ...string) (string, int, error) {
			out, code, err := gitRun(ctx, c.git, c.Path, nil, -1, args...)
			return string(out), code, err
		}, "HEAD", ref))
	}
	dirty, err := c.dirty(ctx)
	if err != nil {
		return nil, err
	}
	if dirty {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY, detailDirty)
	}
	if request.GetIdentity() == nil {
		_, code, err := gitRun(ctx, c.git, c.Path, nil, -1, "var", "GIT_COMMITTER_IDENT")
		if err != nil {
			return nil, gitFailed()
		}
		if code != 0 {
			identity = folders.FallbackMergeIdentityArgs()
		}
	}
	before, _ := c.gitRead(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	args := append(identity, "merge", "--no-verify", "--no-edit", "--no-stat", "-q")
	if request.GetNoFastForward() {
		args = append(args, "--no-ff")
	}
	if message != "" {
		args = append(args, "-m", message)
	}
	err = c.gitSigning(ctx, request.GetIdentity(), append(args, "--end-of-options", request.GetRef())...)
	if err != nil {
		if errors.Is(err, signing.ErrUnlock) {
			return nil, signingCallError(err)
		}
		conflicted := c.conflictedPaths(ctx)
		if _, merging := c.mergeHead(ctx); merging && len(conflicted) > 0 {
			reply := &linkv1.GitMergeReply{Outcome: linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS, Conflicted: conflicted}
			for !fitsMessage(reply) {
				reply.Conflicted = reply.Conflicted[:len(reply.Conflicted)-1]
			}
			return reply, nil
		}
		return nil, gitFailed()
	}
	after, err := c.gitRead(ctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, gitFailed()
	}
	if bytes.Equal(bytes.TrimSpace(before), bytes.TrimSpace(after)) {
		return &linkv1.GitMergeReply{Outcome: linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_UP_TO_DATE, Commit: strings.TrimSpace(string(after))}, nil
	}
	return &linkv1.GitMergeReply{Outcome: linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED, Commit: strings.TrimSpace(string(after))}, nil
}

// conflictedPaths lists the paths that have a conflict, at most 500.
func (c *Checkout) conflictedPaths(ctx context.Context) []string {
	out, err := c.gitRead(ctx, "diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return nil
	}
	var paths []string
	for field := range bytes.SplitSeq(out, []byte{0}) {
		if len(field) > 0 && len(paths) < maxConflicted {
			paths = append(paths, string(field))
		}
	}
	return paths
}

// FinishMerge commits an open merge with Git's message when no conflict is left, or aborts it.
func (c *Checkout) FinishMerge(ctx context.Context, request *linkv1.GitFinishMerge) (*linkv1.GitCommitReply, error) {
	if err := c.writable(); err != nil {
		return nil, err
	}
	if _, merging := c.mergeHead(ctx); !merging {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NO_MERGE, detailNoMerge)
	}
	if request.GetAbort() {
		if _, err := c.gitRead(ctx, "merge", "--abort"); err != nil {
			return nil, gitFailed()
		}
		return &linkv1.GitCommitReply{}, nil
	}
	if len(c.conflictedPaths(ctx)) > 0 {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY, "The merge still has conflicts.")
	}
	if err := c.gitSigning(ctx, nil, "commit", "--no-verify", "--no-edit", "-q"); err != nil {
		return nil, signingCallError(err)
	}
	head, err := c.gitRead(ctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, gitFailed()
	}
	return &linkv1.GitCommitReply{Commit: strings.TrimSpace(string(head))}, nil
}

// DiffStat counts the changes of the head ref against its merge base with the base ref: the changed
// files, and their added and deleted lines (stage 2, part 9, sprint F, the evidence of a merge). A
// binary file counts as a changed file without lines. A ref that is not a commit gets NOT_FOUND.
func (c *Checkout) DiffStat(ctx context.Context, request *linkv1.GitDiffStat) (*linkv1.GitDiffStatReply, error) {
	base, ok := c.resolveCommit(ctx, request.GetBaseRef())
	if !ok {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The ref is not known.")
	}
	head, ok := c.resolveCommit(ctx, request.GetHeadRef())
	if !ok {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The ref is not known.")
	}
	out, err := c.gitRead(ctx, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", "--end-of-options", base+"..."+head)
	if err != nil {
		return nil, gitFailed()
	}
	reply := &linkv1.GitDiffStatReply{}
	for _, count := range parseNumstat(out) {
		reply.Files++
		reply.Added += uint64(count.added)
		reply.Deleted += uint64(count.deleted)
	}
	return reply, nil
}
