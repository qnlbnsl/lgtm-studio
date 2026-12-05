package main

// The stand-in's part of the paired check of an interactive agent's tools (issue 1905).
//
// In the interactive run mode, the client launches the companion of Claude Code, its own terminal
// program, with --session-id or --resume. The stand-in plays that program when it runs as the copy
// claude in the scripts folder with one of these arguments. Like Claude Code, it starts each server
// of --mcp-config at its start, with the server's environment and references expanded from its own,
// and lists the server's tools. It then runs the SessionStart hook of its --settings. Each line of
// its terminal is a prompt: it runs UserPromptSubmit, calls list_workers on the first prompt when a
// server offers it, writes an answer, and runs Stop. /exit runs SessionEnd and ends the program.
//
// It writes native-<session>.json beside itself, with what it was given and what it saw, so that a
// check can read the tools of the interactive agent.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// nativeRecord is native-<session>.json.
type nativeRecord struct {
	Args    []string `json:"args"`
	Servers []string `json:"servers"`
	Status  string   `json:"status"`
	Tools   []string `json:"tools"`
	Allowed string   `json:"allowed"`
	// Started says that the SessionStart hook ran, and Prompts are the prompts that the program read.
	Started bool        `json:"started"`
	Prompts []string    `json:"prompts"`
	Call    *nativeCall `json:"call,omitempty"`
}

// nativeCall is the answer to the program's call of list_workers.
type nativeCall struct {
	Name    string `json:"name"`
	IsError bool   `json:"is_error"`
	Text    string `json:"text"`
}

// nativeMain plays the companion of Claude Code in the interactive run mode. It returns false for any
// other role.
func nativeMain(args []string) bool {
	if len(args) < 3 || filepath.Base(args[0]) != "claude" ||
		!slices.Contains(args[1:], "--session-id") && !slices.Contains(args[1:], "--resume") {
		return false
	}
	os.Exit(exitCode(playNative(filepath.Dir(args[0]), args[1:], os.Stdin, os.Stdout)))
	return true
}

