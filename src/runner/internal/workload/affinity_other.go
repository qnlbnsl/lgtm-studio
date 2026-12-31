//go:build !linux

package workload

import "os/exec"

// Platforms without Linux topology and affinity controls keep their native scheduler.
func Start(cmd *exec.Cmd) error { return cmd.Start() }
func ReservedThreads() uint32   { return 0 }
