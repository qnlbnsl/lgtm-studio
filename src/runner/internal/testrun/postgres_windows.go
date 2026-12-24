package testrun

import (
	"context"
	"errors"
)

// The supported Windows database path uses Docker's memory volume. A native
// cluster would require a memory filesystem and PostgreSQL Unix sockets.
func memoryFolder(context.Context, []string, string) (string, func(), error) {
	return "", nil, errors.New("testrun: disposable PostgreSQL on Windows requires Docker")
}

// Native clusters cannot have been created by this runner.
func leftMemoryFolder(string) string                            { return "" }
func releaseLeftMemoryFolder(context.Context, []string, string) {}
