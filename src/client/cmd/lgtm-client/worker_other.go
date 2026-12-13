//go:build !windows && !linux

package main

import (
	"context"
	"io"
)

func worker(context.Context, []string, io.Reader, io.Writer, io.Writer) (int, bool) { return 0, false }