// nativeFlag returns the value after a flag, or "".
func nativeFlag(args []string, name string) string {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func playNative(dir string, args []string, input io.Reader, output io.Writer) error {
	opening, source := "--session-id", "startup"
	if slices.Contains(args, "--resume") {
		opening, source = "--resume", "resume"
	}
	session := nativeFlag(args, opening)
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if session == "" || json.Unmarshal([]byte(nativeFlag(args, "--settings")), &settings) != nil ||
		len(settings.Hooks["SessionStart"]) != 1 || len(settings.Hooks["SessionStart"][0].Hooks) != 1 {
		return errors.New("The native program needs a session and its hooks.")
	}
	transcript, err := openNativeTranscript(session)
	if err != nil {
		return err
	}
	// Each event runs its own hook (native_hooks.go). Every hook names the transcript and the
	// permission mode, as the pinned program's hooks do.
	hooks := newNativeHookSet(dir, nativeFlag(args, "--settings"), session)
	hooks.common = map[string]any{"transcript_path": transcript.path, "permission_mode": nativeFlag(args, "--permission-mode")}
	hook := func(event string, extra map[string]string) error {
		values := make(map[string]any, len(extra))
		for key, value := range extra {
			values[key] = value
		}
		_, err := hooks.run(event, values)
		return err
	}

	record := nativeRecord{Args: args, Servers: []string{}, Tools: []string{}, Prompts: []string{}, Allowed: nativeFlag(args, "--allowedTools")}
	clients := nativeServers(nativeFlag(args, "--mcp-config"), &record)
	defer func() {
		for _, client := range clients {
			client.close()
		}
	}()
	path := filepath.Join(dir, "native-"+session+".json")
	write := func() {
		if data, err := json.Marshal(record); err == nil {
			_ = os.WriteFile(path+".new", data, 0o600)
			_ = os.Rename(path+".new", path)
		}
	}
	write()
	if err := hook("SessionStart", map[string]string{"source": source}); err != nil {
		return errors.New("The SessionStart hook failed.")
	}
	record.Started = true
	write()
	display := openNativeScreen(input, output)
	defer display.stop()
	display.show("stand-in program ready")

	reader := bufio.NewReader(input)
	called := false
	for {
		line, err := display.line(reader)
		text := strings.TrimSpace(strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "").Replace(line))
		if text == "/exit" {
			_ = hook("SessionEnd", map[string]string{"reason": "prompt_input_exit"})
			return nil
		}
		if text == "/clear" {
			if err := hooks.clear(&transcript); err != nil {
				return err
			}
			session = transcript.session
			display.show("stand-in program ready")
			continue
		}
		if text != "" {
			if command, shell := strings.CutPrefix(text, "!"); shell {
				if err := transcript.shell(command); err != nil {
					return err
				}
			} else {
				_ = hook("UserPromptSubmit", map[string]string{"prompt": text})
				if err := transcript.prompt(text); err != nil {
					return err
				}
			}
			hooks.common["prompt_id"] = fmt.Sprint(transcript.turn)
			record.Prompts = append(record.Prompts, text)
			write()
			// A first input holds the goal on its first line and the steps of the project's phase
			// after it, in one paste. The fixture's script is the goal.
			script, _, _ := strings.Cut(text, "\n")
			nativeModeTurn(dir, session, clients["lgtm"], script)
			if client := clients["lgtm"]; client != nil && !called && slices.Contains(record.Tools, "list_workers") {
				called = true
				record.Call = nativeCallTool(client, "list_workers")
				write()
			}
			if !hooks.tools(script, display, reader) {
				display.show("stand-in program ready")
				continue
			}
			if script == "Ask a fixture screen question" {
				if err := display.ask(reader); err != nil {
					return err
				}
			}
			if err := transcript.answer(text); err != nil {
				return err
			}
			display.show("answer to " + text)
			hooks.stop("answer to " + text)
		}
		if err != nil {
			return nil
		}
	}
}

// nativeServers starts each server of the --mcp-config value and lists its tools.
func nativeServers(value string, record *nativeRecord) map[string]*mcpClient {
	clients := map[string]*mcpClient{}
	if value == "" {
		return clients
	}
	var config struct {
		Servers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal([]byte(value), &config) != nil {
		record.Status = "unreadable"
		return clients
	}
	names := make([]string, 0, len(config.Servers))
	for name := range config.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	record.Status = "connected"
	for _, name := range names {
		entry := config.Servers[name]
		server := mcpServer{Name: name, Command: entry.Command, Args: entry.Args}
		for key, value := range entry.Env {
			server.Env = append(server.Env, mcpEnv{Name: key, Value: value})
		}
		record.Servers = append(record.Servers, name)
		client := startMCP(server, "", "", false)
		if client.status != "connected" {
			record.Status = "failed"
			client.close()
			continue
		}
		clients[name] = client
		reply, err := client.request("tools/list", map[string]any{}, mcpHandshakeLimit)
		var listed struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err != nil || reply.Error != nil || json.Unmarshal(reply.Result, &listed) != nil {
			record.Status = "failed"
			continue
		}
		for _, tool := range listed.Tools {
			record.Tools = append(record.Tools, tool.Name)
		}
	}
	return clients
}

// nativeCallTool calls a tool without arguments.
func nativeCallTool(client *mcpClient, name string) *nativeCall {
	call := &nativeCall{Name: name, IsError: true}
	reply, err := client.request("tools/call", map[string]any{"name": name, "arguments": map[string]any{}}, mcpCallLimit)
	if err != nil || reply.Error != nil {
		call.Text = "The call failed."
		return call
	}
	call.IsError, call.Text = mcpIsError(reply.Result), mcpText(reply.Result)
	return call
}
