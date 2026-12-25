package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OpenCodeRole runs inside bubblewrap with only loopback networking. The
// keeper owns the other end of the socket and never gives the agent a key.
const OpenCodeRole = "opencode-local"

func prepareOpenCode(ctx context.Context, state, dir, model string, window *uint32, credential localCredential, denials *localDenials) (string, func(), error) {
	p, err := localModels(ctx, state, credential)
	id, ok := strings.CutPrefix(model, p.prefix)
	if err != nil || !ok || !slices.Contains(p.models, id) {
		return "", nil, localUnavailable
	}
	if *window == 0 {
		*window = p.windows[id]
	}
	if *window == 0 {
		*window = 32000
	}
	folder, err := os.MkdirTemp(dir, "oc-")
	if err != nil {
		return "", nil, acpSetupFailed
	}
	path := filepath.Join(folder, "m")
	listener, err := net.Listen("unix", path)
	if err != nil {
		_ = os.Remove(folder)
		return "", nil, acpSetupFailed
	}
	p.denials = denials
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: p.completions(id)}
	go server.Serve(listener)
	return path, func() { _ = server.Close(); _ = listener.Close(); _ = os.Remove(folder) }, nil
}

// The pinned adapter reports every reject_once as an owner decision.
// Correct only the tool result of a call that Studio itself refused.
// Bound the history even when the model never follows up.
type localDenials struct {
	mu  sync.Mutex
	ids []string
}

func (d *localDenials) readOnly(id string) {
	if d == nil || id == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.ids) == 128 {
		d.ids = d.ids[1:]
	}
	d.ids = append(d.ids, id)
}
func (d *localDenials) explain(fields map[string]json.RawMessage) {
	const denied = "The user rejected permission to use this specific tool call."
	if d == nil || !bytes.Contains(fields["messages"], []byte(denied)) {
		return
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(fields["messages"], &messages) != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, msg := range messages {
		var id, content string
		if string(msg["role"]) != `"tool"` || json.Unmarshal(msg["tool_call_id"], &id) != nil || !slices.Contains(d.ids, id) || json.Unmarshal(msg["content"], &content) != nil {
			continue
		}
		msg["content"], _ = json.Marshal(strings.Replace(content, denied, "Studio rejected this call because the assignment is read-only.", 1))
	}
	fields["messages"], _ = json.Marshal(messages)
}

func (p localProvider) completions(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.RequestURI != "/v1/chat/completions" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		// Forward a single unambiguous model key even for a direct socket
		// request with duplicate keys. Only a known read-only refusal is annotated.
		var fields map[string]json.RawMessage
		var model string
		if err != nil || json.Unmarshal(data, &fields) != nil || json.Unmarshal(fields["model"], &model) != nil || model != id {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		p.denials.explain(fields)
		data, err = json.Marshal(fields)
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		res, err := p.request(r.Context(), "POST", "/chat/completions", bytes.NewReader(data))
		if err != nil {
			http.Error(w, "Local model unavailable", http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			// Pass the overflow signal without copying upstream headers,
			// prompts, error details or credentials into the sandbox.
			body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			message := strings.ToLower(string(body))
			if res.StatusCode == 413 || strings.Contains(message, "context_length_exceeded") || strings.Contains(message, "exceed_context_size_error") || strings.Contains(message, "maximum context length") || strings.Contains(message, "exceeds the available context") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(400)
				io.WriteString(w, `{"error":{"code":400,"type":"exceed_context_size_error","message":"the request exceeds the available context size. try increasing the context size or enable context shift"}}`)
				return
			}
			http.Error(w, "Local model unavailable", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		buffer := make([]byte, 32<<10)
		for {
			n, err := res.Body.Read(buffer)
			if n > 0 {
				if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
					return
				}
				_ = http.NewResponseController(w).Flush()
			}
			if err != nil {
				return
			}
		}
	})
}

// OpenCodeMain serves only the model endpoint, inside this assignment's
// network namespace. OpenCode owns the prompt, tool loop and session store.
func OpenCodeMain(ctx context.Context, program, socket, model, limit, attachments string) int {
	window, err := strconv.Atoi(limit)
	if err != nil || window < 1024 || window > 10000000 {
		return 1
	}
	// Studio answers each request at the current permission level, including
	// changes during a session. The sandbox still bounds the visible paths.
	external := map[string]string{"*": "ask"}
	if attachments != "" {
		external[attachments+"/*"] = "allow"
	}
	provider, id, ok := strings.Cut(model, "/")
	if !ok || !localID.MatchString(id) || !strings.HasPrefix(provider, "local-") {
		return 1
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return 1
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	proxy := &httputil.ReverseProxy{Transport: transport, Rewrite: func(r *httputil.ProxyRequest) {
		r.Out.URL.Scheme = "http"
		r.Out.URL.Host = "local"
	}, FlushInterval: -1}
	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	config, _ := json.Marshal(map[string]any{
		"model": model, "small_model": model, "enabled_providers": []string{provider},
		"provider": map[string]any{provider: map[string]any{"name": "Local", "npm": "@ai-sdk/openai-compatible",
			"options": map[string]any{"baseURL": "http://" + listener.Addr().String() + "/v1", "apiKey": "local"},
			"models":  map[string]any{id: map[string]any{"name": id, "tool_call": true, "limit": map[string]int{"context": window, "output": min(4000, window/4)}}}}},
		// OpenCode 1.19.6 checks depth before permission, even for a
		// subtask that skips the normal task permission check.
		"subagent_depth": 0,
		"experimental":   map[string]bool{"continue_loop_on_deny": true},
		"permission":     map[string]any{"*": "ask", "task": "deny", "webfetch": "deny", "websearch": "deny", "skill": "deny", "external_directory": external},
		"share":          "disabled", "autoupdate": false, "snapshot": false, "formatter": false, "lsp": false,
	})
	// Only history survives a restart. Never load credentials, plugins or
	// configuration from the machine, an earlier assignment or the checkout.
	dir, err := os.MkdirTemp("", "oc-")
	if err != nil {
		return 1
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, program, "acp")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "OPENCODE_CONFIG_CONTENT="+string(config),
		"XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir, "XDG_STATE_HOME="+dir, "OPENCODE_TEST_MANAGED_CONFIG_DIR="+dir,
		"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", "OPENCODE_DISABLE_EXTERNAL_SKILLS=1", "OPENCODE_DISABLE_DEFAULT_PLUGINS=1",
		"OPENCODE_DISABLE_LSP_DOWNLOAD=1", "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_AUTOUPDATE=1")
	if cmd.Run() != nil {
		return 1
	}
	return 0
}
