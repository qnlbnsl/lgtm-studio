package main

import (
	"io"
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func credentialHelper(args []string, in io.Reader, out io.Writer) (int, bool) {
	// Desktop passes its open handle as stdin. Check only metadata, leaving
	// the file position and the contents untouched for the parent.
	if len(args) == 1 && args[0] == "check-private-file" {
		if file, ok := in.(*os.File); ok {
			info, err := file.Stat()
			if err == nil && info.Mode().IsRegular() && platform.Private(file, info) {
				return 0, true
			}
		}
		return 1, true
	}
	if len(args) == 0 || args[0] != gitenv.CredentialRole {
		return 0, false
	}
	return gitenv.CredentialMain(args[1:], in, out), true
}
