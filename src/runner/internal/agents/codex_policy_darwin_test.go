package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// Test the installed, digest-verified adapter and Codex against a local model.
// The model asks for a read and a write in an empty disposable checkout.
func TestCodexSeatbeltAdapter(t *testing.T) {
	// Serial. This test uses the installed Codex adapter cache and the account home.
	cache := os.Getenv("STUDIO_TEST_CODEX_CACHE")
	if cache == "" {
		t.Skip("requires pinned Codex cache")
	}
	for _, level := range []linkv1.PermissionLevel{1, 3, 4} {
		t.Run(level.String(), func(t *testing.T) {
			// Serial. These launches use the same adapter cache.
			ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
			defer cancel()
			root, err := os.MkdirTemp("/private/tmp", "studio-policy-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(root)
			helper, _ := os.Executable()
			home, _ := os.UserHomeDir()
			repo := filepath.Join(root, "checkout")
			state := filepath.Join(root, "state")
			account := filepath.Join(state, "empty")
			for _, d := range []string{repo, account} {
				if err := os.MkdirAll(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(repo, "marker"), []byte("studio-marker-verified"), 0600); err != nil {
				t.Fatal(err)
			}
			iso := NewIsolation(ctx, IsolationOptions{StateFolder: state, Home: home, RunnerProgram: helper, SearchPath: "/bin:/usr/bin"})
			iso.record(sandbox.Result{Kind: sandbox.KindSeatbelt, State: sandbox.StateWorks, Program: sandbox.SandboxExec, CodexExternalSandbox: true})
			launch, err := newCodexResolver(ctx, cache)(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			launch, err = iso.startLaunch(launch, "start", repo, "", &linkv1.StartAgent{Harness: codexHarness, AgentId: "test", PermissionLevel: level})
			if err != nil {
				t.Fatal(err)
			}
			launch.SignIn = &harnessSignIn{Home: account}
			r := &Runner{ctx: ctx, dir: state, opts: Options{HelperExecutable: helper, toolsSocket: filepath.Join(root, "tools")}}
			defer func() { cancel(); r.workers.Wait() }()
			done, err := r.prepareExternalCodex(&launch, &acpSessionSetup{})
			if err != nil {
				t.Fatal(err)
			}
			defer done()
			var count atomic.Int32
			var read atomic.Bool
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if !strings.HasSuffix(req.URL.Path, "/responses") {
					http.NotFound(w, req)
					return
				}
				body, _ := io.ReadAll(req.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				send := func(event string, data any) {
					raw, _ := json.Marshal(data)
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
				}
				step := count.Add(1)
				send("response.created", map[string]any{"type": "response.created", "response": map[string]string{"id": fmt.Sprint("r", step)}})
				if step == 1 {
					args, _ := json.Marshal(map[string]any{"cmd": "cat marker; touch edit-check", "login": false})
					send("response.output_item.done", map[string]any{"type": "response.output_item.done", "item": map[string]string{"type": "function_call", "call_id": "call_1", "name": "exec_command", "arguments": string(args)}})
				} else {
					read.Store(strings.Contains(string(body), "studio-marker-verified"))
					send("response.output_item.done", map[string]any{"type": "response.output_item.done", "item": map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "done"}}}})
				}
				send("response.completed", map[string]any{"type": "response.completed", "response": map[string]string{"id": fmt.Sprint("r", step)}})
			}))
			defer model.Close()
			launch.Sandbox.ModelProxyPort = model.Listener.Addr().(*net.TCPAddr).Port
			env, ok := guardEnvironment([]string{"PATH=/usr/bin:/bin", "HOME=" + home, "SHELL=/bin/sh", "LANG=C.UTF-8"}, launch)
			if !ok || !validGuardLaunch(launch) {
				t.Fatal("guard rejected launch")
			}
			for i, v := range env {
				if strings.HasPrefix(v, "CODEX_CONFIG=") {
					env[i] = `CODEX_CONFIG={"model_provider":"studio","model":"gpt-5.4","model_providers":{"studio":{"name":"Studio","wire_api":"responses","base_url":"` + model.URL + `/v1"}}}`
				}
			}
			dir, err := os.Open(repo)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			cmd, plan, err := sandboxCommand(launch, env, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			cmd.Dir = repo
			in, _ := cmd.StdinPipe()
			out, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			stop := context.AfterFunc(ctx, func() { cmd.Process.Kill() })
			defer func() { stop(); in.Close(); cmd.Process.Kill(); cmd.Wait() }()
			scan := bufio.NewScanner(out)
			scan.Buffer(nil, 8<<20)
			call := func(id int, method string, params any) map[string]any {
				t.Helper()
				if err := json.NewEncoder(in).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
					t.Fatal(err)
				}
				for scan.Scan() {
					var resp struct {
						ID     int
						Result map[string]any
						Error  *struct{ Message string }
					}
					if json.Unmarshal(scan.Bytes(), &resp) != nil || resp.ID != id {
						continue
					}
					if resp.Error != nil {
						t.Fatalf("%s: %.240s", method, resp.Error.Message)
					}
					return resp.Result
				}
				t.Fatalf("adapter closed during %s, calls %d: %v", method, count.Load(), scan.Err())
				return nil
			}
			call(1, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
			session := call(2, "session/new", map[string]any{"cwd": repo, "mcpServers": []any{}})["sessionId"]
			call(3, "session/set_mode", map[string]any{"sessionId": session, "modeId": harnessPermissionMode("codex", level)})
			call(4, "session/prompt", map[string]any{"sessionId": session, "prompt": []any{map[string]string{"type": "text", "text": "check the marker"}}})
			_, err = os.Stat(filepath.Join(repo, "edit-check"))
			if !read.Load() || (level == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && !os.IsNotExist(err)) || (level != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && err != nil) {
				t.Fatalf("read=%t write=%t model calls=%d", read.Load(), err == nil, count.Load())
			}
		})
	}
}
