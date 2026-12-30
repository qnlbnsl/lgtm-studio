package serve

import "os/exec"

func prepareCapture(*exec.Cmd) {}

func endCapture(cmd *exec.Cmd, ended <-chan struct{}) {
	_ = cmd.Process.Kill()
	<-ended
}
