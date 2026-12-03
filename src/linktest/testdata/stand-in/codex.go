package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The stand-in plays the pinned Codex adapter 2.12.1 when its configuration sets codex. These parts
// differ from Claude Code, each as the pinned sources have it:
//
//   - Codex 0.172.0 starts a tool server with an empty environment, beside a short list taken from
//     its own (codex-rs/rmcp-client/src/utils.rs, DEFAULT_ENV_VARS and create_env_for_mcp_server),
//     and takes each value of the server's environment as it is. The adapter copies that list from
//     the opening request (dist/index.js, prepareMcpServer).
//   - A call of an MCP tool starts as McpToolReporter.started renders it for a client of the AIR
//     extension: the title mcp.<server>.<tool>, kind execute, rawInput {server, tool, arguments} and
//     _meta.is_mcp_tool_call.
//   - Codex asks to approve the call. The adapter sends session/request_permission whose toolCall
//     names only the call (buildMcpPermissionRequest with a correlated call), with
//     _meta.is_mcp_tool_approval and the options allow_once and cancel (buildMcpPermissionOptions).
//   - An approved call continues with a tool_call_update to in_progress (ElicitationReporter.accepted),
//     and ends as McpToolReporter.completed renders it, with the result in rawOutput.

// codexEnvironmentNames are the variables that Codex 0.172.0 passes to a tool server on Unix.
var codexEnvironmentNames = []string{"HOME", "LOGNAME", "PATH", "SHELL", "USER", "__CF_USER_TEXT_ENCODING", "LANG", "LC_ALL", "TERM", "TMPDIR", "TZ"}

func codexBaseEnvironment() []string {
	env := make([]string, 0, len(codexEnvironmentNames))
	for _, name := range codexEnvironmentNames {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// callCodexTool runs one call of an MCP tool as Codex does. It returns false when the turn ended or
// was cancelled.
func (s *standIn) callCodexTool(current *turn, c call, server string, client *mcpClient, id string, arguments map[string]any, record *callRecord) bool {
	input := object{{"server", server}, {"tool", c.Tool}, {"arguments", arguments}}
	if !s.locked(current, func(session string) error {
		return s.update(session, object{{"sessionUpdate", "tool_call"}, {"toolCallId", id}, {"kind", "execute"},
			{"title", "mcp." + server + "." + c.Tool}, {"status", "in_progress"}, {"rawInput", input},
			{"_meta", object{{"is_mcp_tool_call", true}}}})
	}) {
		return false
	}
	if s.cfg.AskTools {
		record.Asked = true
		answer, running := s.askCodex(current, id)
		record.Permission = answer
		if answer != "allow_once" {
			if !running {
				return false
			}
			return s.locked(current, func(session string) error {
				return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", "failed"},
					{"rawInput", input}, {"rawOutput", object{{"result", nil}, {"error", object{{"message", "user cancelled MCP tool call"}}}}}})
			})
		}
		if !s.locked(current, func(session string) error {
			return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", "in_progress"}})
		}) {
			return false
		}
	}
	reply, err := client.request("tools/call", map[string]any{"name": c.Tool, "arguments": arguments}, mcpCallLimit)
	status := "completed"
	var output object
	switch {
	case err != nil:
		record.Error, _ = json.Marshal(err.Error())
		status = "failed"
		output = object{{"result", nil}, {"error", object{{"message", err.Error()}}}}
	case reply.Error != nil:
		record.Error = reply.Error
		status = "failed"
		output = object{{"result", nil}, {"error", reply.Error}}
	default:
		record.Result = reply.Result
		if mcpIsError(reply.Result) {
			status = "failed"
		}
		output = object{{"result", reply.Result}, {"error", nil}}
	}
	return s.locked(current, func(session string) error {
		return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", status},
			{"rawInput", input}, {"rawOutput", output}})
	})
}

// askCodex sends the permission request of an MCP tool approval and returns the selected option,
// or cancelled. running is false when the turn ended while the stand-in waited.
func (s *standIn) askCodex(current *turn, id string) (answer string, running bool) {
	s.mu.Lock()
	s.requests++
	key := fmt.Sprintf("%q", fmt.Sprintf("stand-in-%d", s.requests))
	reply := make(chan frame, 1)
	s.waiting[key] = reply
	session := s.session
	s.mu.Unlock()
	option := func(id, name, kind, description string) object {
		return object{{"optionId", id}, {"name", name}, {"kind", kind},
			{"_meta", object{{"jetbrains", object{{"air", object{{"permission", object{{"version", 1}, {"description", description}}}}}}}}}}
	}
	request := object{{"jsonrpc", "2.0"}, {"id", json.RawMessage(key)}, {"method", "session/request_permission"},
		{"params", object{{"sessionId", session}, {"toolCall", object{{"toolCallId", id}, {"kind", "execute"}, {"status", "pending"}}},
			{"_meta", object{{"is_mcp_tool_approval", true}}},
			{"options", []object{
				option("allow_once", "Allow", "allow_once", "Run the tool and continue."),
				option("cancel", "Cancel", "reject_once", "Cancel this tool call"),
			}}}}}
	if s.write(request) != nil {
		return "cancelled", false
	}
	for {
		select {
		case message := <-reply:
			var result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			}
			if message.Error != nil || json.Unmarshal(message.Result, &result) != nil || result.Outcome.Outcome != "selected" {
				return "cancelled", true
			}
			return result.Outcome.OptionID, true
		case <-time.After(5 * time.Millisecond):
			s.mu.Lock()
			ended := current.finished || current.cancelled
			s.mu.Unlock()
			if ended {
				return "cancelled", false
			}
		}
	}
}

