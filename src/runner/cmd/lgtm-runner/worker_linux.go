package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/linuxworker"
)

func worker(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 || args[0] != linuxworker.GuestRole {
		return 0, false
	}
	if err := linuxworker.Prepare(ctx, version, args[1:]); err != nil {
		fmt.Fprintln(errOut, err)
		return 1, true
	}
	if args[2] == "status" {
		result, err := linuxworker.GuestStatus()
		if err != nil || json.NewEncoder(out).Encode(result) != nil {
			return 1, true
		}
		return 0, true
	}
	if args[2] == "check" {
		fmt.Fprintln(out, "Linux worker isolation passed.")
		return 0, true
	}
	return run(args[2:], out, errOut, in), true
}
