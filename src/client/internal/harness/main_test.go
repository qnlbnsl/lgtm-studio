package harness

import (
	"os"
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
func TestMain(m *testing.M) {
	syscall.Umask(0o022)
	loadAccounts = func() accountBook { return accountBook{} }
	os.Exit(m.Run())
}
