package testrun

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The limits of a source (rules 18 and 21).
const (
	sourceLimit      = 256 << 20
	sourceCacheLimit = 2 << 30
	// unpackedLimit bounds the files of one source, so that a small archive cannot fill the disk.
	unpackedLimit = 8 << 30
)

var (
	treeIDPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	// ErrSourceUnavailable says that the source of a job could not be fetched or did not match.
	ErrSourceUnavailable = errors.New("testrun: the source is unavailable")
	errUnsafeArchive     = errors.New("testrun: the source holds an entry that leaves its folder")
)

// Fetch writes the packed source of a job, as GetTestSource sends it, to w. The runner checks the
// byte count and the SHA-256 against the job's command.
type Fetch func(ctx context.Context, jobID, treeID string, w io.Writer) error

// sourceCache keeps fetched sources by tree, up to 2 GiB, and removes the least recently used one
// first (rule 21).
type sourceCache struct {
	dir   string
	limit int64
	fetch Fetch
}

func (c *sourceCache) path(treeID string) string { return filepath.Join(c.dir, treeID+".tar.gz") }

// get returns the path of the source of a tree, fetching it when the cache does not hold it.
func (c *sourceCache) get(ctx context.Context, jobID, treeID string, size uint64, digest []byte) (string, error) {
	if !treeIDPattern.MatchString(treeID) || size == 0 || size > sourceLimit || len(digest) != sha256.Size {
		return "", fmt.Errorf("%w: the job names no valid source", ErrSourceUnavailable)
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return "", err
	}
	target := c.path(treeID)
	if held, err := fileMatches(target, size, digest); err == nil && held {
		now := time.Now()
		_ = os.Chtimes(target, now, now)
		return target, nil
	}
	if c.fetch == nil {
		return "", fmt.Errorf("%w: this runner cannot fetch sources", ErrSourceUnavailable)
	}
	var fetchErr error
	for range fetchTries {
		temp, err := c.fetchOnce(ctx, jobID, treeID, size, digest)
		if err == nil {
			if err := os.Rename(temp, target); err != nil {
				_ = os.Remove(temp)
				return "", err
			}
			c.evict(target)
			return target, nil
		}
		fetchErr = err
		if ctx.Err() != nil || !errors.Is(err, errFetchBroke) {
			break
		}
	}
	return "", fetchErr
}

// fetchTries is how often a runner fetches a source whose stream broke.
const fetchTries = 3

// fetchLimit bounds one fetch of a source.
const fetchLimit = 10 * time.Minute

var errFetchBroke = errors.New("testrun: the fetch of the source broke")

// fetchOnce fetches a source into a temporary file of the cache and checks it.
func (c *sourceCache) fetchOnce(ctx context.Context, jobID, treeID string, size uint64, digest []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchLimit)
	defer cancel()
	temp, err := os.CreateTemp(c.dir, "fetch-*.part")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(temp.Name())
		}
	}()
	hash := sha256.New()
	writer := &limitedWriter{w: io.MultiWriter(temp, hash), left: int64(size)}
	fetchErr := c.fetch(ctx, jobID, treeID, writer)
	closeErr := temp.Close()
	switch {
	case fetchErr != nil:
		return "", fmt.Errorf("%w: %w: %w", ErrSourceUnavailable, errFetchBroke, fetchErr)
	case closeErr != nil:
		return "", closeErr
	case writer.over || writer.left != 0:
		return "", fmt.Errorf("%w: the source does not have %d bytes", ErrSourceUnavailable, size)
	case !bytes.Equal(hash.Sum(nil), digest):
		return "", fmt.Errorf("%w: the SHA-256 of the source does not match", ErrSourceUnavailable)
	}
	keep = true
	return temp.Name(), nil
}

// evict removes the least recently used sources until the cache holds at most its limit. It keeps
// the source that the job uses.
func (c *sourceCache) evict(keep string) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type held struct {
		path string
		size int64
		used time.Time
	}
	var all []held
	var total int64
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".tar.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		all = append(all, held{filepath.Join(c.dir, entry.Name()), info.Size(), info.ModTime()})
		total += info.Size()
	}
	slices.SortFunc(all, func(a, b held) int { return a.used.Compare(b.used) })
	for _, h := range all {
		if total <= c.limit {
			return
		}
		if h.path == keep {
			continue
		}
		if os.Remove(h.path) == nil {
			total -= h.size
		}
	}
}

func fileMatches(path string, size uint64, digest []byte) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || uint64(info.Size()) != size {
		return false, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return false, err
	}
	return bytes.Equal(hash.Sum(nil), digest), nil
}

type limitedWriter struct {
	w    io.Writer
	left int64
	over bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.left {
		l.over = true
		return 0, fmt.Errorf("%w: the source is larger than announced", ErrSourceUnavailable)
	}
	n, err := l.w.Write(p)
	l.left -= int64(n)
	return n, err
}

// unpack writes the files of a packed source into dir, which must be empty. Every entry stays
// inside dir: an entry with an absolute path, a step up, or a parent that is a link is refused.
func unpack(archive, dir string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	defer zipped.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	reader := tar.NewReader(zipped)
	links := make(map[string]bool)
	var written int64
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "." {
			continue
		}
		target, err := filepath.Localize(name)
		if err != nil {
			return fmt.Errorf("%w: %q", errUnsafeArchive, header.Name)
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if links[parent] {
				return fmt.Errorf("%w: %q", errUnsafeArchive, header.Name)
			}
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			written += header.Size
			if written > unpackedLimit {
				return fmt.Errorf("%w: the files of the source are too large", ErrSourceUnavailable)
			}
			if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			mode := os.FileMode(0o600)
			if header.Mode&0o111 != 0 {
				mode = 0o700
			}
			out, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, io.LimitReader(reader, header.Size))
			if err := errors.Join(copyErr, out.Close()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			if err := root.Symlink(header.Linkname, target); err != nil {
				return err
			}
			links[name] = true
		default:
			// A source is a Git tree, which holds folders, files and links only. A submodule is not in it.
		}
	}
}
