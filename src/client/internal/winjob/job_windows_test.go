package winjob

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// Both the parent and its child are this test executable. No external
// program or interactive session is required.
func TestWindowsJobOwnsDescendants(t *testing.T) {
	// Serial. This test kills the descendants in a Windows job.
	const helper = "STUDIO_JOB_TEST_ROLE"
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	switch os.Getenv(helper) {
	case "parent":
		child := exec.Command(executable, "-test.run=^TestWindowsJobOwnsDescendants$")
		child.Env = []string{helper + "=child"}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		time.Sleep(60 * time.Second)
		return
	case "child":
		time.Sleep(60 * time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestWindowsJobOwnsDescendants$")
	cmd.Env = []string{helper + "=parent"}
	job, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer job.Close()
	waitForMembers := func(count int) {
		t.Helper()
		for {
			ids, err := job.ProcessIDs()
			if err != nil {
				t.Fatal(err)
			}
			if len(ids) == count && (count == 0 || slices.Contains(ids, cmd.Process.Pid)) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("job members %v, wanted %d", ids, count)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	waitForMembers(2)
	if err := job.KillChildren(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	waitForMembers(1)
	cancel()
	if err := cmd.Wait(); err == nil {
		t.Fatal("cancelled leader succeeded")
	}
	if empty, err := job.Empty(); err != nil || !empty {
		t.Fatalf("job still active after cancellation: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatal(err)
	}
	if err := job.Close(); err != nil {
		t.Fatal(err)
	}
}
