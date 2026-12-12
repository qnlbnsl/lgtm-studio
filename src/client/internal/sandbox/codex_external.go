package sandbox

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// macOS cannot apply a second Seatbelt profile. Ask the installed app server to
// execute under the same external policy the adapter will use. No account,
// repository, model request or user configuration participates in this check.
func probeExternalCodex(ctx context.Context, program string, opts ProbeOptions) bool {
	nonce, err := probeNonce()
	if err != nil || len(opts.Codex) == 0 {
		return false
	}
	agent := ProbeFolder(opts.StateFolder)
	if emptyFolder(agent) != nil {
		return false
	}
	defer emptyFolder(agent)
	if os.WriteFile(filepath.Join(agent, "marker"), []byte(nonce), 0600) != nil {
		return false
	}
	allowed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return false
	}
	defer allowed.Close()
	blocked, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return false
	}
	defer blocked.Close()
	id := "sandbox-probe-external-" + nonce
	defer RemoveTempFolder(opts.StateFolder, id)
	plan, err := NewPlan(Spec{
		StateFolder: opts.StateFolder, Home: opts.Home, StartID: id, AgentFolder: agent,
		SearchPath: opts.SearchPath, Members: opts.Codex, ReadOnlyCheckout: true,
		ModelProxyPort: allowed.Addr().(*net.TCPAddr).Port,
	})
	if err != nil {
		return false
	}
	defer plan.Close()
	// Check the model route in the adapter's profile. The app server may
	// further restrict the commands it launches, which need no network.
	_, good, _ := net.SplitHostPort(allowed.Addr().String())
	_, bad, _ := net.SplitHostPort(blocked.Addr().String())
	route := `set -e
/usr/bin/nc -nzw1 127.0.0.1 "$1"
if /usr/bin/nc -nzw1 127.0.0.1 "$2"; then exit 1; fi
exec "$3" app-server`
	command, err := wrapCommand(program, plan, []string{"/bin/sh", "-c", route, "probe", good, bad, opts.Codex[0]})
	if err != nil {
		return false
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = probeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command.Path, command.Args[1:]...)
	cmd.Dir = agent
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + plan.HomeFolder, "CODEX_HOME=" + plan.HomeFolder}
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	defer func() { in.Close(); cancel(); cmd.Wait() }()
	enc := json.NewEncoder(in)
	scan := bufio.NewScanner(out)
	scan.Buffer(nil, 1<<20)
	call := func(id int, method string, params any) json.RawMessage {
		if enc.Encode(map[string]any{"id": id, "method": method, "params": params}) != nil {
			return nil
		}
		for scan.Scan() {
			var reply struct {
				ID     int
				Result json.RawMessage
			}
			if json.Unmarshal(scan.Bytes(), &reply) == nil && reply.ID == id {
				return reply.Result
			}
		}
		return nil
	}
	if call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "studio_probe", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}) == nil {
		return false
	}
	check := `set -e
/bin/cat marker
if /usr/bin/touch write-check; then exit 1; fi
echo ok`
	response := call(2, "command/exec", map[string]any{
		"command": []string{"/bin/sh", "-c", check, "probe"}, "cwd": agent,
		"sandboxPolicy": map[string]string{"type": "externalSandbox", "networkAccess": "restricted"},
	})
	var result struct {
		ExitCode int
		Stdout   string
	}
	_, statErr := os.Lstat(filepath.Join(agent, "write-check"))
	return json.Unmarshal(response, &result) == nil && result.ExitCode == 0 && result.Stdout == nonce+"ok\n" && os.IsNotExist(statErr)
}
