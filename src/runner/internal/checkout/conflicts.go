package checkout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// maxConflictBytes is the largest version of a conflicted file that the conflicts view shows.
const maxConflictBytes = 48 << 10

// conflict is a conflicted file read in parts.
type conflict struct {
	parts       []*linkv1.ConflictPart
	fingerprint []byte
	tooLarge    bool
	// endsInNewline says whether the merged text ends with a line break.
	endsInNewline bool
}

// Conflict reads a conflicted file in parts: lines that both sides agree on, and blocks with the
// checkout's lines, the base lines and the other lines. The runner merges the three versions of the
// index with `git merge-file --diff3 -p`. A version of more than 48 KiB is too large to show.
func (c *Checkout) Conflict(ctx context.Context, request *linkv1.GitConflict) (*linkv1.GitConflictReply, error) {
	read, err := c.readConflict(ctx, request.GetPath())
	if err != nil {
		return nil, err
	}
	reply := &linkv1.GitConflictReply{Fingerprint: read.fingerprint, TooLarge: read.tooLarge}
	if !read.tooLarge {
		reply.Parts = read.parts
	}
	if !fitsMessage(reply) {
		reply.Parts, reply.TooLarge = nil, true
	}
	return reply, nil
}

func (c *Checkout) readConflict(ctx context.Context, name string) (*conflict, error) {
	if err := ValidPath(name); err != nil {
		return nil, err
	}
	if !slices.Contains(c.conflictedPaths(ctx), name) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailNotConflict)
	}
	var versions [3][]byte
	for i, stage := range []string{":2:", ":1:", ":3:"} {
		// A side or the base that does not hold the file is empty.
		out, err := c.gitRead(ctx, "cat-file", "blob", stage+name)
		if err == nil {
			versions[i] = out
		}
	}
	ours, base, theirs := versions[0], versions[1], versions[2]
	result := &conflict{fingerprint: fingerprint(ours, base, theirs)}
	if len(ours) > maxConflictBytes || len(base) > maxConflictBytes || len(theirs) > maxConflictBytes {
		result.tooLarge = true
		return result, nil
	}
	merged, size, err := c.mergeFile(ctx, ours, base, theirs)
	if err != nil {
		return nil, err
	}
	result.parts, result.endsInNewline = parseMerged(merged, size)
	return result, nil
}

// fingerprint is the SHA-256 of the three versions, each after its length.
func fingerprint(versions ...[]byte) []byte {
	hash := sha256.New()
	for _, version := range versions {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(version)))
		hash.Write(length[:])
		hash.Write(version)
	}
	return hash.Sum(nil)
}

// mergeFile merges the three versions with markers longer than any marker-like run in them.
func (c *Checkout) mergeFile(ctx context.Context, ours, base, theirs []byte) ([]byte, int, error) {
	size := max(7, markerRun(ours), markerRun(base), markerRun(theirs)) + 1
	dir, err := os.MkdirTemp("", "lgtm-conflict-")
	if err != nil {
		return nil, 0, fileError(err)
	}
	defer os.RemoveAll(dir)
	names := []string{"ours", "base", "theirs"}
	for i, version := range [][]byte{ours, base, theirs} {
		if err := os.WriteFile(filepath.Join(dir, names[i]), version, 0o600); err != nil {
			return nil, 0, fileError(err)
		}
	}
	out, code, err := gitRun(ctx, c.git, dir, nil, -1, "merge-file", "-p", "--diff3", "--marker-size="+strconv.Itoa(size),
		"-L", "ours", "-L", "base", "-L", "theirs", "ours", "base", "theirs")
	if err != nil || code < 0 || code >= 128 {
		return nil, 0, gitFailed()
	}
	return out, size, nil
}

// markerRun returns the longest run of one marker character at the start of a line.
func markerRun(text []byte) int {
	longest := 0
	for line := range bytes.SplitSeq(text, []byte("\n")) {
		if len(line) == 0 || !strings.ContainsRune("<|=>", rune(line[0])) {
			continue
		}
		run := 0
		for run < len(line) && line[run] == line[0] {
			run++
		}
		longest = max(longest, run)
	}
	return longest
}

