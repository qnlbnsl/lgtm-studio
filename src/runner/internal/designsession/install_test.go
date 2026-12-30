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
	"strings"
	"testing"
)

func bundle(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzipWriter := gzip.NewWriter(&buf)
	w := tar.NewWriter(gzipWriter)
	if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0777}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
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
	first := bundle(t, workerName, "one")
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
	next, err := install(dir, bundle(t, workerName, "two"))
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
	data, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	result, updated, err := editor.Call(t.Context(), "drawing", data, "A", "list_pages", nil, nil)
	if err != nil || updated != nil || !bytes.Contains(result, []byte("Components")) {
		t.Fatal(string(result), err)
	}
}
