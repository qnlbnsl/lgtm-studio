//go:build !linux && !darwin && !windows

package sysinfo

import (
	"context"
	"errors"
)

// ReadFacts is not supported on this operating system.
func ReadFacts(runnerVersion string) (Facts, error) {
	return Facts{}, errors.ErrUnsupported
}

// ReadLoad is not supported on this operating system.
func ReadLoad() (Load, error) {
	return Load{}, errors.ErrUnsupported
}

func machineIdentifier(context.Context) string { return "" }
