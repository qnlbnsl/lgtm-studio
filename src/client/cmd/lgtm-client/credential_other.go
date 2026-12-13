//go:build !windows

package main

import "io"

func credentialHelper([]string, io.Reader, io.Writer) (int, bool) { return 0, false }
