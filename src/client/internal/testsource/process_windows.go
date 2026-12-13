package testsource

import (
	"os/exec"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/winjob"
)

func startGit(cmd *exec.Cmd) (func(), error) {
	job, err := winjob.Start(cmd)
	if err != nil {
		return nil, err
	}
	return func() { _ = job.Close() }, nil
}
