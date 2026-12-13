package testrun

import (
	"errors"
	"os/exec"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/winjob"
)

func startProcess(cmd *exec.Cmd, detach bool) (func(), error) {
	if detach {
		return nil, errors.New("testrun: Windows requires a supervised process tree")
	}
	job, err := winjob.Start(cmd)
	if err != nil {
		return nil, err
	}
	return func() { _ = job.Close() }, nil
}
