package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The tests of this file close the findings of issue 1644 that belong to the state folder.

func TestPathsOfNilFolder(t *testing.T) {
	t.Parallel()
	var none *Folder
	if got := none.Paths(); got != (Paths{}) {
		t.Errorf("Paths on a nil Folder = %+v, want no paths", got)
	}
}

func TestWriteRefusesLockAndStoreNames(t *testing.T) {
	// Serial. A concurrent fork can inherit the state folder lock under test.
	root := newRoot(t)
	dir := filepath.Join(root, "state")
	f := mustOpen(t, dir)
	defer f.Close()
	before, err := os.Lstat(f.Paths().Lock)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{LockFile, StoreFile} {
		if err := WriteAtomic(dir, name, []byte("x")); !errors.Is(err, ErrBadName) {
			t.Errorf("WriteAtomic(%q): error %v, want ErrBadName", name, err)
		}
		if err := CreateExclusive(dir, name, []byte("x")); !errors.Is(err, ErrBadName) {
			t.Errorf("CreateExclusive(%q): error %v, want ErrBadName", name, err)
		}
	}
	after, err := os.Lstat(f.Paths().Lock)
	if err != nil || !os.SameFile(before, after) {
		t.Error("a write replaced the lock file that the open folder holds")
	}
	if _, err := os.Lstat(f.Paths().Store); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a write placed %s: %v", StoreFile, err)
	}
	noTemps(t, dir)
}

// A file that is in place is reported as placed, also when its temporary name cannot be removed.
func TestCreateReportsPlacedWhenTempStays(t *testing.T) {
	// Serial. This case installs a process-wide state hook.
	if os.Geteuid() == 0 {
		t.Skip("the superuser removes names from a folder without write permission")
	}
	dir := newRoot(t)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	restore := SetCrashHookForTest(func(step string) {
		if step == "placed" {
			// The folder stays readable for its sync and refuses the removal of the temporary name.
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Error("could not make the folder read-only")
			}
		}
	})
	err := CreateExclusive(dir, "k", []byte("K"))
	restore()
	if !errors.Is(err, ErrPlacedNotSynced) {
		t.Errorf("CreateExclusive with a temporary name that stays: error %v, want ErrPlacedNotSynced", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "k")); string(got) != "K" {
		t.Errorf("k holds %q, want K (it was placed)", got)
	}
	if err := RemoveTemps(dir); err != nil {
		t.Fatal(err)
	}
}

// A second client that finds the folder held leaves the files of the holder alone.
func TestOpenKeepsTempsOfTheHolder(t *testing.T) {
	// Serial. A concurrent fork can inherit the state folder lock under test.
	root := newRoot(t)
	dir := filepath.Join(root, "state")
	f := mustOpen(t, dir)
	defer f.Close()
	held := filepath.Join(dir, TempPrefix+"held")
	if err := os.WriteFile(held, []byte("in progress"), 0o600); err != nil {
		t.Fatal(err)
	}
	if g, err := Open(dir); !errors.Is(err, ErrFolderLocked) {
		if err == nil {
			g.Close()
		}
		t.Fatalf("Open of a held folder: error %v, want ErrFolderLocked", err)
	}
	if _, err := os.Lstat(held); err != nil {
		t.Errorf("a refused Open removed the temporary file of the holder: %v", err)
	}
}

func TestOpenRefusesLinkedLock(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	dir := filepath.Join(root, "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, LockFile)); err != nil {
		t.Fatal(err)
	}
	if f, err := Open(dir); err == nil {
		f.Close()
		t.Fatal("Open followed a lock that is a link")
	}
}

// A folder above the state folder may be searchable and not readable, as a shared folder of mode
// 0711 is. Open does not fail on the sync of such a folder.
func TestOpenBelowUnreadableAncestor(t *testing.T) {
	// Serial. A concurrent fork can inherit the state folder lock under test.
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a folder of any mode")
	}
	root := newRoot(t)
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shared, 0o700) })
	service := filepath.Join(shared, "service")
	if err := os.Mkdir(service, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o311); err != nil {
		t.Fatal(err)
	}
	f, err := Open(filepath.Join(service, "state"))
	if err != nil {
		t.Fatalf("Open below a folder that can be searched and not read: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
