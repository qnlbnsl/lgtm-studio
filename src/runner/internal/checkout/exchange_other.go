//go:build !linux && !darwin

package checkout

import (
	"errors"
	"os"
)

// exchange has no form on this system, so a save compares the file again before its rename.
func exchange(*os.File, string, string) error { return errors.ErrUnsupported }
