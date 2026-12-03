//go:build darwin

package testrun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// memoryDiskSectors is the size of a memory disk in sectors of 512 bytes: 4 GiB.
const memoryDiskSectors = 8 << 20

// memoryFolder makes a memory disk with hdiutil for the data of a database, and returns the
// folder where it is mounted. release detaches the disk.
func memoryFolder(ctx context.Context, env []string, name string) (string, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := darwinCommand(ctx, env, "hdiutil", "attach", "-nomount", fmt.Sprintf("ram://%d", memoryDiskSectors)).Output()
	device := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(device, "/dev/disk") {
		return "", nil, fmt.Errorf("testrun: could not make a memory disk: %v", err)
	}
	detach := func() {
		detachCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = darwinCommand(detachCtx, env, "hdiutil", "detach", device, "-force").Run()
	}
	if err := darwinCommand(ctx, env, "diskutil", "erasevolume", "HFS+", name, device).Run(); err != nil {
		detach()
		return "", nil, fmt.Errorf("testrun: could not format the memory disk: %v", err)
	}
	dir := filepath.Join("/Volumes", name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		detach()
		return "", nil, fmt.Errorf("testrun: the memory disk is not mounted")
	}
	return dir, detach, nil
}

// leftMemoryFolder returns the mounted memory disk of a job's database that a client before a
// restart left behind, or "".
func leftMemoryFolder(name string) string {
	dir := filepath.Join("/Volumes", name)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

// releaseLeftMemoryFolder detaches such a disk.
func releaseLeftMemoryFolder(ctx context.Context, env []string, dir string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_ = darwinCommand(ctx, env, "hdiutil", "detach", dir, "-force").Run()
}

func darwinCommand(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if path := lookPath(name, env); path != "" {
		cmd.Path = path
	}
	cmd.Env = env
	cmd.WaitDelay = time.Second
	return cmd
}
