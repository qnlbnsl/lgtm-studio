package architecture

import (
	"bytes"
	"context"
	"regexp"
	"strconv"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The limits of the commits that a scan lists between the scan before it and its own commit.
const (
	maxCommits     = 500
	maxCommitPaths = 2000
)

// objectName is a full hexadecimal object name of Git, of SHA-1 or of SHA-256.
var objectName = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// listCommits lists the commits that lead from since to revision, newest first, without merges,
// with the paths that each one touched below dir. It reads only the history of Git: no message,
// no author and no file content. It returns nothing when since or revision is no full object
// name, when they are equal, or when Git cannot compare them, such as after a rewritten history.
// The second result is true when the list stopped at a limit.
func listCommits(ctx context.Context, dir, since, revision string) ([]*linkv1.ArchitectureScanCommit, bool) {
	if !objectName.MatchString(since) || !objectName.MatchString(revision) || since == revision {
		return nil, false
	}
	// Each commit starts with the byte 1 and its name. --relative keeps the paths below the
	// checkout's root and relative to it, as the list of tracked files has them. -z ends each
	// path with a zero byte, so that a path may hold any character.
	out, err := gitOutput(ctx, dir, "log", "--no-merges", "--no-renames", "--no-ext-diff", "--no-textconv", "--relative",
		"--name-only", "-z", "--format=%x01%H", "--max-count="+strconv.Itoa(maxCommits+1), since+".."+revision, "--")
	if err != nil {
		return nil, false
	}
	var commits []*linkv1.ArchitectureScanCommit
	partial := false
	for _, chunk := range bytes.Split(out, []byte{1}) {
		chunk = bytes.TrimLeft(chunk, "\x00\n")
		if len(chunk) == 0 {
			continue
		}
		end := bytes.IndexAny(chunk, "\n\x00")
		if end < 0 {
			end = len(chunk)
		}
		hash := string(chunk[:end])
		if !objectName.MatchString(hash) {
			continue
		}
		if len(commits) == maxCommits {
			partial = true
			break
		}
		commit := &linkv1.ArchitectureScanCommit{Hash: hash}
		for _, path := range bytes.Split(chunk[end:], []byte{0}) {
			path = bytes.Trim(path, "\n")
			if len(path) == 0 {
				continue
			}
			if len(commit.Paths) == maxCommitPaths {
				partial = true
				break
			}
			commit.Paths = append(commit.Paths, string(path))
		}
		commits = append(commits, commit)
	}
	return commits, partial
}
