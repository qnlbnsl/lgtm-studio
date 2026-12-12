package runner

import (
	"context"
	"errors"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
)

// JobSandboxProgram returns only the sandbox executable. The job supplies its
// own filesystem and network policy, independently of any agent launch.
func (i *Isolation) JobSandboxProgram(ctx context.Context) (string, error) {
	if i == nil || i.opts.StandIn {
		if program, ok := sandbox.Choose(""); ok {
			return program, nil
		}
		return "", sandbox.ErrMissing
	}
	i.Ensure(ctx)
	result, digest, ok := i.working()
	if !ok {
		return "", errors.New("the machine has no working job sandbox")
	}
	path, sum, err := sandboxProgramDigest(result.Program)
	if err != nil || path != result.Program || sum != digest {
		return "", errors.New("the job sandbox changed after the machine checked it")
	}
	return path, nil
}
