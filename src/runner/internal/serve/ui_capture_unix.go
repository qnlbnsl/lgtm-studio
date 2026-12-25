//go:build !windows

package serve

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func prepareCapture(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

type captureProcess struct {
	pid, parent, group int
	start              uint64
}

// Playwright normally ends its browser when Node exits. If Node hangs,
// stop it before looking for the separate group that Playwright started.
func endCapture(cmd *exec.Cmd, ended <-chan struct{}) {
	node := cmd.Process
	_ = node.Signal(syscall.SIGTERM)
	select {
	case <-ended:
		return
	case <-time.After(2 * time.Second):
	}
	if node.Signal(syscall.SIGSTOP) == nil {
		endCaptureTree(node)
	}
	// We still own this handle if the process list could not be read.
	_ = node.Kill()
	<-ended
}

func endCaptureTree(node *os.Process) {
	processes, err := captureProcesses()
	if err != nil {
		log.Print("The capture process list was incomplete. Some browser processes may remain.")
	}
	// Wait may have reaped Node while the list was read. Its number alone
	// does not prove that these children belong to the capture.
	root, ok := processes[node.Pid]
	if !ok || node.Signal(syscall.Signal(0)) != nil {
		log.Print("The capture process could not be verified. Its browser may remain.")
		return
	}
	children := map[int][]captureProcess{}
	for _, p := range processes {
		if p.pid > 1 && p.start >= processes[p.parent].start {
			children[p.parent] = append(children[p.parent], p)
		}
	}
	tree := []captureProcess{root}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, children[tree[i].pid]...)
	}
	// Check the children before killing their parents changes their identity.
	for i := len(tree) - 1; i >= 0; i-- {
		if err := tree[i].kill(); err != nil && !errors.Is(err, syscall.ESRCH) && !errors.Is(err, os.ErrNotExist) {
			log.Print("A capture process could not be verified or ended. It may still be running.")
		}
	}
}
