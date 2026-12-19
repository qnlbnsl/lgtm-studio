package architecture

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The limits of the line evidence of the listed commits: only the newest commits carry it, with a
// bounded number of files and line spans, and Git's output is read up to a bound.
const (
	maxLineCommits = 100
	maxLineFiles   = 200
	maxLineSpans   = 64
	maxLineOutput  = 32 << 20
)

// hunkHeader is the header of one hunk of a unified diff without context: the first line and the
// count of lines on the new side.
var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// addCommitLines adds to the newest listed commits the lines that each changed in its paths, as
// each file stands after the commit. It reads only the headers of Git's diff: the changed lines
// themselves are read past and never kept. A commit or a file whose evidence a bound cuts keeps
// only the spans that were read, so a changed line is never invented.
func addCommitLines(ctx context.Context, dir, since, revision string, commits []*linkv1.ArchitectureScanCommit) {
	if len(commits) == 0 {
		return
	}
	newest := commits[:min(len(commits), maxLineCommits)]
	byHash := make(map[string]*linkv1.ArchitectureScanCommit, len(newest))
	for _, c := range newest {
		byHash[c.GetHash()] = c
	}
	// The same range and order as the list of commits, so the first commits are the newest listed
	// ones. --no-ext-diff and --no-textconv keep every program of the repository's settings out,
	// and -U0 prints no context, so that each hunk header names exactly the changed lines. The
	// prefixes are set here, so that diff.noprefix or diff.mnemonicPrefix in a setting of the
	// checkout or of the user cannot change the headers that are read.
	args := []string{"log", "--no-merges", "--no-renames", "--no-ext-diff", "--no-textconv", "--relative", "-U0",
		"--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--format=%x01%H", "--max-count=" + strconv.Itoa(len(newest)),
		since + ".." + revision, "--"}
	var commit *linkv1.ArchitectureScanCommit
	var file *linkv1.ArchitectureScanLines
	// header is true between the "diff --git" line of a file and its first hunk. Only there is a
	// "+++ " line the name of the file: inside a hunk, an added line whose text starts with "++ "
	// reads the same, and it is content.
	header := false
	_ = gitLines(ctx, dir, maxLineOutput, func(line []byte) {
		switch {
		case len(line) > 0 && line[0] == 1:
			commit, file, header = byHash[string(bytes.TrimSpace(line[1:]))], nil, false
		case commit == nil:
		case bytes.HasPrefix(line, []byte("diff --git ")):
			file, header = nil, true
		case header && bytes.HasPrefix(line, []byte("+++ ")):
			file, header = nil, false
			// A path that Git had to quote, and a deleted file, carry no evidence.
			path := string(bytes.TrimRight(line[4:], "\t\r\n"))
			if len(path) < 3 || path[:2] != "b/" || len(commit.Lines) >= maxLineFiles {
				return
			}
			path = path[2:]
			if !slices.Contains(commit.GetPaths(), path) {
				return
			}
			file = &linkv1.ArchitectureScanLines{Path: path}
			commit.Lines = append(commit.Lines, file)
		case header:
			// The other lines of a file's header: index, mode and the old name.
		case file != nil && bytes.HasPrefix(line, []byte("@@ ")):
			m := hunkHeader.FindSubmatch(line)
			if m == nil || len(file.Spans) >= 2*maxLineSpans {
				return
			}
			first, err := strconv.ParseUint(string(m[1]), 10, 32)
			if err != nil {
				return
			}
			count := uint64(1)
			if len(m[2]) > 0 {
				if count, err = strconv.ParseUint(string(m[2]), 10, 32); err != nil {
					return
				}
			}
			if count == 0 {
				// Lines were only removed after line first: the change sits between first and the
				// line after it.
				file.Spans = append(file.Spans, uint32(max(first, 1)), uint32(first+1))
				return
			}
			file.Spans = append(file.Spans, uint32(first), uint32(first+count-1))
		}
	}, args...)
	// A file whose header was read but none of its hunks holds no evidence.
	for _, c := range newest {
		c.Lines = slices.DeleteFunc(c.Lines, func(l *linkv1.ArchitectureScanLines) bool { return len(l.GetSpans()) == 0 })
	}
}

// gitLines runs Git in dir and hands each line of its standard output to each, up to limit bytes.
// A line longer than the reader's buffer is handed over in its first part only. It stops Git when
// the limit is reached.
func gitLines(ctx context.Context, dir string, limit int64, each func(line []byte), args ...string) error {
	git := findGit()
	if git == "" {
		return errNoGit
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, append(append([]string{}, gitSafety...), args...)...)
	cmd.Dir, cmd.Env = dir, gitEnvironment()
	cmd.Stderr = io.Discard
	cmd.Stdin = bytes.NewReader(nil)
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(io.LimitReader(stdout, limit), 64<<10)
	partial := false
	for {
		line, err := reader.ReadSlice('\n')
		if len(line) > 0 && !partial {
			each(line)
		}
		// The rest of a long line is skipped.
		partial = errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !partial {
			break
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return ctx.Err()
}
