package main

import (
	"context"
	"fmt"
	"io"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/linuxworker"
)

func worker(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 || args[0] != linuxworker.Role {
		return 0, false
	}
	if err := linuxworker.Launch(ctx, version, args[1:], in, out, errOut); err != nil {
		fmt.Fprintln(errOut, err)
		return 1, true
	}
	return 0, true
}
