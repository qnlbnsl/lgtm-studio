package toolpath

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
)

// TestMain clears the group's and others' write bits from the creation mask. The scan
// refuses a folder that its group can write (issue 1834), and a host whose mask is 002
// would otherwise create every temporary folder of these tests writable by its group.
// The tests of untrusted folders set their modes explicitly.
//
// It also gives the scan an empty account book, so that no group counts as private unless
// a test says so; the tests of private groups set their own book.
//
// It also puts the temporary folders of these tests below a folder that the scan trusts.
// The scan refuses a folder whose parent holds an entry named .git, and the sandbox of the
// Codex program creates an empty /tmp/.git on the machine as a mount point while it runs.
// The folder comes and goes as those sandboxes start, so the tests avoid /tmp when an
// explicit TMPDIR or the user's runtime folder is available.
func TestMain(m *testing.M) {
	syscall.Umask(0o022)
	loadAccounts = func() accountBook { return accountBook{} }
	root := trustedTempRoot()
	if root != "" {
		os.Setenv("TMPDIR", root)
	}
	code := m.Run()
	if root != "" {
		os.RemoveAll(root)
	}
	os.Exit(code)
}

// trustedTempRoot makes a new private folder below the first candidate parent that the
// scan's policy trusts, and returns its path. The candidates are an explicit TMPDIR, the
// user's runtime folder, the system's temporary folder and the user's cache folder. It
// returns the empty string when no candidate is trusted; the tests then use the system's
// temporary folder and say why they may fail.
func trustedTempRoot() string {
	policy := servicePolicy(runtime.GOOS, "", accountBook{})
	candidates := []string{os.Getenv("TMPDIR"), os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()}
	if cache, err := os.UserCacheDir(); err == nil {
		candidates = append(candidates, cache)
	}
	for _, parent := range candidates {
		if parent == "" {
			continue
		}
		dir, err := os.MkdirTemp(parent, "lgtm-harness-test-")
		if err != nil {
			continue
		}
		if walkTrusted(dir, policy) {
			return dir
		}
		os.Remove(dir)
	}
	fmt.Fprintf(os.Stderr, "no candidate temporary folder (%v) is trusted by the scan, so the tests of trusted folders may fail\n", candidates)
	return ""
}
