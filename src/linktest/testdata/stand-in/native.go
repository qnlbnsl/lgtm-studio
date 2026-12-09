package main

// The stand-in's part of the paired check of an interactive agent's tools (issue 1905).
//
// In the interactive run mode, the client launches the companion of Claude Code, its own terminal
// program, with --session-id or --resume. The stand-in plays that program when it runs as the copy
// claude in the scripts folder with one of these arguments. Like Claude Code, it starts each server
// of --mcp-config at its start, with the server's environment and references expanded from its own,
// and lists the server's tools. It then runs the SessionStart hook of its --settings. Each line of
// its terminal is a prompt: it runs UserPromptSubmit, calls list_workers on the first prompt when a
// server offers it, writes an answer, and runs Stop. /exit runs SessionEnd and ends the program. A
// prompt's form and a prompt submitted during a turn follow the pinned program (native_forms.go).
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
	"sync"
	"time"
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
	// Ended is the reason of the SessionEnd hook, when the program ended on /exit.
	Ended string `json:"ended,omitempty"`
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
	if model := nativeFlag(args, "--model"); model != "" {
		transcript.model = model
	}
	// Each event runs its own hook (native_hooks.go). Every hook names the transcript and the
	// permission mode, as the pinned program's hooks do.
	hooks := newNativeHookSet(dir, nativeFlag(args, "--settings"), session)
	hooks.common = map[string]any{"transcript_path": transcript.path, "permission_mode": nativeFlag(args, "--permission-mode")}
	if effort := nativeFlag(args, "--effort"); effort != "" {
		hooks.common["model"] = transcript.model
		hooks.common["effort"] = map[string]string{"level": effort}
	}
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
	display.editorLog = filepath.Join(dir, "native-editor-"+session+".jsonl")
	defer display.stop()
	display.show("stand-in program ready")

	reader := bufio.NewReader(input)
	var ending sync.Once
	end := func() {
		ending.Do(func() {
			_ = hook("SessionEnd", map[string]string{"reason": "prompt_input_exit"})
			record.Ended = "prompt_input_exit"
			write()
		})
	}
	prompts := readNativePrompts(display, func() (string, bool, error) { return display.line(reader) }, func(text string, pasted bool) {
		_ = hook("UserPromptSubmit", map[string]string{"prompt": nativeReported(text)})
	}, func() {
		// /exit during a turn ends the program at once, as the pinned program does.
		end()
		for _, client := range clients {
			client.close()
		}
		display.stop()
		os.Exit(0)
	})
	called := false
	for {
		entry, queued := prompts.next()
		text := entry.text
		if strings.TrimSpace(text) == "/exit" {
			end()
			return nil
		}
		if strings.TrimSpace(text) == "/clear" {
			if err := hooks.clear(&transcript); err != nil {
				return err
			}
			session = transcript.session
			display.show("stand-in program ready")
			continue
		}
		if strings.TrimSpace(text) == "/compact" {
			recordNativeCommand(dir, session, text)
			transcript.turn++
			if err := transcript.appendRow("system", "compact", nil, map[string]any{
				"subtype": "compact_boundary", "compactMetadata": map[string]string{"trigger": "manual"},
			}); err != nil {
				return err
			}
			display.show("stand-in program ready")
			continue
		}
		// The pinned program runs a text that begins with ! as a shell command, with no prompt hook
		// (an owner's shell command, issue 1913 part B). The keeper never types such a text or
		// another command for a message: the stand-in records each one, and it refuses every
		// command other than the commands handled here.
		command, shell := strings.CutPrefix(text, "!")
		if shell {
			recordNativeCommand(dir, session, text)
		} else if nativeCommandText(text) {
			refuseNativeCommand(dir, session, text)
		}
		if !queued && nativeDropped(dir, text) {
			display.show("stand-in program ready")
			continue
		}
		if text != "" {
			if shell {
				if err := transcript.shell(command); err != nil {
					return err
				}
			} else {
				if !queued {
					// At idle the program gives the prompt a new identifier, which its hook, the
					// record of the prompt and the turn's Stop name. The hook of a prompt that the
					// program queued during a turn named the running turn's identifier.
					hooks.set("prompt_id", fmt.Sprint(transcript.turn+1))
					if nativeModeSlow.MatchString(text) {
						display.show("stand-in program ready")
						_, _ = hooks.runLate(nativeSlowHook, "UserPromptSubmit", map[string]any{"prompt": nativeReported(text)})
						// The turn works on, so the prompt hooks of what the program queued meanwhile
						// run before its Stop, as the pinned program runs them at once.
						time.Sleep(nativeSlowHook)
					} else {
						_ = hook("UserPromptSubmit", map[string]string{"prompt": nativeReported(text)})
					}
				}
				if err := transcript.prompt(nativeReported(text), queued); err != nil {
					return err
				}
			}
			record.Prompts = append(record.Prompts, text)
			if queued {
				// Every prompt that waited runs in this turn, each with a record of its own.
				for _, more := range prompts.delivered() {
					if err := transcript.prompt(nativeReported(more), true); err != nil {
						return err
					}
					record.Prompts = append(record.Prompts, more)
				}
			}
			hooks.set("prompt_id", fmt.Sprint(transcript.turn))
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
			if !hooks.tools(script, display) {
				display.show("stand-in program ready")
				continue
			}
			if nativeToolCalls(script) {
				// The tool call delivers the prompts that wait inside this turn.
				for _, inside := range prompts.delivered() {
					if err := transcript.absorbed(nativeReported(inside)); err != nil {
						return err
					}
					record.Prompts = append(record.Prompts, inside)
					write()
				}
			}
			if script == "Ask a fixture screen question" {
				if err := display.ask(prompts.answer); err != nil {
					return err
				}
			}
			if err := transcript.answer(text); err != nil {
				return err
			}
			display.show("answer to " + text)
			hooks.stop("answer to " + text)
		}
		if entry.err != nil {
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
