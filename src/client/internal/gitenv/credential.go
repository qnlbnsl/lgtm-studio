package gitenv

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// MaxTokenBytes is the largest token that LendToken accepts, the limit of GetPushTokenResponse.
const MaxTokenBytes = 8192

// TokenUser is the user name that Git sends with a GitHub token, as GitHub documents for tokens of
// an App and of a person.
const TokenUser = "x-access-token"

var (
	errToken = errors.New("gitenv: the token is not a usable token")
	errHost  = errors.New("gitenv: the address is not a usable HTTPS or HTTP address")
)

// LendToken gives a token to one Git command, cmd, for the host of address only. It writes the token
// into a new pipe and closes the pipe's writing end, so the command inherits only the reading end
// as one more descriptor. A credential helper that the command's environment names, through
// AppendConfig, answers Git's question for that host with the token it reads from the pipe. The
// token is never in an argument, a file, the remote's address, the command's environment or a log.
//
// The helper first empties Git's list of credential helpers, so the user's own helpers neither
// answer nor store the token, and it answers nothing for another host or protocol. The pipe holds
// the token once: a second question of Git finds it empty. core.askPass is emptied, so Git never
// asks a question when the token is refused.
//
// The caller calls release after the command ended, which closes the reading end in the client.
// The command's own copy closes when the command ends.
func LendToken(cmd *exec.Cmd, address, token string) (release func(), err error) {
	if token == "" || len(token) > MaxTokenBytes ||
		strings.ContainsFunc(token, func(r rune) bool { return r < '!' || r > '~' }) {
		return nil, errToken
	}
	protocol, host, ok := tokenHost(address)
	if !ok {
		return nil, errHost
	}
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

// tokenHost returns the protocol and the host, with its port when the address names one, as Git
// sends them to a credential helper. Only HTTPS, and HTTP to the loopback stand-in of a test, can
// carry a token. The host holds only letters, digits, dots, hyphens, colons and brackets.
func tokenHost(address string) (string, string, bool) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.User != nil || parsed.Host == "" || parsed.Opaque != "" {
		return "", "", false
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		if host := parsed.Hostname(); host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", "", false
		}
	default:
		return "", "", false
	}
	for _, c := range parsed.Host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '-' || c == ':' || c == '[' || c == ']') {
			return "", "", false
		}
	}
	return parsed.Scheme, parsed.Host, true
}
