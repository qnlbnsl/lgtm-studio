//go:build !linux

package previews

import (
	"context"
	"os/exec"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func (r *Runner) limitPreview(context.Context, *exec.Cmd) *sandbox.Scope { return nil }
