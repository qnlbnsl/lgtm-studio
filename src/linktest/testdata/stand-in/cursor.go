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
	"runtime"
	"slices"
	"strings"
)

const cursorToolServer = "stand-in-cursor-tool"

const cursorLoginDocument = `{"accessToken":"fixture-cursor-terminal-access","refreshToken":"fixture-cursor-terminal-refresh"}`

func isCursorStep(step call) bool {
	return step.Server == cursorToolServer || strings.HasPrefix(step.Tool, "cursor/")
}

// cursorLogin plays the terminal handshake. Enter stands in for completing the browser
// flow, so the check can observe the address before the synthetic credential appears.
func cursorLogin(input io.Reader, output io.Writer) error {
	home := os.Getenv("CURSOR_CONFIG_DIR")
	if home == "" || !filepath.IsAbs(home) || os.Getenv("NO_BROWSER") != "1" || os.Getenv("CURSOR_API_KEY") != "" {
		return errors.New("The Cursor terminal did not get its private login environment.")
	}
	if _, err := fmt.Fprintln(output, "Open http://127.0.0.1/cursor-fixture-login"); err != nil {
		return err
	}
	if _, err := bufio.NewReader(input).ReadString('\n'); err != nil {
		return err
	}
	path := cursorStandInAuth(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(cursorLoginDocument), 0o600)
}

func cursorStandInAuth(home string) string {
	if runtime.GOOS == "linux" {
		return filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "cursor", "auth.json")
	}
	return filepath.Join(home, ".cursor", "auth.json")
}

// cursorSignInStart records only the digest of the key and the paths the harness sees.
func cursorSignInStart(data []byte, cfg *config) error {
	var cursor struct {
		KeySHA256  string `json:"cursor_key_sha256"`
		CheckLogin bool   `json:"cursor_check_login"`
	}
	if json.Unmarshal(data, &cursor) != nil || cursor.KeySHA256 == "" {
		return nil
	}
	home := os.Getenv("CURSOR_CONFIG_DIR")
	digest := methodDigest(os.Getenv("CURSOR_API_KEY"))
	cfg.SignedOut = digest != cursor.KeySHA256
	if cursor.CheckLogin && os.Getenv("CURSOR_API_KEY") == "" {
		document, err := os.ReadFile(cursorStandInAuth(home))
		cfg.SignedOut = err != nil || !bytes.Equal(document, []byte(cursorLoginDocument))
	}
	if cfg.Marks == "" {
		return nil
	}
	_, authErr := os.Stat(cursorStandInAuth(home))
	observation, err := json.Marshal(map[string]any{
		"key_sha256": digest, "config_dir": home, "xdg_config_home": os.Getenv("XDG_CONFIG_HOME"),
		"credential_store": os.Getenv("AGENT_CLI_CREDENTIAL_STORE"), "auth_file_absent": errors.Is(authErr, os.ErrNotExist),
	})
	if err != nil {
		return err
	}
	return os.WriteFile(cfg.Marks+"cursor-launch.json", observation, 0o600)
}

// cursorToolConfig reads the file used by Cursor's Agent Client Protocol process.
func cursorToolConfig() ([]mcpServer, []string) {
	home := os.Getenv("CURSOR_CONFIG_DIR")
	if home == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".cursor", "mcp.json"))
	if err != nil {
		return nil, nil
	}
	var toolConfig struct {
		Servers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &toolConfig) != nil {
		return nil, nil
	}
	var settings struct {
		Permissions struct{ Allow []string }
	}
	data, err = os.ReadFile(filepath.Join(home, "cli-config.json"))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		return nil, nil
	}
	var servers []mcpServer
	var allowed []string
	for name, entry := range toolConfig.Servers {
		server := mcpServer{Name: name, Command: entry.Command, Args: entry.Args}
		for key, value := range entry.Env {
			server.Env = append(server.Env, mcpEnv{Name: key, Value: value})
		}
		servers = append(servers, server)
		if slices.Contains(settings.Permissions.Allow, "Mcp("+name+":*)") {
			allowed = append(allowed, "mcp__"+name+"__*")
		}
	}
	return servers, allowed
}

// cursorStep sends a synthetic extension request using the shapes of the pinned implementation.
// The observed preflight did not send either extension.
func (s *standIn) cursorStep(current *turn, step call) bool {
	if step.Server == cursorToolServer {
		s.mu.Lock()
		if len(s.servers) == 1 {
			step.Server = s.servers[0].Name
		}
		s.mu.Unlock()
		return s.callTool(current, step)
	}
	s.mu.Lock()
	s.requests++
	id := json.RawMessage(fmt.Sprintf("%q", fmt.Sprintf("cursor-fixture-%d", s.requests)))
	answer := make(chan frame, 1)
	s.waiting[string(id)] = answer
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiting, string(id))
		s.mu.Unlock()
	}()
	if err := s.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": step.Tool, "params": step.Arguments}); err != nil {
		return false
	}
	for {
		s.mu.Lock()
		ended, changed := current.finished || current.cancelled, current.changed
		s.mu.Unlock()
		if ended {
			return false
		}
		select {
		case reply := <-answer:
			return len(reply.Error) == 0 && os.WriteFile(s.cfg.Marks+step.Result, reply.Result, 0o600) == nil
		case <-changed:
		}
	}
}
