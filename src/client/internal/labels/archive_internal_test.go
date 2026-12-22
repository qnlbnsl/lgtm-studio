package labels

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheCopyIntoTheArchiveNeverOverwrites holds the copy path of a move across file systems: an
// existing archive entry is not replaced, and no temporary file is left (narrow look at the scratch
// sweep, issue 2033).
func TestTheCopyIntoTheArchiveNeverOverwrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "draft.txt")
	if err := os.WriteFile(target, []byte("archived first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyInto(target, strings.NewReader("a second draft\n"), info); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("the copy onto an archive entry gave %v, want fs.ErrExist", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "archived first\n" {
		t.Fatalf("the archive entry was overwritten with %q", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("the refused copy left %d entries", len(entries))
	}
	fresh := filepath.Join(dir, "other.txt")
	if err := copyInto(fresh, strings.NewReader("new\n"), info); err != nil {
		t.Fatalf("the copy to a free place gave %v", err)
	}
}