// parseMerged splits merged text with markers of size into parts.
func parseMerged(merged []byte, size int) ([]*linkv1.ConflictPart, bool) {
	text := string(merged)
	endsInNewline := strings.HasSuffix(text, "\n")
	text = strings.TrimSuffix(text, "\n")
	var lines []string
	if text != "" || endsInNewline {
		lines = strings.Split(text, "\n")
	}
	marker := func(line string, char byte) bool {
		if len(line) < size || line[:size] != strings.Repeat(string(char), size) {
			return false
		}
		return len(line) == size || line[size] == ' '
	}
	const (
		outside = iota
		inOurs
		inBase
		inTheirs
	)
	var parts []*linkv1.ConflictPart
	var agreed []string
	var block *linkv1.ConflictBlock
	section := outside
	flush := func() {
		if len(agreed) > 0 {
			parts = append(parts, &linkv1.ConflictPart{Part: &linkv1.ConflictPart_Agreed{Agreed: &linkv1.ConflictLines{Lines: agreed}}})
			agreed = nil
		}
	}
	for _, line := range lines {
		switch {
		case section == outside && marker(line, '<'):
			flush()
			block, section = &linkv1.ConflictBlock{}, inOurs
		case section == inOurs && marker(line, '|'):
			section = inBase
		case (section == inOurs || section == inBase) && marker(line, '='):
			section = inTheirs
		case section == inTheirs && marker(line, '>'):
			parts = append(parts, &linkv1.ConflictPart{Part: &linkv1.ConflictPart_Block{Block: block}})
			block, section = nil, outside
		case section == inOurs:
			block.Ours = append(block.Ours, line)
		case section == inBase:
			block.Base = append(block.Base, line)
		case section == inTheirs:
			block.Theirs = append(block.Theirs, line)
		default:
			agreed = append(agreed, line)
		}
	}
	flush()
	return parts, endsInNewline
}

// Resolve writes the result of one choice per block of a conflicted file and stages it, or, with
// mark_only, stages the file as it is. A choice made on another fingerprint is refused.
func (c *Checkout) Resolve(ctx context.Context, request *linkv1.GitResolve) error {
	if err := c.writable(); err != nil {
		return err
	}
	name := request.GetPath()
	if err := c.beneath(name); err != nil {
		return err
	}
	if !request.GetMarkOnly() {
		read, err := c.readConflict(ctx, name)
		if err != nil {
			return err
		}
		if !bytes.Equal(read.fingerprint, request.GetFingerprint()) {
			return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, detailConflict)
		}
		if read.tooLarge {
			return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The conflicted file is too large to show.")
		}
		text, ok := resolveParts(read.parts, request.GetChoices(), read.endsInNewline)
		if !ok {
			return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The choices do not match the conflict.")
		}
		save := func() error { return c.create(name, []byte(text), 0o644) }
		if info, err := c.root.Lstat(name); err == nil {
			if !info.Mode().IsRegular() {
				return notFound()
			}
			current, err := c.root.ReadFile(name)
			if err != nil {
				return fileError(err)
			}
			save = func() error { return c.replace(name, []byte(text), info.Mode().Perm(), current) }
		}
		if err := c.parentExists(name); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
	} else if !slices.Contains(c.conflictedPaths(ctx), name) {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailNotConflict)
	}
	if _, err := c.gitRead(ctx, "--literal-pathspecs", "add", "-A", "--", name); err != nil {
		return gitFailed()
	}
	return nil
}

// resolveParts joins the agreed lines and the chosen side of each block.
func resolveParts(parts []*linkv1.ConflictPart, choices []linkv1.ConflictChoice, endsInNewline bool) (string, bool) {
	var lines []string
	next := 0
	for _, part := range parts {
		if agreed := part.GetAgreed(); agreed != nil {
			lines = append(lines, agreed.GetLines()...)
			continue
		}
		block := part.GetBlock()
		if next >= len(choices) {
			return "", false
		}
		switch choices[next] {
		case linkv1.ConflictChoice_CONFLICT_CHOICE_OURS:
			lines = append(lines, block.GetOurs()...)
		case linkv1.ConflictChoice_CONFLICT_CHOICE_THEIRS:
			lines = append(lines, block.GetTheirs()...)
		case linkv1.ConflictChoice_CONFLICT_CHOICE_BOTH:
			lines = append(append(lines, block.GetOurs()...), block.GetTheirs()...)
		default:
			return "", false
		}
		next++
	}
	if next != len(choices) {
		return "", false
	}
	text := strings.Join(lines, "\n")
	if endsInNewline && len(lines) > 0 {
		text += "\n"
	}
	return text, true
}
