package debuglog

import "golang.org/x/sys/unix"

// Node's high-resolution timestamp uses this operating-system clock on Linux.
func monotonicNanos() (uint64, error) {
	var stamp unix.Timespec
	err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &stamp)
	return uint64(stamp.Sec)*1e9 + uint64(stamp.Nsec), err
}
