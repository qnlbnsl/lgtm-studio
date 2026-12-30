// Command lgtm-runner is the program that runs on each machine.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sysinfo"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// version is set by an installer with -ldflags "-X main.version=<v>".
var version = "0.0.0-dev"

// The optional reader preserves callers that only supply the output streams.
func run(args []string, stdout, stderr io.Writer, input ...io.Reader) int {
	stdin := io.Reader(os.Stdin)
	if len(input) > 0 {
		stdin = input[0]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if code, handled := credentialHelper(args, stdin, stdout); handled {
		return code
	}
	if code, handled := worker(ctx, args, stdin, stdout, stderr); handled {
		return code
	}
	if len(args) > 0 && args[0] == "run" && os.Getenv("LGTM_STOP_ON_STDIN_EOF") == "true" {
		watchDesktop(stdin, stop)
	}
	return runContext(ctx, args, stdin, stdout, stderr)
}

// Only the long-running service gives its input to the desktop. Enrollment
// and private helper roles have their own standard input protocols.
func watchDesktop(input io.Reader, stop context.CancelFunc) {
	go func() { _, _ = io.Copy(io.Discard, input); stop() }()
}

func runContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts := app.Options{Version: version, Stderr: stderr}
	// The usage relay of a Codex start takes Codex's own arguments after its folder.
	if len(args) >= 2 && args[0] == agents.UsageRelayRole {
		return agents.UsageRelayMain(args[1], args[2:])
	}
	// The probe of the machine's sandbox runs its checks inside the sandbox (stage 2, part 12).
	if len(args) >= 1 && args[0] == sandbox.ProbeRole {
		return sandbox.ProbeMain(args[1:])
	}
	if len(args) >= 2 && args[0] == "addon" {
		return addonMain(ctx, args[1:], stdout)
	}
	if len(args) == 6 && args[0] == agents.OpenCodeRole {
		return agents.OpenCodeMain(ctx, args[1], args[2], args[3], args[4], args[5])
	}
	switch len(args) {
	case 1:
		switch args[0] {
		case "agent-guard":
			return agents.GuardMain()
		case agents.KeeperRole:
			// The keeper of one agent, which the runner starts and which outlives it.
			return agents.KeeperMain()
		case terminal.KeeperRole:
			// The keeper of one of the owner's shells, which the runner starts and which outlives it.
			return terminal.KeeperMain()
		case agents.EndAgentsRole:
			// The removal of the runner ends every agent of the machine first.
			dir, err := config.StateDir(os.Getenv)
			if err != nil {
				fmt.Fprintln(stderr, "Set LGTM_RUNNER_STATE_DIR to an absolute state folder path.")
				return 1
			}
			if agents.EndAgentsMain(dir) != 0 {
				fmt.Fprintln(stderr, "Some agents of this machine could not be ended.")
				return 1
			}
			return 0
		case "folder-init":
			return folders.InitRepositoryMain()
		case "host":
			// The desktop asks the server for an invitation with the identity that join sends later.
			name, err := os.Hostname()
			key := sysinfo.HostKey(ctx)
			if err != nil || key == nil {
				fmt.Fprintln(stderr, "This computer has no identity of its own.")
				return 1
			}
			_ = json.NewEncoder(stdout).Encode(map[string]any{"hostName": name, "hostKey": key})
			return 0
		case "version":
			fmt.Fprintln(stdout, version)
			return 0
		case "link-revision":
			// deploy/stack-service.sh compares it with the revision of the stack that it installs.
			fmt.Fprintln(stdout, linkrevision.Current)
			return 0
		case "check-folder":
			// The desktop asks before a start whose output it does not read.
			return app.CheckFolder(opts)
		case "run":
			return app.Run(ctx, opts)
		}
	case 2:
		if args[0] == "unshare-preview" {
			dir, err := config.StateDir(os.Getenv)
			if err != nil || previews.UnregisterSite(dir, args[1]) != nil {
				fmt.Fprintln(stderr, "Could not withdraw the local preview registration.")
				return 1
			}
			return 0
		}
		if args[0] == terminal.ViewRole {
			return agents.ViewToolsMain(ctx, args[1], stdin, stdout)
		}
		if args[0] == "run" && args[1] == WaitForJoinFlag {
			// The installed service starts before the join of a new machine: the runner leaves the
			// state folder to lgtm-runner join and starts once the machine is enrolled (issue 1661).
			if !app.WaitForJoin(ctx, opts) {
				return 0
			}
			return app.Run(ctx, opts)
		}
		if args[0] == agents.ToolsRole {
			// The harness starts the tool server of one start with the runner's socket.
			return agents.ToolsMain(ctx, args[1], stdin, stdout, os.Getenv)
		}
		if args[0] == agents.HookRole {
			// A hook of an interactive agent's program reaches the agent's keeper (native_gate.go).
			return agents.HookMain(ctx, args[1], os.Getenv(agents.NativeHookSocketVariable), os.Getenv(agents.NativeHookTokenVariable), stdin, stdout, stderr)
		}
	case 3:
		if args[0] == "share-preview" {
			dir, err := config.StateDir(os.Getenv)
			port, parseErr := strconv.ParseUint(args[2], 10, 16)
			if err != nil {
				fmt.Fprintln(stderr, "The runner state directory is unavailable.")
				return 1
			}
			if parseErr != nil || port == 0 {
				fmt.Fprintln(stderr, "The port must be between 1 and 65535.")
				return 1
			}
			if err := previews.RegisterSite(dir, args[1], uint32(port)); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			fmt.Fprintln(stdout, "Registered this listener for the preview.")
			return 0
		}
		if args[0] == "join" {
			token := args[2]
			if token == "-" {
				// A standard input writer can stay open after a shutdown signal.
				result := make(chan string, 1)
				go func() { result <- readJoinToken(stdin) }()
				select {
				case token = <-result:
				case <-ctx.Done():
					return 1
				}
				if ctx.Err() != nil {
					return 1
				}
			}
			if token != "" && len(token) <= maxJoinTokenBytes {
				if err := app.Join(ctx, opts, args[1], token); err != nil {
					return 1
				}
				return 0
			}
		}
	}
	fmt.Fprintln(stderr, "Usage: lgtm-runner {join|run|share-preview|unshare-preview|version}")
	return 2
}

const maxJoinTokenBytes = 4096

// WaitForJoinFlag makes run wait for the join of a machine without an enrollment. The service
// templates in deploy/ pass it.
const WaitForJoinFlag = "--wait-for-join"

func readJoinToken(stdin io.Reader) string {
	if stdin == nil {
		return ""
	}
	const maxLineBytes = maxJoinTokenBytes + len("\r\n")
	reader := bufio.NewReaderSize(io.LimitReader(stdin, int64(maxLineBytes)), maxJoinTokenBytes+1)
	line, err := reader.ReadSlice('\n')
	switch err {
	case nil:
		return string(bytes.TrimSuffix(line[:len(line)-1], []byte("\r")))
	case io.EOF:
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) <= maxJoinTokenBytes {
			return string(line)
		}
	case bufio.ErrBufferFull:
		// The byte after a full-length token can only start a line ending.
		if line[maxJoinTokenBytes] == '\r' {
			token := string(line[:maxJoinTokenBytes])
			if next, err := reader.ReadByte(); err == io.EOF || (err == nil && next == '\n') {
				return token
			}
		}
	}
	return ""
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}
