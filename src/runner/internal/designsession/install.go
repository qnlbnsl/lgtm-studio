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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

const workerName = "openpencil-worker.mjs"

var drawingFiles = []string{
	workerName, "ui-worker.mjs", "ui-check.mjs", "canvaskit.wasm", "harfbuzz.wasm", "taffy.wasm",
	"assets/InterVariable.ttf", "assets/InterVariable-Italic.ttf", "assets/Inter-SemiBold.ttf",
	"assets/CaveatVariable.woff2", "assets/NotoNaskhArabic-Regular.ttf", "assets/OpenPencilEmojiMetrics-Regular.ttf",
}

func validateBundle(dir string, private bool) error {
	assets, err := os.Lstat(filepath.Join(dir, "assets"))
	if err != nil || !assets.IsDir() || private && assets.Mode().Perm()&0077 != 0 {
		return fs.ErrInvalid
	}
	for _, name := range drawingFiles {
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || private && info.Mode().Perm()&0077 != 0 {
			return fs.ErrInvalid
		}
	}
	return nil
}

// The editor and the drawing worker share a runtime. Some versions that
// can start an editing session lack the Zstandard streams used by .fig files.
func probeDrawingNode(ctx context.Context, node, scratch string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	const probe = `const z = require("node:zlib");
if (!z.createZstdCompress || !z.zstdCompressSync || !z.zstdDecompressSync) process.exit(1)`
	cmd := exec.CommandContext(ctx, node, "--permission", "--disallow-code-generation-from-strings", "-e", probe)
	cmd.Dir, cmd.Env = scratch, []string{"HOME=" + scratch}
	cmd.WaitDelay = 100 * time.Millisecond
	if cmd.Run() != nil {
		return ErrUnsupported
	}
	return nil
}

// Desktop releases carry Node beside the runner, outside the user's PATH.
// Apply the same trust rules to that binary as to a system installation.
func drawingRuntime(ctx context.Context, state, exe string, getenv func(string) string) (string, bool, error) {
	companion := filepath.Join(filepath.Dir(exe), "lgtm-ui", "node")
	return devenv.InstalledNode(ctx, []string{"HOME=" + getenv("HOME"), "PATH=" + getenv("PATH")}, state, "22.14.0", companion, probeDrawingNode)
}

// ImportIssue describes a development or runtime limitation that leaves
// ordinary drawing sessions available.
func (m *Manager) ImportIssue() error {
	if len(m.command) < 2 {
		return ErrUnsupported
	}
	return m.importIssue
}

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
	exe, _ := os.Executable()
	node, canImport, err := drawingRuntime(ctx, state, exe, getenv)
	if err != nil {
		return nil, errors.New("OpenPencil needs Node.js 22.14 or later with Zstandard support for interface imports.")
	}
	if worker == "" {
		worker, err = install(state, archive)
		if err != nil {
			return nil, errors.New("The runner could not install the complete OpenPencil bundle.")
		}
	}
	// Node checks the real path, and a folder on macOS can stand behind a link.
	worker, err = filepath.EvalSymlinks(worker)
	if err != nil {
		return nil, errors.New("The OpenPencil worker is unavailable.")
	}
	editor := New([]string{node, "--permission", "--allow-fs-read=" + filepath.Dir(worker), "--disallow-code-generation-from-strings", worker})
	if !canImport {
		editor.importIssue = errors.New("Drawing imports need Node.js with Zstandard support. Use Node.js 24 or later.")
	} else if validateBundle(filepath.Dir(worker), false) != nil {
		editor.importIssue = errors.New("Drawing imports need the complete OpenPencil bundle with ui-worker.mjs and ui-check.mjs.")
	}
	return editor, nil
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
	if validateBundle(dir, true) != nil {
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
	return validateBundle(stage, true)
}
