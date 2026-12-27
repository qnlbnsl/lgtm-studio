package architecture

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/importhistory"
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
	commits, partial, _ := readCommitPaths(ctx, dir, since+".."+revision)
	return commits, partial
}

// Walk only the history still visible from the base branch. At a Studio
// merge its first parent is still outside history, even if the merged team
// also touched the same paths. A local delivery has an explicit base instead.
// Read parent names first so Studio commits do not exhaust the path budget.
func importCommits(ctx context.Context, dir string, request *linkv1.ArchitectureProbe, revision string) ([]*linkv1.ArchitectureScanCommit, bool, bool) {
	since := request.ImportSince
	if !objectName.MatchString(since) || !objectName.MatchString(revision) {
		return nil, false, false
	}
	if since == revision {
		return nil, false, true
	}
	if _, err := gitOutput(ctx, dir, "--no-replace-objects", "merge-base", "--is-ancestor", since, revision); err != nil {
		return nil, false, false
	}
	history, err := gitOutput(ctx, dir, "--no-replace-objects", "rev-list", "--topo-order", "--parents", since+".."+revision, "--")
	if err != nil || len(history) == 0 {
		return nil, false, false
	}
	outside := outsideHistory(string(history), revision, request.ImportTips)
	if len(outside) == 0 {
		return nil, false, true
	}
	return readCommitPaths(ctx, dir, append([]string{"--no-walk=unsorted"}, outside...)...)
}

func outsideHistory(history, revision string, tips []*linkv1.ImportHistoryTip) []string {
	studio := map[string]*linkv1.ImportHistoryTip{}
	for _, tip := range tips {
		if studio[tip.Commit] == nil || tip.ProjectMerge || tip.DeliveryBase != "" {
			studio[tip.Commit] = tip
		}
	}
	visible := map[string]bool{revision: true}
	var outside []string
	for line := range strings.Lines(history) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !visible[fields[0]] {
			continue
		}
		hash, parents := fields[0], fields[1:]
		tip := studio[hash]
		switch {
		case tip.GetDeliveryBase() != "":
			visible[tip.DeliveryBase] = true
			continue
		case tip.GetProjectMerge() && len(parents) > 1:
			parents = parents[:1]
		case tip == nil && len(parents) < 2:
			outside = append(outside, hash)
			if len(outside) > maxCommits {
				return outside
			}
		}
		for _, parent := range parents {
			visible[parent] = true
		}
	}
	return outside
}

func readCommitPaths(ctx context.Context, dir string, revisions ...string) ([]*linkv1.ArchitectureScanCommit, bool, bool) {
	// Each commit starts with the byte 1 and its name. --relative keeps the paths below the
	// checkout's root and relative to it, as the list of tracked files has them. -z ends each
	// path with a zero byte, so that a path may hold any character.
	args := []string{"--no-replace-objects", "log", "--no-merges", "--no-renames", "--no-ext-diff", "--no-textconv", "--relative",
		"--name-only", "-z", "--format=%x01%H", "--max-count=" + strconv.Itoa(maxCommits+1)}
	out, err := gitOutput(ctx, dir, append(append(args, revisions...), "--")...)
	if err != nil {
		return nil, false, false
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
	return commits, partial, true
}

// A comparison against the import source asks for the delivery check on this
// checkout. A refresh instead supplies only ImportSince and any known tips.
// Count all violations even when the probe can show only the first names.
func checkDelivery(ctx context.Context, dir, source string, reply *linkv1.ArchitectureProbeReply) {
	if !objectName.MatchString(source) || !objectName.MatchString(reply.Revision) {
		return
	}
	if _, err := gitOutput(ctx, dir, "--no-replace-objects", "merge-base", "--is-ancestor", source, reply.Revision); err != nil {
		return
	}
	history, ok := importhistory.Check(source, reply.Revision, func(args ...string) (string, error) {
		out, err := gitOutput(ctx, dir, args...)
		return string(out), err
	})
	if !ok {
		return
	}
	reply.ImportCompared, reply.Compared = true, true
	reply.ChangedFiles = uint32(len(history.Outside))
	for _, name := range history.Outside[:min(len(history.Outside), maxProbePaths)] {
		reply.ChangedPaths = append(reply.ChangedPaths, strings.ToValidUTF8(name, "�"))
	}
}
