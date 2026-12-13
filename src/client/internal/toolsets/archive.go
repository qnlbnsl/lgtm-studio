package toolsets

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const archiveEntryLimit = 100_000

var (
	errArchiveSize    = errors.New("unpacked tool exceeds the size limit")
	errArchiveEntries = errors.New("unpacked tool exceeds the entry limit")
	errArchiveLink    = errors.New("tool archive link escapes its folder")
)

func (i *installation) maxEntries() int {
	if i.entryLimit > 0 {
		return i.entryLimit
	}
	return archiveEntryLimit
}

func (i *installation) countEntry() error {
	i.entries++
	if i.entries > i.maxEntries() {
		return errArchiveEntries
	}
	return nil
}

// checkSize also checks the tree created by tools such as uv and rustup,
// which perform their own extraction.
func (i *installation) checkSize(limit int64) error {
	root, err := os.OpenRoot(i.stage)
	if err != nil {
		return errors.New("cannot open the unpacked tool")
	}
	defer root.Close()
	entries := 0
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return errors.New("cannot inspect the unpacked tool")
		}
		if err := i.ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if filepath.Join(i.stage, name) == i.work {
			return fs.SkipDir
		}
		entries++
		if entries > i.maxEntries() {
			return errArchiveEntries
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return checkArchiveLink(root, name)
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return errors.New("cannot inspect the unpacked tool")
			}
			limit -= info.Size()
			if limit < 0 {
				return errArchiveSize
			}
		}
		return nil
	})
}

func (i *installation) unpack(a artifact, dest string, strip bool) error {
	archive := filepath.Join(i.work, assetName(a.url))
	if err := i.download(a, archive); err != nil {
		return err
	}
	defer os.Remove(archive)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return errors.New("cannot prepare the archive destination")
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return errors.New("cannot open the archive destination")
	}
	defer root.Close()
	if strings.HasSuffix(archive, ".zip") {
		return i.unzip(archive, root, strip)
	}
	return i.untar(archive, root, strip)
}

func archivePath(name string, strip bool) (string, error) {
	name = path.Clean(name)
	if name == "." {
		return "", nil
	}
	if !filepath.IsLocal(name) {
		return "", errors.New("tool archive entry escapes its folder")
	}
	if strip {
		_, name, _ = strings.Cut(name, "/")
	}
	return name, nil
}

func (i *installation) untar(archive string, root *os.Root, strip bool) error {
	f, err := os.Open(archive)
	if err != nil {
		return errors.New("cannot open the verified tool archive")
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("invalid compressed tool archive")
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	var links []string
	for entries := 0; ; entries++ {
		if err := i.ctx.Err(); err != nil {
			return err
		}
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			// A forward link can acquire more components during extraction.
			for _, name := range links {
				if err := checkArchiveLink(root, name); err != nil {
					return err
				}
			}
			return nil
		}
		if err != nil {
			return errors.New("cannot read the tool archive")
		}
		if entries >= i.maxEntries() {
			return errArchiveEntries
		}
		name, err := archivePath(h.Name, strip)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = i.archiveDirectory(root, name)
		case tar.TypeReg:
			err = i.writeFile(root, name, h.FileInfo().Mode(), h.Size, reader)
		case tar.TypeSymlink:
			err = i.archiveLink(root, name, h.Linkname, false)
			links = append(links, name)
		case tar.TypeLink:
			var target string
			target, err = archivePath(h.Linkname, strip)
			if err == nil {
				err = i.archiveLink(root, name, target, true)
			}
		default:
			return errors.New("unsupported entry in the tool archive")
		}
		if err != nil {
			return err
		}
	}
}

