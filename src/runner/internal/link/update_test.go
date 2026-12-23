package link

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

func TestServerSelectedArtifactIsInstalledAtomically(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "client")
	if err := os.WriteFile(path, []byte("original"), 0750); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	client := managedRunner{path: path, file: info}
	next := []byte("server release")
	sum := sha256.Sum256(next)
	if err = client.replace(bytes.NewReader(next[:4]), sum[:]); err == nil {
		t.Fatal("accepted a truncated download")
	}
	prior, err := os.ReadFile(path)
	if err != nil || string(prior) != "original" {
		t.Fatal("failed download changed the running version")
	}
	if err = client.replace(bytes.NewReader(next), sum[:]); err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(path)
	if err != nil || newInfo.Mode().Perm() != info.Mode().Perm() {
		t.Fatal("lost the executable permissions")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, next) {
		t.Fatal("installed the wrong release")
	}
	if err = client.replace(bytes.NewReader(next), sum[:]); err == nil {
		t.Fatal("a stale updater replaced the new binary")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("left a staging artifact")
	}
}
