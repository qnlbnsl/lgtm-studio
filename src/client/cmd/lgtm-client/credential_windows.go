package main

import (
	"io"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/gitenv"
)

func credentialHelper(args []string, in io.Reader, out io.Writer) (int, bool) {
	if len(args) == 0 || args[0] != gitenv.CredentialRole {
		return 0, false
	}
	return gitenv.CredentialMain(args[1:], in, out), true
}
