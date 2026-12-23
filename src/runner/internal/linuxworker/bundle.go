package linuxworker

import (
	"archive/tar"
	"bufio"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"path"
	"strings"
)

const (
	bundleLimit = 1 << 31 // The release job rejects archives at or above this size.
	runnerLimit = 128 << 20
)

var errBundleRunner = errors.New("the packaged Linux worker image does not contain a trusted runner")

// bundledRunner verifies the same bytes it parses. The archive may be
// much larger than the runner, so only the runner is retained in memory.
func bundledRunner(archive, checksum io.Reader) ([]byte, error) {
	want, err := expectedBundleDigest(checksum)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	stream := bufio.NewReaderSize(io.TeeReader(archive, h), 32<<10)
	data, err := readBundleRunner(&io.LimitedReader{R: stream, N: bundleLimit})
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(h.Sum(nil), want) != 1 {
		return nil, errBundleChecksum
	}
	return data, nil
}

func readBundleRunner(stream *io.LimitedReader) ([]byte, error) {
	const block = 512
	target := strings.TrimPrefix(client, "/")
	files := tar.NewReader(stream)
	var data []byte
	for {
		before := stream.N
		header, err := files.Next()
		if err == io.EOF {
			// archive/tar also returns EOF for a missing end marker. The
			// exported image must end with two complete zero blocks.
			if data == nil || before-stream.N < 2*block {
				return nil, errBundleRunner
			}
			break
		}
		if err != nil {
			return nil, errBundleRunner
		}
		name := strings.TrimSuffix(header.Name, "/")
		if name != path.Clean(name) || path.IsAbs(name) || name == ".." ||
			strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\\x00") ||
			strings.HasPrefix(name, target+"/") ||
			strings.HasPrefix(target, name+"/") && header.Typeflag != tar.TypeDir {
			return nil, errBundleRunner
		}
		if header.Typeflag == tar.TypeGNUSparse {
			return nil, errBundleRunner
		}
		for key := range header.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return nil, errBundleRunner
			}
		}
		if name != target {
			// Consume the body here so the next header's byte count
			// includes only padding and the header itself.
			if _, err := io.Copy(io.Discard, files); err != nil {
				return nil, errBundleRunner
			}
			continue
		}
		if data != nil || header.Name != target || header.Typeflag != tar.TypeReg ||
			header.Linkname != "" || header.Uid != 0 || header.Gid != 0 || header.Mode != 0o755 ||
			header.Size <= 0 || header.Size > runnerLimit {
			return nil, errBundleRunner
		}
		data = make([]byte, header.Size)
		if _, err := io.ReadFull(files, data); err != nil {
			return nil, errBundleRunner
		}
	}

	// Hash any additional tar blocking padding. Another archive after the
	// end marker could otherwise hide a second copy of the executable.
	var padding [block]byte
	for {
		_, err := io.ReadFull(stream, padding[:])
		if err == io.EOF && stream.N > 0 {
			return data, nil
		}
		if err != nil || padding != [block]byte{} {
			return nil, errBundleRunner
		}
	}
}
