package agents

import (
	"cmp"
	"path/filepath"
	"testing"
	"time"
)

// TestGuardJournalReadDuringReplace checks that a read of the journal never
// fails while another process publishes newer records under the same name.
// The leader reads the journal while the supervisor writes the guarded
// record, and on macOS the read often opened the replaced file.
func TestGuardJournalReadDuringReplace(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "start.json")
	record := guardJournal{Phase: guardPendingLaunch, CheckoutPath: "/checkout", Device: 1, Inode: 1}
	if writeGuardJournal(path, record) != nil {
		t.Fatal("could not write the first journal record")
	}
	stop := make(chan struct{})
	written := make(chan int)
	go func() {
		writes := 0
		for {
			select {
			case <-stop:
				written <- writes
				return
			default:
			}
			record.Inode++
			if writeGuardJournal(path, record) == nil {
				writes++
			}
		}
	}()
	reads, failures := 0, 0
	var first error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); reads++ {
		if _, err := readGuardJournal(path); err != nil {
			failures++
			first = cmp.Or(first, err)
		}
	}
	close(stop)
	writes := <-written
	if writes == 0 {
		t.Fatal("the writer published no newer record")
	}
	if failures != 0 {
		t.Errorf("%d of %d reads failed while %d newer records replaced the journal, first with: %v",
			failures, reads, writes, first)
	}
}

// TestGuardJournalReadAfterManyReplacements is issue 1903: on a loaded host, newer records can
// replace the journal between the open and the check of many reads in a row. Each such read opens
// the name again, and the read returns the record that the name holds when the replacements stop.
func TestGuardJournalReadAfterManyReplacements(t *testing.T) {
	// Serial. This case changes the shared guardFileOpened setting.
	path := filepath.Join(t.TempDir(), "start.json")
	record := guardJournal{Phase: guardPendingLaunch, CheckoutPath: "/checkout", Device: 1, Inode: 1}
	if writeGuardJournal(path, record) != nil {
		t.Fatal("could not write the first journal record")
	}
	const replacements = 30
	opens := 0
	guardFileOpened = func(opened string) {
		if opened != path || opens >= replacements {
			return
		}
		opens++
		record.Inode++
		if writeGuardJournal(path, record) != nil {
			t.Error("could not replace the journal")
		}
	}
	t.Cleanup(func() { guardFileOpened = nil })
	read, err := readGuardJournal(path)
	if err != nil {
		t.Fatalf("the read failed after %d replacements between its opens and their checks: %v", opens, err)
	}
	if read.Inode != record.Inode {
		t.Fatalf("the read returned the record with inode %d, want the newest record with inode %d", read.Inode, record.Inode)
	}
}
