package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"
)

// The hook program: `lgtm-client hook <kind> <socket> <token>`, which each hook of an interactive
// start runs (native_gate.go). It reads the hook's input from its standard input, sends it to the
// agent's keeper over the socket, and prints the keeper's answer for the program.
//
// A hook that cannot reach its keeper fails loudly: it writes the cause to its standard error and
// exits with status 1. A permission hook then denies the request, so a request is never allowed
// without an answer. A start hook also tells the program to stop, and the keeper fails the start
// when no session report arrives within the start's limit.

const (
	// nativeHookDialLimit bounds the connection to the keeper.
	nativeHookDialLimit = 5 * time.Second
	// nativeHookReplyLimit bounds the keeper's answer to every hook but the permission hook, whose
	// answer waits for the owner and is bounded by the keeper.
	nativeHookReplyLimit = 2 * time.Minute
)

// HookMain runs one hook of an interactive start and returns its exit status.
func HookMain(ctx context.Context, kind, socket, token string, stdin io.Reader, stdout, stderr io.Writer) int {
	output, err := runHook(ctx, kind, socket, token, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "LGTM Studio's %s hook did not reach the agent's keeper: %v\n", kind, err)
		switch kind {
		case "PermissionRequest":
			fmt.Fprint(stdout, permissionDenyOutput("LGTM Studio could not be asked about this request, so it is denied."))
		case "SessionStart":
			fmt.Fprint(stdout, hookJSON(map[string]any{
				"continue": false, "stopReason": "LGTM Studio's hook did not reach the agent's keeper.",
			}))
		}
		return 1
	}
	fmt.Fprint(stdout, output)
	return 0
}

func runHook(ctx context.Context, kind, socket, token string, stdin io.Reader) (string, error) {
	if !validToolsSocket(socket) || !validToolsSecret(token) || kind == "" {
		return "", fmt.Errorf("its arguments are not a socket and a token")
	}
	input, err := io.ReadAll(io.LimitReader(stdin, nativeHookLimit+1))
	if err != nil || len(input) > nativeHookLimit || !json.Valid(input) {
		return "", fmt.Errorf("its input is not a JSON value of at most one mebibyte")
	}
	request, err := json.Marshal(nativeHookRequest{Token: token, Kind: kind, Input: input})
	if err != nil {
		return "", err
	}
	dialer := net.Dialer{Timeout: nativeHookDialLimit}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if kind != "PermissionRequest" {
		_ = conn.SetDeadline(time.Now().Add(nativeHookReplyLimit))
	}
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return "", err
	}
	line, err := readHookLine(bufio.NewReader(conn))
	if err != nil {
		return "", fmt.Errorf("the keeper gave no answer: %w", err)
	}
	var reply nativeHookReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return "", fmt.Errorf("the keeper's answer could not be read")
	}
	if reply.Error != "" {
		return "", fmt.Errorf("%s", reply.Error)
	}
	return reply.Output, nil
}