func (i *installation) unzip(archive string, root *os.Root, strip bool) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return errors.New("invalid compressed tool archive")
	}
	defer z.Close()
	if len(z.File) > i.maxEntries() {
		return errArchiveEntries
	}
	for _, entry := range z.File {
		if err := i.ctx.Err(); err != nil {
			return err
		}
		name, err := archivePath(entry.Name, strip)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		if entry.FileInfo().IsDir() {
			if err := i.archiveDirectory(root, name); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() {
			return errors.New("unsupported entry in the tool archive")
		}
		if entry.UncompressedSize64 > uint64(i.unpackLeft) {
			return errArchiveSize
		}
		reader, err := entry.Open()
		if err != nil {
			return errors.New("cannot open a tool archive entry")
		}
		err = i.writeFile(root, name, entry.Mode(), int64(entry.UncompressedSize64), reader)
		reader.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (i *installation) writeFile(root *os.Root, name string, mode fs.FileMode, size int64, r io.Reader) error {
	if size < 0 || size > i.unpackLeft {
		return errArchiveSize
	}
	if err := i.archiveDirectory(root, filepath.Dir(name)); err != nil {
		return err
	}
	if err := i.countEntry(); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644|(mode&0o111))
	if err != nil {
		return errors.New("cannot create a tool archive file")
	}
	n, err := io.Copy(f, io.LimitReader(cancelReader{i, r}, size+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n != size {
		return errors.New("cannot unpack a complete tool archive file")
	}
	i.unpackLeft -= n
	return nil
}

func (i *installation) archiveDirectory(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	info, err := root.Stat(name)
	if err == nil && info.IsDir() {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return errors.New("cannot open a tool archive folder")
	}
	if err := i.archiveDirectory(root, filepath.Dir(name)); err != nil {
		return err
	}
	if err := i.countEntry(); err != nil {
		return err
	}
	if err := root.Mkdir(name, 0o755); err != nil {
		return errors.New("cannot create a tool archive folder")
	}
	return nil
}

func (i *installation) archiveLink(root *os.Root, name, target string, hard bool) error {
	if target == "" || filepath.IsAbs(target) {
		return errArchiveLink
	}
	if err := i.archiveDirectory(root, filepath.Dir(name)); err != nil {
		return err
	}
	if err := i.countEntry(); err != nil {
		return err
	}
	if hard {
		info, err := root.Lstat(target)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("tool archive hard link needs a regular file inside its folder")
		}
		if err := root.Link(target, name); err != nil {
			return errors.New("cannot create a tool archive link")
		}
		return nil
	}
	if err := root.Symlink(target, name); err != nil {
		return errors.New("cannot create a tool archive link")
	}
	return checkArchiveLink(root, name)
}

// Resolve each component before interpreting any following parent components.
// Keep missing components so archives may contain forward links, and check
// the links again when extraction is complete.
func checkArchiveLink(root *os.Root, name string) error {
	pending := strings.Split(filepath.ToSlash(name), "/")
	var resolved []string
	hops := 0
	for len(pending) > 0 {
		component := pending[0]
		pending = pending[1:]
		switch component {
		case "", ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return errArchiveLink
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		resolved = append(resolved, component)
		current := filepath.Join(resolved...)
		info, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return errors.New("cannot resolve a tool archive link")
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		target, err := root.Readlink(current)
		hops++
		if err != nil || hops > 40 {
			return errors.New("cannot resolve a tool archive link")
		}
		if filepath.IsAbs(target) {
			return errArchiveLink
		}
		resolved = resolved[:len(resolved)-1]
		pending = append(strings.Split(filepath.ToSlash(target), "/"), pending...)
	}
	return nil
}

type cancelReader struct {
	i *installation
	r io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.i.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (i *installation) measureGzip(archive string) error {
	f, err := os.Open(archive)
	if err != nil {
		return errors.New("cannot open the verified tool archive")
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("invalid compressed tool archive")
	}
	defer gz.Close()
	size, err := io.Copy(io.Discard, io.LimitReader(cancelReader{i, gz}, i.unpackLeft+1))
	if err != nil {
		return errors.New("cannot read the compressed tool archive")
	}
	if size > i.unpackLeft {
		return errArchiveSize
	}
	i.unpackLeft -= size
	return nil
}
