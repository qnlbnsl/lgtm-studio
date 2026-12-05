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

// The hook program: `lgtm-client hook <kind>`, which each hook of an interactive
// start runs (native_gate.go). It reads the hook's input from its standard input, sends it to the
// agent's keeper over the socket, and prints the keeper's answer for the program. When the answer
// holds messages, the hook program confirms that it printed them and ends after the keeper's next
// line, so that the keeper counts them as delivered and reports them before the program goes on.
//
// A hook that cannot reach its keeper fails loudly: it writes the cause to its standard error. A
// permission hook then prints a denial and exits with status 0, so that the program reads the
// denial's text. The program's settings also deny a permission hook that fails or outlives its
// time limit. A start hook tells the program to stop and exits with 1, and the keeper fails the
// start when no session report arrives within the start's limit. Any other hook exits with 1.

const (
	// NativeHookSocketVariable and NativeHookTokenVariable carry the keeper's endpoint to hooks.
	NativeHookSocketVariable = "LGTMHOOK_SOCKET"
	NativeHookTokenVariable  = "LGTMHOOK_TOKEN"

	// nativeHookDialLimit bounds the connection to the keeper.
	nativeHookDialLimit = 5 * time.Second
	// nativeHookReplyLimit bounds the keeper's answer to every hook but the permission hook.
	nativeHookReplyLimit = 2 * time.Minute
	// nativeHookGateLimit bounds the keeper's answer to the permission hook: before the program's
	// own limit and after the keeper's, so that the program reads a denial.
	nativeHookGateLimit = nativeGateTimeout - nativeGateMargin/2
)

// HookMain runs one hook of an interactive start and returns its exit status.
func HookMain(ctx context.Context, kind, socket, token string, stdin io.Reader, stdout, stderr io.Writer) int {
	printed, err := runHook(ctx, kind, socket, token, stdin, stdout)
	if err == nil {
		return 0
	}
	fmt.Fprintf(stderr, "LGTM Studio's %s hook did not reach the agent's keeper: %v\n", kind, err)
	if printed {
		return 1
	}
	switch kind {
	case "PermissionRequest":
		fmt.Fprint(stdout, permissionDenyOutput("LGTM Studio could not be asked about this request, so it is denied."))
		return 0
	case "SessionStart":
		fmt.Fprint(stdout, hookJSON(map[string]any{
			"continue": false, "stopReason": "LGTM Studio's hook did not reach the agent's keeper.",
		}))
	}
	return 1
}

// runHook sends one hook to the keeper and prints its answer. It reports whether it printed it.
func runHook(ctx context.Context, kind, socket, token string, stdin io.Reader, stdout io.Writer) (bool, error) {
	started := time.Now()
	if !validToolsSocket(socket) || !validToolsSecret(token) || kind == "" {
		return false, fmt.Errorf("its environment did not supply a valid socket and token")
	}
	input, err := io.ReadAll(io.LimitReader(stdin, nativeHookLimit+1))
	if err != nil || len(input) > nativeHookLimit || !json.Valid(input) {
		return false, fmt.Errorf("its input is not a JSON value of at most one mebibyte")
	}
	request, err := json.Marshal(nativeHookRequest{Token: token, Kind: kind, Input: input})
	if err != nil {
		return false, err
	}
	dialer := net.Dialer{Timeout: nativeHookDialLimit}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	limit := nativeHookReplyLimit
	if kind == "PermissionRequest" {
		limit = nativeHookGateLimit
	}
	_ = conn.SetDeadline(started.Add(limit))
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return false, err
	}
	reader := bufio.NewReader(conn)
	line, err := readHookLine(reader)
	if err != nil {
		return false, fmt.Errorf("the keeper gave no answer: %w", err)
	}
	var reply nativeHookReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return false, fmt.Errorf("the keeper's answer could not be read")
	}
	if reply.Error != "" {
		return false, fmt.Errorf("%s", reply.Error)
	}
	if _, err := io.WriteString(stdout, reply.Output); err != nil {
		return false, err
	}
	if !reply.Receipt {
		return true, nil
	}
	receipt, _ := json.Marshal(nativeHookReceipt{Taken: true})
	_ = conn.SetDeadline(time.Now().Add(nativeReceiptLimit))
	if _, err := conn.Write(append(receipt, '\n')); err != nil {
		return true, err
	}
	if _, err := readHookLine(reader); err != nil {
		return true, fmt.Errorf("the keeper did not confirm the messages' delivery: %w", err)
	}
	return true, nil
}
