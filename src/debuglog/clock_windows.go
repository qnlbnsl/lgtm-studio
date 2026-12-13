package debuglog

import "golang.org/x/sys/windows"

func monotonicNanos() (uint64, error) { return uint64(windows.DurationSinceBoot()), nil }
