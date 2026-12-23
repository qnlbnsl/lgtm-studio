//go:build !windows

package app

import (
	"os"
	"syscall"
)

func clientEnv(key string) string { return os.Getenv(key) }
func openScreeningFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
