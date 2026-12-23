package testrun

import (
	"errors"
	"os/exec"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winjob"
)

func startProcess(cmd *exec.Cmd, detach bool) (func(), func() uint64, error) {
	if detach {
		return nil, nil, errors.New("testrun: Windows requires a supervised process tree")
	}
	job, err := winjob.Start(cmd)
	if err != nil {
		return nil, nil, err
	}
	return func() { _ = job.Close() }, job.PeakBytes, nil
}
