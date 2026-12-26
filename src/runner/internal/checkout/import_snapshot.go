package checkout

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os/exec"
	"path"
	"strconv"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// ImportSnapshot reads the same commit as the candidate test definition. A
// staged rename or an edit during the scan cannot change the selected blobs.
func (c *Checkout) ImportSnapshot(ctx context.Context) (*web.RepositoryInventory, error) {
	return c.scanRepository(ctx, true, scanPathBudget)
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
	if !sourceExtensions[strings.ToLower(path.Ext(file))] || strings.HasPrefix(file, "third_party/") ||
		strings.Contains("/"+file, "/vendor/") || strings.Contains("/"+file, "/node_modules/") || strings.Contains(file, "/gen/") || strings.Contains(file, ".min.") {
		return false
	}
	return !importpaths.DocumentationSource(file) || isTestFile(file, nil)
}

// Stream whole NUL-terminated records and check Git's exit even after the
// inventory fills. A path longer than the reader cannot pass assetName.
func (c *Checkout) scanGitRecords(ctx context.Context, visit func([]byte) error, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.git, append(append([]string{}, gitSafety...), args...)...)
	cmd.Dir, cmd.Env = c.Path, gitEnvironment()
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return gitFailed()
	}
	reader := bufio.NewReader(stdout)
	for {
		record, err := reader.ReadSlice(0)
		if err == io.EOF && len(record) == 0 {
			break
		}
		if err == bufio.ErrBufferFull {
			for err == bufio.ErrBufferFull {
				_, err = reader.ReadSlice(0)
			}
			if err == nil {
				continue
			}
		}
		if err != nil || visit(record[:len(record)-1]) != nil {
			cancel()
			_ = cmd.Wait()
			return gitFailed()
		}
	}
	if cmd.Wait() != nil || ctx.Err() != nil {
		return gitFailed()
	}
	return nil
}

// The index callback returns true for paths that need a content sample.
// Missing blobs use the same partial-count path as oversized working files.
func (s *scanSource) indexPaths(ctx context.Context, head string, committed bool, index func(string) bool) error {
	c := s.checkout
	if !committed {
		return c.scanGitRecords(ctx, func(record []byte) error {
			index(string(record))
			return nil
		}, "ls-files", "-z", "--cached")
	}
	if !validObjectName(head) {
		return gitFailed()
	}
	var input bytes.Buffer
	type blob struct {
		name, oid string
		size      int
	}
	var batch []blob
	// Workspace declarations often sort after the last sampled source file.
	// Bound their bytes independently. Lockfiles only need a tracked name.
	const manifestBytes = 8 << 20
	const batchBytes = dependencyByteBudget + countByteBudget + manifestBytes
	sourceBytes, sourceFiles := dependencyByteBudget+countByteBudget, dependencyFileLimit+countFileLimit
	remainingManifests, manifestFiles := manifestBytes, 8192
	s.blobs = make(map[string][]byte)
	err := c.scanGitRecords(ctx, func(record []byte) error {
		meta, raw, ok := bytes.Cut(record, []byte{'\t'})
		fields := strings.Fields(string(meta))
		if !ok || len(fields) != 4 {
			return gitFailed()
		}
		if fields[0] != "100644" && fields[0] != "100755" {
			return nil
		}
		name := string(raw)
		if !index(name) {
			return nil
		}
		n, err := strconv.Atoi(fields[3])
		if err != nil || n < 0 || !validObjectName(fields[2]) {
			return gitFailed()
		}
		budget, limit := &sourceBytes, &sourceFiles
		if packageDeclaration(path.Base(name)) || name == "go.mod" {
			budget, limit = &remainingManifests, &manifestFiles
		}
		if n > countFileBytes || n > *budget || *limit == 0 {
			return nil
		}
		*budget -= n
		*limit -= 1
		batch = append(batch, blob{name, fields[2], n})
		input.WriteString(fields[2] + "\n")
		return nil
	}, "--no-replace-objects", "ls-tree", "-rlz", head)
	if err != nil || len(batch) == 0 {
		return err
	}
	data, code, err := gitRun(ctx, c.git, c.Path, input.Bytes(), batchBytes+len(batch)*100, "--no-replace-objects", "cat-file", "--batch")
	if err != nil || code != 0 {
		return gitFailed()
	}
	for _, file := range batch {
		header, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(header) != file.oid+" blob "+strconv.Itoa(file.size) || len(rest) <= file.size || rest[file.size] != '\n' {
			return gitFailed()
		}
		s.blobs[file.name] = rest[:file.size]
		data = rest[file.size+1:]
	}
	return nil
}
