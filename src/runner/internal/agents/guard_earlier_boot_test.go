package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestGuardEarlierBootProofNeedsTheNamedLease covers issue 1749. A record of an earlier boot
// proves that its group is gone, and recovery writes that proof. It writes it only while the
// lease that it holds is still the lease that the journal names. When a newer runner replaced the
// named lease, the record is that runner's to settle, and recovery leaves it without proof.
func TestGuardEarlierBootProofNeedsTheNamedLease(t *testing.T) {
	t.Parallel()
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal("read the identity of the current boot")
	}
	for _, replaced := range []bool{false, true} {
		name := "held lease is the named lease"
		if replaced {
			name = "named lease was replaced"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(claimTestRoot(t), "runner")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal("make the private runner folder")
			}
			journal := filepath.Join(dir, "start.json")
			record := guardJournal{
				AgentID: "fixture-agent", StartID: "start", RunID: "fixture-run", Phase: guardGuarded,
				SupervisorPID: 4001, SupervisorStartTime: 11, GuardPID: 4002, GroupID: 4002, GuardStartTime: 12,
				BootIdentity: "earlier-" + boot,
			}
			if !record.hasProcessIdentity() || writeGuardJournal(journal, record) != nil {
				t.Fatal("write the record of the earlier boot")
			}
			lease, err := openGuardLease(journal, false)
			if err != nil {
				t.Fatal("open the lease that the journal names")
			}
			defer lease.Close()
			if err := unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatal("hold the lease as recovery does")
			}
			if replaced {
				named := journal + ".lease"
				if err := os.Rename(named, named+".superseded"); err != nil {
					t.Fatal("move the held lease away from its name")
				}
				newer, err := openGuardPrivateFile(named, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL)
				if err != nil {
					t.Fatal("create the newer lease under the name")
				}
				defer newer.Close()
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err = recoverGuardUnderLease(ctx, journal, lease, nil)
			saved, readErr := readGuardJournal(journal)
			if readErr != nil {
				t.Fatal("read the record after recovery")
			}
			if !replaced {
				if err != nil || !saved.GroupGone {
					t.Fatalf("recovery under the named lease did not prove the group of the earlier boot gone: %v", err)
				}
				return
			}
			if err == nil || saved.GroupGone {
				t.Error("recovery wrote the proof for the earlier boot under a lease that is no longer named")
			}
		})
	}
}
