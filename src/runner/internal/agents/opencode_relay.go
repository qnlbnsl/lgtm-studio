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
	"strings"
	"time"
)

// OpenCodeRole runs inside bubblewrap with only loopback networking. The
// keeper owns the other end of the socket and never gives the agent a key.
const OpenCodeRole = "opencode-local"

func prepareOpenCode(ctx context.Context, state, dir, model string) (string, func(), error) {
	p, err := localModels(ctx, state)
	id, ok := strings.CutPrefix(model, p.prefix)
	if err != nil || !ok || !slices.Contains(p.models, id) {
		return "", nil, localUnavailable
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
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: p.completions(id)}
	go server.Serve(listener)
	return path, func() { _ = server.Close(); _ = listener.Close(); _ = os.Remove(folder) }, nil
}

func (p localProvider) completions(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.RequestURI != "/v1/chat/completions" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		// Forward a single unambiguous model key even for a direct socket
		// request with duplicate keys. Message and tool payloads stay opaque.
		var fields map[string]json.RawMessage
		var model string
		if err != nil || json.Unmarshal(data, &fields) != nil || json.Unmarshal(fields["model"], &model) != nil || model != id {
			w.WriteHeader(http.StatusForbidden)
			return
		}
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
func OpenCodeMain(ctx context.Context, program, socket, model string) int {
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
			"models":  map[string]any{id: map[string]any{"name": id, "tool_call": true, "limit": map[string]int{"context": 32000, "output": 4000}}}}},
		"permission": map[string]string{"*": "ask", "task": "deny", "webfetch": "deny", "websearch": "deny", "skill": "deny", "external_directory": "deny"},
		"share":      "disabled", "autoupdate": false, "snapshot": false, "formatter": false, "lsp": false,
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
