package checkout

import (
	"bytes"
	"context"
	"path"
	"strconv"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// ImportSnapshot reads the same commit as the candidate test definition. A
// staged rename or an edit during the scan cannot change the selected blobs.
func (c *Checkout) ImportSnapshot(ctx context.Context) (*web.RepositoryInventory, error) {
	return c.scanRepository(ctx, true)
}

type scanSource struct {
	checkout *Checkout
	blobs    map[string][]byte
}

func (s scanSource) sample(name string, limit int64) []byte {
	if s.blobs == nil {
		return s.checkout.sampleSource(name, limit)
	}
	b := s.blobs[name]
	if int64(len(b)) > limit || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	return b
}

func (s scanSource) size(name string) int64 {
	if s.blobs != nil {
		return int64(len(s.blobs[name]))
	}
	if info, err := s.checkout.root.Lstat(name); err == nil {
		return info.Size()
	}
	return 1 << 10
}

func importSourceFile(file string) bool {
	return sourceExtensions[strings.ToLower(path.Ext(file))] && !strings.HasPrefix(file, "third_party/") &&
		!strings.Contains("/"+file, "/vendor/") && !strings.Contains("/"+file, "/node_modules/") && !strings.Contains(file, "/gen/") && !strings.Contains(file, ".min.")
}

// List regular files only. Fetch bounded source blobs in a single batch.
// Missing samples use the same partial-count path as oversized working files.
func (s *scanSource) committedPaths(ctx context.Context, head string, limit int) ([]byte, error) {
	if !validObjectName(head) {
		return nil, gitFailed()
	}
	c := s.checkout
	tree, code, err := gitRun(ctx, c.git, c.Path, nil, limit, "--no-replace-objects", "ls-tree", "-rlz", head)
	if err != nil || code != 0 {
		return nil, gitFailed()
	}
	if len(tree) > limit {
		return nil, gitFailed()
	}
	var paths, input bytes.Buffer
	type blob struct {
		name, oid string
		size      int
	}
	var batch []blob
	budget := 32<<20 + countByteBudget
	s.blobs = make(map[string][]byte)
	for record := range strings.SplitSeq(string(tree), "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 {
			return nil, gitFailed()
		}
		if fields[0] != "100644" && fields[0] != "100755" || !assetName(name) {
			continue
		}
		paths.WriteString(name)
		paths.WriteByte(0)
		if name != "go.mod" && !importSourceFile(name) {
			continue
		}
		n, err := strconv.Atoi(fields[3])
		if err != nil || n < 0 || !validObjectName(fields[2]) {
			return nil, gitFailed()
		}
		if n > countFileBytes || n > budget || len(batch) >= 6000+countFileLimit {
			continue
		}
		budget -= n
		batch = append(batch, blob{name, fields[2], n})
		input.WriteString(fields[2] + "\n")
	}
	if len(batch) == 0 {
		return paths.Bytes(), nil
	}
	data, code, err := gitRun(ctx, c.git, c.Path, input.Bytes(), (32<<20)+countByteBudget+len(batch)*100, "--no-replace-objects", "cat-file", "--batch")
	if err != nil || code != 0 {
		return nil, gitFailed()
	}
	for _, file := range batch {
		header, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(header) != file.oid+" blob "+strconv.Itoa(file.size) || len(rest) <= file.size || rest[file.size] != '\n' {
			return nil, gitFailed()
		}
		s.blobs[file.name] = rest[:file.size]
		data = rest[file.size+1:]
	}
	return paths.Bytes(), nil
}