// The device sign-in of the pinned Codex app-server (stage 2, part 6, rules 50 to 58, checks G7 to
// G9). When the scripts folder holds device-codex.json beside the copy named codex, that copy plays
// codex app-server with the device sign-in of Codex 0.172.0
// (app-server-protocol/src/protocol/v2/account.rs, lines 77 to 181 and 920 to 927):
//
//   - account/login/start with the type chatgptDeviceCode answers the type, a loginId, and the
//     verificationUrl and userCode of device-codex.json.
//   - When the file that approve names exists, the owner has approved the code. The stand-in writes
//     the session document of device-codex.json as auth.json into CODEX_HOME, as Codex does with
//     cli_auth_credentials_store = "file", and sends account/login/completed with success.
//   - account/login/cancel ends the waiting login, answers, and sends account/login/completed
//     without success.
//
// Every other request is answered as the reading of an account answers it (usage.go), and each
// method is appended to usage-codex.log as there. The role starts before main, so that main.go and
// usage.go need no change, and only when device-codex.json exists.
const codexDeviceAnswers = "device-codex.json"

// codexDevice is device-codex.json.
type codexDevice struct {
	VerificationURL string          `json:"verification_url"`
	UserCode        string          `json:"user_code"`
	Approve         string          `json:"approve"`
	Session         json.RawMessage `json:"session"`
}

func init() {
	if len(os.Args) != 2 || filepath.Base(os.Args[0]) != "codex" || os.Args[1] != "app-server" {
		return
	}
	dir := filepath.Dir(os.Args[0])
	if _, err := os.Stat(filepath.Join(dir, codexDeviceAnswers)); err != nil {
		return
	}
	os.Exit(exitCode(serveCodexDevice(dir, os.Stdin, os.Stdout)))
}

// lockedWriter writes each frame whole, from the reading loop and from a waiting login.
type lockedWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

// serveCodexDevice answers the app-server's requests until its input ends.
func serveCodexDevice(dir string, input io.Reader, output io.Writer) error {
	out := &lockedWriter{out: output}
	done := make(chan struct{})
	var waiting sync.WaitGroup
	defer waiting.Wait()
	defer close(done)
	var mu sync.Mutex
	cancelled := map[string]chan struct{}{}
	logins := 0
	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var message struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal(line, &message) != nil {
				return errors.New("Codex received a line that is not JSON.")
			}
			appendUsageLog(dir, usageCodexLog, message.Method)
			switch message.Method {
			case "account/login/start":
				var params struct {
					Type string `json:"type"`
				}
				var device codexDevice
				if json.Unmarshal(message.Params, &params) != nil || params.Type != "chatgptDeviceCode" ||
					readUsageAnswers(filepath.Join(dir, codexDeviceAnswers), &device) != nil {
					if werr := writeUsageFrame(out, map[string]any{"id": message.ID, "error": map[string]any{"code": -32600, "message": "Invalid request"}}); werr != nil {
						return werr
					}
					continue
				}
				logins++
				loginID := fmt.Sprintf("stand-in-login-%d", logins)
				stop := make(chan struct{})
				mu.Lock()
				cancelled[loginID] = stop
				mu.Unlock()
				if werr := writeUsageFrame(out, map[string]any{"id": message.ID, "result": map[string]any{
					"type": "chatgptDeviceCode", "loginId": loginID,
					"verificationUrl": device.VerificationURL, "userCode": device.UserCode}}); werr != nil {
					return werr
				}
				waiting.Add(1)
				go func() {
					defer waiting.Done()
					awaitCodexApproval(out, device, loginID, stop, done)
				}()
			case "account/login/cancel":
				var params struct {
					LoginID string `json:"loginId"`
				}
				_ = json.Unmarshal(message.Params, &params)
				mu.Lock()
				stop, found := cancelled[params.LoginID]
				delete(cancelled, params.LoginID)
				mu.Unlock()
				status := "notFound"
				if found {
					close(stop)
					status = "canceled"
				}
				if werr := writeUsageFrame(out, map[string]any{"id": message.ID, "result": map[string]any{"status": status}}); werr != nil {
					return werr
				}
			default:
				if werr := answerCodex(dir, out, message.ID, message.Method, message.Params); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			return nil
		}
	}
}

// awaitCodexApproval waits until the owner approves the code, or the login is cancelled, or the
// input ends. An approval writes the session as auth.json of CODEX_HOME and completes the login.
func awaitCodexApproval(out io.Writer, device codexDevice, loginID string, stop, done <-chan struct{}) {
	completed := func(success bool) {
		_ = writeUsageFrame(out, map[string]any{"method": "account/login/completed", "params": map[string]any{
			"loginId": loginID, "success": success, "error": nil}})
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			completed(false)
			return
		case <-done:
			return
		case <-ticker.C:
			if _, err := os.Stat(device.Approve); device.Approve == "" || err != nil {
				continue
			}
			home := os.Getenv("CODEX_HOME")
			if home == "" || os.WriteFile(filepath.Join(home, "auth.json"), device.Session, 0o600) != nil {
				completed(false)
				return
			}
			completed(true)
			return
		}
	}
}
