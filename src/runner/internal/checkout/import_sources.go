package checkout

import (
	"bytes"
	"context"
	"strconv"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// ImportSources visits only requested blobs from the pinned tree. Reading
// resolved object names keeps replacement refs and working edits out of a plan.
func (c *Checkout) ImportSources(ctx context.Context, commit string, names []string, visit func(string, []byte) error) error {
	const maxBatch = 8 << 20
	remaining := 64 << 20
	for {
		size := min(len(names), 256)
		result, err := c.ResolveObjects(ctx, &link.ResolveObjects{Commit: commit, Paths: names[:size]})
		if err != nil {
			return err
		}
		if size == 0 {
			return nil
		}
		var input bytes.Buffer
		for _, id := range result.Objects {
			if !validObjectName(id) {
				return notFound()
			}
			input.WriteString(id + "\n")
		}
		data, code, err := gitRun(ctx, c.git, c.Path, input.Bytes(), min(remaining, maxBatch), "--no-replace-objects", "cat-file", "--batch")
		if code != 0 || err != nil {
			return gitFailed()
		}
		remaining -= len(data)
		for i, id := range result.Objects {
			header, rest, ok := bytes.Cut(data, []byte{'\n'})
			length, found := strings.CutPrefix(string(header), id+" blob ")
			n, err := strconv.Atoi(length)
			if !ok || !found || err != nil || n < 0 || len(rest) <= n || rest[n] != '\n' {
				return gitFailed()
			}
			if err := visit(names[i], rest[:n]); err != nil {
				return err
			}
			data = rest[n+1:]
		}
		if len(data) != 0 {
			return gitFailed()
		}
		names = names[size:]
		if len(names) == 0 {
			return nil
		}
	}
}

// ImportFiles resolves literal names to regular files in a pinned commit.
// It never follows links or opens file bodies, even for large drawings.
func (c *Checkout) ImportFiles(ctx context.Context, commit string, paths []string) (map[string]string, bool) {
	if _, err := c.ResolveObjects(ctx, &link.ResolveObjects{Commit: commit}); err != nil {
		return nil, false
	}
	objects, ok := c.treeObjects(ctx, commit, paths, map[string]bool{})
	if !ok {
		return nil, false
	}
	for _, path := range paths {
		if objects[path] == "" {
			return nil, false
		}
	}
	return objects, true
}
