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

var errArchiveSize = errors.New("unpacked tool exceeds the size limit")

func (i *installation) checkSize(limit int64) error {
	left := limit
	err := filepath.WalkDir(i.stage, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := i.ctx.Err(); err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			left -= info.Size()
			if left < 0 {
				return errArchiveSize
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errArchiveSize) && i.ctx.Err() == nil {
		return errors.New("cannot measure the unpacked tool")
	}
	return err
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
	for {
		if err := i.ctx.Err(); err != nil {
			return err
		}
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("cannot read the tool archive")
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
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			err = i.writeFile(root, name, h.FileInfo().Mode(), h.Size, reader)
		case tar.TypeSymlink:
			err = archiveLink(root, name, h.Linkname, false)
		case tar.TypeLink:
			var target string
			target, err = archivePath(h.Linkname, strip)
			if err == nil {
				err = archiveLink(root, name, target, true)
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
	for _, entry := range z.File {
		name, err := archivePath(entry.Name, strip)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		if entry.FileInfo().IsDir() {
			if err := root.MkdirAll(name, 0o755); err != nil {
				return errors.New("cannot create a tool archive folder")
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
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return errors.New("cannot create a tool archive folder")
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

func archiveLink(root *os.Root, name, target string, hard bool) error {
	if target == "" || path.IsAbs(target) || !hard && !filepath.IsLocal(path.Join(path.Dir(name), target)) {
		return errors.New("tool archive link escapes its folder")
	}
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return errors.New("cannot create a tool archive folder")
	}
	var err error
	if hard {
		err = root.Link(target, name)
	} else {
		err = root.Symlink(target, name)
	}
	if err != nil {
		return errors.New("cannot create a tool archive link")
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
