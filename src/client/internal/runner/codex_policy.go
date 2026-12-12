package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strconv"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Seatbelt fixes the checkout's access for the lifetime of the process. Approval
// and automatic review may change within the same writable sandbox.
func codexSeatbeltPolicy(level linkv1.PermissionLevel) string {
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY:
		return "readOnly"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW:
		return "workspaceWrite"
	default:
		return ""
	}
}

func externalCodex(result sandbox.Result, request *linkv1.StartAgent) bool {
	return runtime.GOOS == "darwin" && result.Kind == sandbox.KindSeatbelt && result.CodexExternalSandbox &&
		request.GetHarness() == codexHarness && codexSeatbeltPolicy(request.GetPermissionLevel()) != ""
}

// The pinned ACP adapter explicitly supplies a sandbox policy on every turn,
// overriding startup configuration. Keep the adapter's approval policy, reviewer,
// tool choices and user input. Only accept a policy matching the active OS profile.
func forwardExternalCodex(in io.Reader, out io.Writer, policy string) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(nil, 64<<20)
	for scan.Scan() {
		line := scan.Bytes()
		var frame map[string]json.RawMessage
		if err := json.Unmarshal(line, &frame); err != nil {
			return err
		}
		var method string
		if raw, ok := frame["method"]; ok {
			if err := json.Unmarshal(raw, &method); err != nil {
				return err
			}
		}
		if method == "turn/start" {
			var params map[string]json.RawMessage
			var original struct {
				Type          string
				NetworkAccess *bool
			}
			if (policy != "readOnly" && policy != "workspaceWrite") ||
				json.Unmarshal(frame["params"], &params) != nil || params["permissions"] != nil ||
				json.Unmarshal(params["sandboxPolicy"], &original) != nil ||
				original.Type != policy || original.NetworkAccess == nil || *original.NetworkAccess {
				return errors.New("runner: Codex turn does not match the active Seatbelt profile")
			}
			params["sandboxPolicy"] = json.RawMessage(`{"type":"externalSandbox","networkAccess":"restricted"}`)
			data, err := json.Marshal(params)
			if err != nil {
				return err
			}
			frame["params"] = data
			line, err = json.Marshal(frame)
			if err != nil {
				return err
			}
		}
		if _, err := out.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return scan.Err()
}

// A model connection and the app-server relay are both mandatory when Studio
// supplies the command sandbox. Losing either must not broaden access.
func (r *Runner) prepareExternalCodex(launch *adapterLaunch, setup *acpSessionSetup) (func(), error) {
	port, stop, err := startCodexNetwork()
	if err != nil {
		return nil, errIsolationUnavailable
	}
	launch.Sandbox.ModelProxyPort = port
	limits := setup.Limits
	if limits == nil {
		limits = func(*linkv1.AccountLimitReading) {}
	}
	done := r.prepareCodexRelay(launch, limits)
	if launch.Sandbox.RelaySocket == "" {
		done()
		stop()
		return nil, errIsolationUnavailable
	}
	return func() { stop(); done() }, nil
}

func codexProxyEnv(env []string, port int) []string {
	proxy := "http://127.0.0.1:" + strconv.Itoa(port)
	return append(env, "HTTPS_PROXY="+proxy, "https_proxy="+proxy, "HTTP_PROXY="+proxy, "http_proxy="+proxy, "NO_PROXY=", "no_proxy=")
}
