//go:build !linux && !darwin && !windows

package diagnostics

import (
	"errors"
	"os"
)

// Collector support is limited to Linux and macOS in this development stage.
const noFollow = 0
const noBlock = 0

func privateOwner(os.FileInfo) bool { return false }

func openSafeAppend(*os.Root, string) (*os.File, error) {
	return nil, errors.New("collector requires Linux or macOS")
}
