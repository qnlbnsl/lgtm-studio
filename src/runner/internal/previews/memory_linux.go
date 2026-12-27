package previews

import (
	"context"
	"crypto/rand"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// Limit one launch, independently of the agents' shared slice. The preview
// keeps its process group even when the user manager cannot enforce limits.
func (r *Runner) limitPreview(ctx context.Context, cmd *exec.Cmd) *sandbox.Scope {
	var variables []string
	for _, entry := range r.opts.Env {
		if strings.HasPrefix(entry, "XDG_RUNTIME_DIR=") || strings.HasPrefix(entry, "DBUS_SESSION_BUS_ADDRESS=") {
			variables = append(variables, entry)
		}
	}
	if len(variables) == 0 {
		return nil
	}
	limiter := sandbox.NewLimiter()
	if limiter == nil {
		return nil
	}
	limiter.Slice = "lgtm-previews.slice"
	limit := strconv.FormatUint(r.memoryLimit, 10)
	prefix := slices.Insert(limiter.Wrap(sandbox.Command{}).Args, 1,
		"--property=MemoryMax="+limit, "--property=MemorySwapMax=0", "--property=OOMPolicy=kill")
	// A running user manager need not have a delegated memory controller.
	// Check the kernel's limit in a disposable scope before relying on it.
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	probe := exec.CommandContext(probeCtx, prefix[0], append(slices.Clone(prefix[1:]), "/bin/sh", "-c", `
while IFS=: read -r id controllers group; do
	if [ "$id" = 0 ]; then
		read -r limit < "/sys/fs/cgroup$group/memory.max" && [ "$limit" = "$1" ]
		exit $?
	fi
done < /proc/self/cgroup
exit 1`, "preview", limit)...)
	probe.Env = variables
	if probe.Run() != nil {
		return nil
	}
	scope := &sandbox.Scope{
		Unit:      "lgtm-preview-" + rand.Text() + ".scope",
		Prefix:    prefix,
		Systemctl: limiter.ControlProgram(),
		Variables: variables,
	}
	cmd.Path, cmd.Args = prefix[0], append(scope.CommandPrefix(), cmd.Args...)
	cmd.Env = append(cmd.Env, variables...)
	return scope
}
