package runner

import (
	"os"
	"path/filepath"
	"testing"
)

// Issue 1734. Every folder above the guard journal is owned by the user of the service or by the
// superuser, and no other account can change it. A folder that another account can write lets that
// account rename the journal's folder and put a record of its own in its place.
func TestGuardJournalChecksEveryFolderAbove(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	stateDir := filepath.Join(root, "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal("create the state folder of the fixture")
	}
	journal := filepath.Join(stateDir, "runner", "start.json")
	lease, err := openGuardLease(journal, true)
	if err != nil {
		t.Fatalf("a private chain of folders was refused: %v", err)
	}
	_ = lease.Close()

	for _, exposed := range []struct {
		name   string
		folder string
	}{
		{"state folder", stateDir},
		{"folder above the state folder", root},
	} {
		t.Run(exposed.name, func(t *testing.T) {
			// Serial. Each case changes permissions above the same journal.
			// The mode is set here, after the umask, so that the group and others can write.
			if err := os.Chmod(exposed.folder, 0o777); err != nil {
				t.Fatal("expose the folder of the fixture")
			}
			defer func() { _ = os.Chmod(exposed.folder, 0o700) }()
			if lease, err := openGuardLease(journal, false); err == nil {
				_ = lease.Close()
				t.Errorf("the guard journal opened below a %s that other accounts can write", exposed.name)
			}
		})
	}
}
