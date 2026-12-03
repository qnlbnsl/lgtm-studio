package runner

import (
	"context"
	"crypto/rand"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// nameGuardScope assigns a private unit name to this guard invocation, even on a keeper handover.
func nameGuardScope(box *sandboxLaunch) *sandboxScope {
	if box == nil || box.Scope == nil || box.Scope.Systemctl == "" {
		return nil
	}
	box.Scope.Unit = "lgtm-agent-" + rand.Text() + ".scope"
	return box.Scope
}

func (s *sandboxScope) commandPrefix() []string {
	prefix := slices.Clone(s.Prefix)
	if s.Unit == "" {
		return prefix
	}
	// A failed unit must stay until the supervisor has read its result. Successful units are
	// unloaded as usual.
	prefix = slices.DeleteFunc(prefix, func(arg string) bool { return arg == "--collect" })
	return slices.Insert(prefix, 1, "--unit="+s.Unit, "--property=MemoryAccounting=yes")
}

// scopeEnd reads the result of this scope only. An exit code or a slice-wide counter cannot tell
// whether the memory limit killed this agent. The user manager may still be processing the exit.
func (s *sandboxScope) scopeEnd() (memoryLimit, failed bool) {
	if s == nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		cmd := exec.CommandContext(ctx, s.Systemctl, "--user", "show", "--property=ActiveState,Result", s.Unit)
		cmd.Env = slices.Clone(s.Variables)
		out, err := cmd.Output()
		if err != nil {
			return false, false
		}
		var result, state string
		for line := range strings.SplitSeq(string(out), "\n") {
			if value, ok := strings.CutPrefix(line, "Result="); ok {
				result = value
			}
			if value, ok := strings.CutPrefix(line, "ActiveState="); ok {
				state = value
			}
		}
		switch state {
		case "failed":
			return result == "oom-kill", true
		case "inactive", "":
			return false, false
		}
		select {
		case <-ctx.Done():
			return false, false
		case <-ticker.C:
		}
	}
}

func (s *sandboxScope) resetFailed() {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Systemctl, "--user", "reset-failed", s.Unit)
	cmd.Env = slices.Clone(s.Variables)
	_ = cmd.Run()
}
