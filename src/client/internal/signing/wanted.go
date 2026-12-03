package signing

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Wanted reads the effective commit.gpgSign boolean. Git distinguishes a missing key from an
// invalid value or a broken configuration.
func Wanted(ctx context.Context, git, dir string, env []string) (bool, error) {
	cmd := exec.CommandContext(ctx, git, "config", "--type=bool", "--get", "commit.gpgSign")
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil {
		return false, nil
	}
	return strings.TrimSpace(string(out)) == "true", err
}

// Bot recognizes the commit identity that the server reserves for the GitHub App's bot.
func Bot(identity *linkv1.GitIdentity) bool {
	name := identity.GetName()
	id, address, ok := strings.Cut(identity.GetEmail(), "+")
	if !ok || id == "" || !strings.HasSuffix(name, "[bot]") || address != name+"@users.noreply.github.com" {
		return false
	}
	for _, digit := range id {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}
