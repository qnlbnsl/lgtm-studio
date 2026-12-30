package designsession

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

const workerName = "openpencil-worker.mjs"

// Open runs once while the runner holds its exclusive state folder lock.
// A plain development build has no archive. The override also accepts a
// standalone executable, so a developer can instrument the worker protocol.
func Open(ctx context.Context, state string, getenv func(string) string) (*Manager, error) {
	worker := getenv("LGTM_OPENPENCIL_WORKER")
	if worker != "" {
		info, err := os.Stat(worker)
		if !filepath.IsAbs(worker) || err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("The OpenPencil worker is unavailable.")
		}
		if filepath.Ext(worker) != ".mjs" {
			if runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
				return nil, errors.New("The OpenPencil worker is not executable.")
			}
			return New([]string{worker}), nil
		}
	} else if len(archive) == 0 {
		return nil, nil
	}
	node, err := devenv.InstalledNode(ctx, []string{"HOME=" + getenv("HOME"), "PATH=" + getenv("PATH")}, state, "22.14.0")
	if err != nil {
		return nil, errors.New("OpenPencil needs Node.js 22.14 or later. Studio will use the server editor.")
	}
	if worker == "" {
		worker, err = install(state, archive)
		if err != nil {
			return nil, errors.New("The runner could not install OpenPencil. Studio will use the server editor.")
		}
	}
	// Node checks the real path, and a folder on macOS can stand behind a link.
	worker, err = filepath.EvalSymlinks(worker)
	if err != nil {
		return nil, errors.New("The OpenPencil worker is unavailable.")
	}
	return New([]string{node, "--permission", "--allow-fs-read=" + filepath.Dir(worker), "--disallow-code-generation-from-strings", worker}), nil
}

func privateDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0077 == 0
}

func install(state string, data []byte) (string, error) {
	root := filepath.Join(state, "openpencil")
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if !privateDir(root) {
		return "", fs.ErrPermission
	}
	sum := sha256.Sum256(data)
	version := hex.EncodeToString(sum[:])
	dir := filepath.Join(root, version)
	worker := filepath.Join(dir, workerName)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		stage, err := os.MkdirTemp(root, ".unpack-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(stage)
		if err := extract(stage, data); err != nil {
			return "", err
		}
		if err := os.Rename(stage, dir); err != nil {
			return "", err
		}
	}
	if !privateDir(dir) {
		return "", fs.ErrPermission
	}
	if info, err := os.Lstat(worker); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", fs.ErrInvalid
	}
	// No process from an earlier version can hold a slot under this lock.
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		name := e.Name()
		digest, err := hex.DecodeString(name)
		if e.IsDir() && name != version && (strings.HasPrefix(name, ".unpack-") || err == nil && len(digest) == sha256.Size) {
			if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
				return "", err
			}
		}
	}
	return worker, nil
}

func extract(stage string, data []byte) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
			return fs.ErrInvalid
		}
		path := filepath.Join(stage, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.Mkdir(path, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, r)
			if err := errors.Join(copyErr, f.Close()); err != nil {
				return err
			}
		default:
			return fs.ErrInvalid
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return err
	}
	info, err := os.Stat(filepath.Join(stage, workerName))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return fs.ErrInvalid
	}
	return nil
}
