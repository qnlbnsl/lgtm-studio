//go:build !windows

package gitenv

import (
	"os"
	"os/exec"
	"strconv"
)

// The Git command inherits only the reading end of an anonymous pipe.
func lendToken(cmd *exec.Cmd, protocol, host, token string) (func(), error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The token is far smaller than the buffer of a pipe, so the write never waits for a reader.
	_, err = write.WriteString(token)
	if closeErr := write.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = read.Close()
		return nil, err
	}
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, read)
	cmd.Env = AppendConfig(cmd.Env,
		Setting{"credential.helper", ""},
		Setting{"credential.helper", helperScript(protocol, host, fd)},
		Setting{"core.askPass", ""},
	)
	return func() { _ = read.Close() }, nil
}

// helperScript returns the credential helper. Git runs it with the shell and appends the action;
// only "get" answers. The helper reads Git's question up to the blank line and compares the
// protocol and the host, which tokenHost limited to characters that need no quoting.
func helperScript(protocol, host string, fd int) string {
	n := strconv.Itoa(fd)
	return "!f() { test \"$1\" = get || return 0; p=; h=; " +
		"while IFS= read -r l && test -n \"$l\"; do case \"$l\" in " +
		"protocol=*) p=\"${l#protocol=}\";; host=*) h=\"${l#host=}\";; esac; done; " +
		"test \"$p\" = '" + protocol + "' && test \"$h\" = '" + host + "' || return 0; " +
		"printf 'username=" + TokenUser + "\\npassword='; cat <&" + n + "; printf '\\n'; }; f"
}
