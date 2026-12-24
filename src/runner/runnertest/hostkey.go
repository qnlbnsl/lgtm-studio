package runnertest

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sysinfo"
)

// HostKey returns the identity that a runner on this computer reports, or nothing.
func HostKey(ctx context.Context) []byte { return sysinfo.HostKey(ctx) }
