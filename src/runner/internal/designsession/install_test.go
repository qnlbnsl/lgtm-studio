package designsession

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv/devtest"
)

func bundle(t *testing.T, name, body string) []byte {
	return testBundle(t, map[string]string{name: body})
}

func syntheticWorkers() map[string]string {
	data := map[string]string{}
	for _, name := range drawingFiles {
		data[name] = "content"
	}
	return data
}

func testBundle(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzipWriter := gzip.NewWriter(&buf)
	w := tar.NewWriter(gzipWriter)
	if err := w.WriteHeader(&tar.Header{Name: "assets/", Typeflag: tar.TypeDir, Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0777}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallWorker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := syntheticWorkers()
	files[workerName] = "one"
	first := testBundle(t, files)
	path, err := install(dir, first)
	if err != nil || path != filepath.Join(dir, "openpencil", fmt.Sprintf("%x", sha256.Sum256(first)), workerName) {
		t.Fatal(path, err)
	}
	for _, name := range []string{path, filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal(name, info, err)
		}
	}
	info, _ := os.Stat(path)
	again, err := install(dir, first)
	after, _ := os.Stat(again)
	if err != nil || !os.SameFile(info, after) {
		t.Fatal("worker unpacked twice", err)
	}
	for _, broken := range [][]byte{first[:len(first)/2], bundle(t, "../outside", "bad"), bundle(t, "other", "bad")} {
		if _, err := install(dir, broken); err == nil {
			t.Fatal("accepted broken archive")
		}
	}
	if got, err := os.ReadDir(filepath.Join(dir, "openpencil")); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	files[workerName] = "two"
	next, err := install(dir, testBundle(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(next); err != nil || string(body) != "two" {
		t.Fatal(string(body), err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("obsolete worker remains")
	}
}

func TestUnavailableNodeDisablesEditor(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	worker := filepath.Join(dir, workerName)
	if err := os.WriteFile(worker, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	// Stop discovery before any system installation can answer.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	editor, err := Open(ctx, dir, func(key string) string {
		if key == "LGTM_OPENPENCIL_WORKER" {
			return worker
		}
		return ""
	})
	if editor != nil || err == nil || !strings.Contains(err.Error(), "Node.js") {
		t.Fatal(editor, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "openpencil")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestEmbeddedWorker(t *testing.T) {
	t.Parallel()
	if len(archive) == 0 {
		t.Skip("Build with the openpencil tag and worker archive.")
	}
	state := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(t.TempDir(), state); err != nil {
		t.Fatal(err)
	}
	editor, err := Open(t.Context(), state, func(key string) string {
		if key == "LGTM_OPENPENCIL_WORKER" {
			return ""
		}
		return os.Getenv(key)
	})
	if err != nil || editor == nil {
		t.Fatal(err)
	}
	defer editor.Close()
	if err := editor.ImportIssue(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	result, updated, err := editor.Call(t.Context(), "drawing", data, "A", "list_pages", nil, nil)
	if err != nil || updated != nil || !bytes.Contains(result, []byte("Components")) {
		t.Fatal(string(result), err)
	}
}

func TestDrawingBundleNeedsBothWorkers(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ui-check.mjs", "ui-worker.mjs", "canvaskit.wasm", "assets/InterVariable.ttf"} {
		t.Run(name, func(t *testing.T) {
			state := t.TempDir()
			files := syntheticWorkers()
			full := testBundle(t, files)
			delete(files, name)
			if _, err := install(state, testBundle(t, files)); err == nil {
				t.Fatal("incomplete archive accepted")
			}
			worker, err := install(state, full)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(filepath.Dir(worker), name), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = install(state, full); err == nil {
				t.Fatal("damaged cached file accepted")
			}
		})
	}
}

// A desktop can have no node on PATH. A service can have an older
// installation first, or only one able to run ordinary editing tools.
func TestDrawingRuntime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses the Linux guest")
	}
	home := devtest.ToolDir(t)
	exe := filepath.Join(home, "bin", "runner")
	bundled := filepath.Join(home, "bin", "lgtm-ui")
	system := filepath.Join(home, "tools", "bin")
	write := func(dir, version, probe string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "node"), []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo "+version+"; else "+probe+"; fi\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want, path string) {
		t.Helper()
		got, ok, err := drawingRuntime(t.Context(), t.TempDir(), exe, func(k string) string {
			if k == "PATH" {
				return path
			}
			return home
		})
		if err != nil || !ok || got != filepath.Join(want, "node") {
			t.Fatalf("selected %q %v %v", got, ok, err)
		}
	}
	write(bundled, "v26.13.0", "printf ok")
	check(bundled, "")
	write(system, "v24.20.0", "printf ok")
	check(bundled, system)
	write(bundled, "v22.14.0", "exit 1")
	check(system, system)
	// Probe all trusted sources before settling for an editor-only runtime.
	old := filepath.Join(home, "legacy", "bin")
	write(old, "v23.7.0", "exit 1")
	check(system, old+string(os.PathListSeparator)+system)
}
