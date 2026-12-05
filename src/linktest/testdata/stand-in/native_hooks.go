package main

// The stand-in's part of the hooks of an interactive agent (item X2 of
// docs/specs/2026-12-04-interactive-parity-design.md).
//
// Each event of --settings runs its own hook command, which runs the client program by its full
// path. The stand-in gives each hook the input that the pinned program's documentation describes,
// and honours its output: a permission hook allows or denies a tool call, the hook after a tool call
// adds context, and a Stop hook that blocks continues the turn with its reason. A prompt holds tool
// calls as parts "ASK <command>", separated by semicolons; each is a call of the tool Bash.
//
// The stand-in writes native-gate-<session>.json beside itself with the decisions, the added context
// and the reasons of each continued turn.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// nativeGateRecord is native-gate-<session>.json.
type nativeGateRecord struct {
	Decisions []nativeDecision `json:"decisions"`
	Context   []string         `json:"context"`
	Continued []string         `json:"continued"`
}

// nativeDecision is the answer of the permission hook to one call.
type nativeDecision struct {
	Command  string `json:"command"`
	Behavior string `json:"behavior"`
	Message  string `json:"message"`
}

// nativeHookSet runs the hooks of one session.
type nativeHookSet struct {
	commands map[string]string
	session  string
	path     string
	record   nativeGateRecord
	// common holds the fields that every hook's input carries beside its own.
	common map[string]any
}

func newNativeHookSet(dir, settings, session string) *nativeHookSet {
	var parsed struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	_ = json.Unmarshal([]byte(settings), &parsed)
	set := &nativeHookSet{
		commands: map[string]string{}, session: session, path: filepath.Join(dir, "native-gate-"+session+".json"),
		record: nativeGateRecord{Decisions: []nativeDecision{}, Context: []string{}, Continued: []string{}},
	}
	for event, entries := range parsed.Hooks {
		if len(entries) == 1 && len(entries[0].Hooks) == 1 {
			set.commands[event] = entries[0].Hooks[0].Command
		}
	}
	return set
}

// run runs the hook of an event with its input and returns its output as JSON, or an empty map.
func (h *nativeHookSet) run(event string, extra map[string]any) (map[string]any, error) {
	command, ok := h.commands[event]
	if !ok {
		return map[string]any{}, nil
	}
	cwd, _ := os.Getwd()
	input := map[string]any{"hook_event_name": event, "session_id": h.session, "cwd": cwd}
	for key, value := range h.common {
		input[key] = value
	}
	for key, value := range extra {
		input[key] = value
	}
	data, _ := json.Marshal(input)
	run := exec.Command("/bin/sh", "-c", command)
	run.Stdin = strings.NewReader(string(data))
	run.Stderr = os.Stderr
	out, err := run.Output()
	if err != nil {
		return map[string]any{}, errors.New("The " + event + " hook failed.")
	}
	answer := map[string]any{}
	if strings.TrimSpace(string(out)) != "" && json.Unmarshal(out, &answer) != nil {
		return map[string]any{}, errors.New("The " + event + " hook printed no JSON.")
	}
	return answer, nil
}

// tools makes the tool calls of a prompt.
func (h *nativeHookSet) tools(text string) {
	for _, part := range strings.Split(text, ";") {
		command, ok := strings.CutPrefix(strings.TrimSpace(part), "ASK ")
		if !ok || command == "" {
			continue
		}
		tool := map[string]any{"command": command, "description": "Run " + command}
		answer, _ := h.run("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": tool})
		specific, _ := answer["hookSpecificOutput"].(map[string]any)
		decision, _ := specific["decision"].(map[string]any)
		behavior, _ := decision["behavior"].(string)
		message, _ := decision["message"].(string)
		h.record.Decisions = append(h.record.Decisions, nativeDecision{Command: command, Behavior: behavior, Message: message})
		h.write()
		if behavior != "allow" {
			continue
		}
		after, _ := h.run("PostToolUse", map[string]any{
			"tool_name": "Bash", "tool_input": tool, "tool_response": map[string]any{"stdout": "ok"}, "tool_use_id": "toolu_" + command,
		})
		if specific, _ := after["hookSpecificOutput"].(map[string]any); specific != nil {
			if context, _ := specific["additionalContext"].(string); context != "" {
				h.record.Context = append(h.record.Context, context)
				h.write()
			}
		}
	}
}

// stop runs the Stop hook until it lets the turn end. The pinned program ends the turn after eight
// continuations in a row; so does the stand-in. Each Stop hook names the turn's last answer.
func (h *nativeHookSet) stop(last string) {
	for range 8 {
		answer, _ := h.run("Stop", map[string]any{"stop_hook_active": false, "last_assistant_message": last})
		reason, _ := answer["reason"].(string)
		if answer["decision"] != "block" {
			return
		}
		h.record.Continued = append(h.record.Continued, reason)
		h.write()
	}
}

func (h *nativeHookSet) write() {
	if data, err := json.Marshal(h.record); err == nil {
		_ = os.WriteFile(h.path+".new", data, 0o600)
		_ = os.Rename(h.path+".new", h.path)
	}
}
