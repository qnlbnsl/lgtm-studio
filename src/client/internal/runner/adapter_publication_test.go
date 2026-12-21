package runner

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestAdapterCacheUnfinishedPublication covers finding 3 of the review of the
// macOS guard. An installation renames its entry into place while the entry
// is still writable and changes its mode afterwards. A client that dies
// between the two steps leaves a writable entry at the final name. A start
// must refuse that entry, and the next description must finish or replace it.
func TestAdapterCacheUnfinishedPublication(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("a writable entry with verified members is repaired", func(t *testing.T) {
		t.Parallel()
		f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
		launch := f.installForStart(t)
		entry := filepath.Dir(launch.Program)
		if os.Chmod(entry, 0o700) != nil {
			t.Fatal("could not leave the fixture entry writable at its final name")
		}
		f.requireMissing(t)
		f.describe(t, true)
		f.requireMarker(t)
		if f.fetches != 1 {
			t.Fatalf("the description fetched the archive %d times in all, want one: the members were verified", f.fetches)
		}
		requireReadOnlyAdapterEntry(t, entry)
		f.cached(t)
	})

	t.Run("a writable entry with a changed member is replaced", func(t *testing.T) {
		t.Parallel()
		f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
		launch := f.installForStart(t)
		entry := filepath.Dir(launch.Program)
		changeAdapterFixtureFile(t, f.companionPath(launch), f.companion)
		if os.Chmod(entry, 0o700) != nil {
			t.Fatal("could not leave the fixture entry writable at its final name")
		}
		f.requireMissing(t)
		f.describe(t, true)
		f.requireMarker(t)
		if f.fetches != 2 {
			t.Fatalf("the description fetched the archive %d times in all, want two: the changed member needs a fresh archive", f.fetches)
		}
		requireReadOnlyAdapterEntry(t, entry)
		f.cached(t)
	})
}

func requireReadOnlyAdapterEntry(t *testing.T, entry string) {
	t.Helper()
	var stat unix.Stat_t
	if unix.Lstat(entry, &stat) != nil || stat.Mode&0o7777 != 0o500 {
		t.Fatal("the description did not leave the cache entry read-only")
	}
}
