package debuglog

import "golang.org/x/sys/unix"

// The pinned Electron's libuv uses the continuous Mach clock, including sleep.
func monotonicNanos() (uint64, error) {
	var stamp unix.Timespec
	err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &stamp)
	return uint64(stamp.Sec)*1e9 + uint64(stamp.Nsec), err
}
