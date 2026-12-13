package testruns

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Bound compressed output while writing, including any buffered trailer.
type mutationBuffer struct{ bytes.Buffer }

func (b *mutationBuffer) Write(data []byte) (int, error) {
	if len(data) > (32<<20)-b.Len() {
		return 0, errSourceMismatch
	}
	return b.Buffer.Write(data)
}

// Each variant starts from the same held tarball. Never extract or execute
// repository files on the server. Preserve modes, symlinks and directories.
func mutationArchive(archive []byte, name string, source []byte, edit mutationEdit) ([]byte, error) {
	input, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer input.Close()
	// Bound the metadata too, independently of archiveFiles' payload limit.
	bounded := &io.LimitedReader{R: input, N: 128 << 20}
	reader := tar.NewReader(bounded)
	var result mutationBuffer
	compressed := gzip.NewWriter(&result)
	writer := tar.NewWriter(compressed)
	changed := false
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		var content io.Reader = reader
		if strings.TrimPrefix(h.Name, "./") == name {
			if changed || h.Typeflag != tar.TypeReg || h.Size != int64(len(source)) ||
				edit.offset < 0 || edit.offset > len(source) || !bytes.HasPrefix(source[edit.offset:], []byte(edit.from)) {
				return nil, errSourceMismatch
			}
			actual, err := io.ReadAll(reader)
			if err != nil || !bytes.Equal(actual, source) {
				return nil, errSourceMismatch
			}
			changed = true
			h.Size += int64(len(edit.to) - len(edit.from))
			content = io.MultiReader(bytes.NewReader(source[:edit.offset]),
				strings.NewReader(edit.to), bytes.NewReader(source[edit.offset+len(edit.from):]))
		}
		if err := writer.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := io.Copy(writer, content); err != nil {
			return nil, err
		}
	}
	if !changed || bounded.N <= 0 {
		return nil, errSourceMismatch
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if err := compressed.Close(); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

// The source and its jobs are committed together. Derive a private cache
// key for this variant, so the upload cannot reuse a client-supplied tree.
func storeMutationSource(ctx context.Context, tx *store.Tx, id string, data []byte) (string, []byte, error) {
	digest := sha256.Sum256(data)
	key := sha256.Sum256(append([]byte("mutation:"+id), digest[:]...))
	tree := hex.EncodeToString(key[:])
	if _, err := tx.Exec(ctx, `INSERT INTO test_sources (tree_id, upload_id, size_bytes, sha256) VALUES ($1, $2, $3, $4)`,
		tree, id, len(data), digest[:]); err != nil {
		return "", nil, err
	}
	for i, chunk := 0, 0; i < len(data); i, chunk = i+chunkBytes, chunk+1 {
		if _, err := tx.Exec(ctx, `INSERT INTO test_source_chunks (upload_id, number, data) VALUES ($1, $2, $3)`,
			id, chunk, data[i:min(i+chunkBytes, len(data))]); err != nil {
			return "", nil, err
		}
	}
	return tree, digest[:], nil
}
