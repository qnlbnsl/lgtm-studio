package debuglog

import (
	"os"
	"path/filepath"
	"testing"
)

// The deployment shares the database password with the database container by group,
// so screening must accept a group-readable file that ReadCredential refuses.
func TestReadMaskValueAcceptsSharedGroupReadableFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "postgres.password")
	if err := os.WriteFile(path, []byte("shared-db-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Set the mode explicitly: WriteFile is subject to the process umask.
	if err := os.Chmod(path, 0o440); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o440 {
		t.Fatalf("fixture mode = %v, %v; want 0440", info.Mode().Perm(), err)
	}
	// The deployed file belongs to another user. Only a privileged run can build that.
	if os.Geteuid() == 0 {
		if err := os.Chown(path, 70, os.Getegid()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadCredential(path); err == nil {
		t.Fatal("ReadCredential accepted a group-readable file")
	}
	got, err := ReadMaskValue(path)
	if err != nil || got != "shared-db-password" {
		t.Fatalf("ReadMaskValue = %q, %v", got, err)
	}
}

func TestReadMaskValueRefusesLinksAndEmptyFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMaskValue(link); err == nil {
		t.Fatal("ReadMaskValue followed a symbolic link")
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMaskValue(empty); err == nil {
		t.Fatal("ReadMaskValue accepted an empty file")
	}
}
