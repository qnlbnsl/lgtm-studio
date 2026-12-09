//go:build !linux && !darwin

package debuglog

import "errors"

func monotonicNanos() (uint64, error) { return 0, errors.New("unsupported development clock") }
