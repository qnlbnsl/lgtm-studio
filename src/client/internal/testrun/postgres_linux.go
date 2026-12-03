//go:build linux

package testrun

import (
	"context"
	"os"
	"path/filepath"
)

// memoryRoot is the memory file system of Linux.
const memoryRoot = "/dev/shm"

// memoryFolder makes a folder on the memory file system for the data of a database. release
// removes it.
func memoryFolder(_ context.Context, _ []string, name string) (string, func(), error) {
	dir := filepath.Join(memoryRoot, name)
	_ = os.RemoveAll(dir)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// leftMemoryFolder returns the folder of a job's database that a client before a restart left
// behind, or "".
func leftMemoryFolder(name string) string {
	dir := filepath.Join(memoryRoot, name)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

// releaseLeftMemoryFolder removes such a folder.
func releaseLeftMemoryFolder(_ context.Context, _ []string, dir string) {
	_ = os.RemoveAll(dir)
}
