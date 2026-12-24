package sandbox

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"
)

// Inspect names only, including ignored files. Linux needs a separate mount per
// existing path. Seatbelt also denies matching names created after the scan.
func (p *Plan) protectEnvironment(ctx context.Context, state string, mounts []Row) error {
	hidden := make(map[string]bool, len(p.Hidden))
	for _, path := range p.Hidden {
		hidden[path] = true
	}
	entry := HiddenEntry(state)
	prepared := false
	for _, mount := range mounts {
		err := walkEnvironment(ctx, mount, func(path string) error {
			// Do not create mount points underneath a Personal folder.
			for parent := path; parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
				if hidden[parent] {
					return nil
				}
			}
			if platformKind == KindBubblewrap {
				if !prepared {
					if err := prepareFolder(Folder(state)); err != nil {
						return err
					}
					if err := prepareHiddenEntry(entry); err != nil {
						return err
					}
					prepared = true
				}
				p.bind(path, entry, false)
			}
			hidden[path] = true
			p.Hidden = append(p.Hidden, path)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func walkEnvironment(ctx context.Context, mount Row, hide func(string) error) error {
	source := mount.Source
	if source == "" {
		source = mount.Target
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if mount.File != nil || labels.PrivateEnvironmentName(filepath.Base(mount.Target)) {
			return errors.New("sandbox: invalid environment scan root")
		}
		return nil
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	if mount.File != nil {
		held, err := mount.File.Stat()
		opened, openErr := root.Stat(".")
		if err != nil || openErr != nil || !os.SameFile(opened, held) {
			return errors.New("sandbox: the folder changed before the environment check")
		}
	}
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		// Other work may delete a folder before the scan reads it. A private
		// file that the scan has already seen must not vanish: see below.
		if name != "." && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !labels.PrivateEnvironmentName(d.Name()) {
			return nil
		}
		// Masking one name cannot hide another hard link. Binding over a
		// symbolic link could redirect the mount outside this directory.
		// A known private name that is gone also refuses the start.
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !labels.SingleFile(info) {
			return errors.New("sandbox: an environment file has an unsafe type or another link")
		}
		return hide(filepath.Join(mount.Target, name))
	})
}
