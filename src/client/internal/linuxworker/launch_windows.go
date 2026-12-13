package linuxworker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// Launch uses the Windows system launcher directly. A missing distribution,
// account or Linux executable must never select the default distribution.
func Launch(ctx context.Context, version string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return errPrerequisite
	}
	if len(args) == 1 && args[0] == "status" {
		return json.NewEncoder(stdout).Encode(status(ctx, system, version))
	}
	if len(args) > 0 && args[0] == "upgrade" {
		return upgrade(ctx, system, version, args[1:], stdout)
	}
	if len(args) == 3 && args[0] == "setup" {
		return setup(ctx, system, args[1], args[2])
	}
	argv, err := command(version, args, os.Getenv("LGTM_STOP_ON_STDIN_EOF") == "true")
	if err != nil {
		return err
	}
	if id, err := registered(); err != nil || id == "" {
		return errConflict
	}
	cmd := wsl(ctx, system, argv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		return errors.New("the dedicated LGTM-Studio Linux worker failed. Check its installation and isolation with linux-worker check")
	}
	return nil
}
