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
// As the pinned program does, the stand-in ends a hook at its time limit, and a hook whose failure
// blocks (onFailure) denies a permission request when it fails: by its time limit or by an exit
// status other than 0 and 2. Otherwise a JSON output on any exit status other than 2 decides. Stop
// hooks continue a turn eight times in a row at most: the ninth block is overridden. A hook whose
// matcher does not match the tool's name does not run, and the program shows its own dialog.
//
// The stand-in writes native-gate-<session>.json beside itself with the decisions, the added context
// and the reasons of each continued turn.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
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

// nativeHookEntry is one hook of --settings.
type nativeHookEntry struct {
	Command   string `json:"command"`
	Timeout   int    `json:"timeout"`
	OnFailure string `json:"onFailure"`
}

// nativeHookSet runs the hooks of one session.
type nativeHookSet struct {
	// mu runs one hook at a time: the prompt hook of a prompt that the program queued runs beside
	// the turn (native_forms.go).
	mu       sync.Mutex
	commands map[string]nativeHookEntry
	matchers map[string]*regexp.Regexp
	session  string
	path     string
	record   nativeGateRecord
	// common holds the fields that every hook's input carries beside its own.
	common map[string]any
}

func newNativeHookSet(dir, settings, session string) *nativeHookSet {
	var parsed struct {
		Hooks map[string][]struct {
			Matcher string            `json:"matcher"`
			Hooks   []nativeHookEntry `json:"hooks"`
		} `json:"hooks"`
	}
	_ = json.Unmarshal([]byte(settings), &parsed)
	set := &nativeHookSet{
		commands: map[string]nativeHookEntry{}, matchers: map[string]*regexp.Regexp{}, session: session, path: filepath.Join(dir, "native-gate-"+session+".json"),
		record: nativeGateRecord{Decisions: []nativeDecision{}, Context: []string{}, Continued: []string{}},
	}
	for event, entries := range parsed.Hooks {
		if len(entries) == 1 && len(entries[0].Hooks) == 1 {
			set.commands[event] = entries[0].Hooks[0]
			if matcher, err := regexp.Compile(entries[0].Matcher); entries[0].Matcher != "" && err == nil {
				set.matchers[event] = matcher
			}
		}
	}
	return set
}

// run runs the hook of an event with its input and returns its output as JSON, or an empty map.
func (h *nativeHookSet) run(event string, extra map[string]any) (map[string]any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.commands[event]
	tool, _ := extra["tool_name"].(string)
	if matcher := h.matchers[event]; !ok || matcher != nil && !matcher.MatchString(tool) {
		return map[string]any{}, nil
	}
	limit := 600 * time.Second
	if entry.Timeout > 0 {
		limit = time.Duration(entry.Timeout) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cwd, _ := os.Getwd()
	input := map[string]any{"hook_event_name": event, "session_id": h.session, "cwd": cwd}
	for key, value := range h.common {
		input[key] = value
	}
	for key, value := range extra {
		input[key] = value
	}
	data, _ := json.Marshal(input)
	run := exec.CommandContext(ctx, "/bin/sh", "-c", entry.Command)
	run.Stdin = strings.NewReader(string(data))
	run.Stderr = os.Stderr
	run.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	run.Cancel = func() error { return syscall.Kill(-run.Process.Pid, syscall.SIGKILL) }
	out, err := run.Output()
	code := run.ProcessState.ExitCode()
	failed := ctx.Err() != nil || err != nil && code != 2
	if failed && entry.OnFailure == "block" {
		if event == "PermissionRequest" {
			return map[string]any{"hookSpecificOutput": map[string]any{"decision": map[string]any{"behavior": "deny"}}}, nil
		}
		return map[string]any{}, errors.New("The " + event + " hook failed.")
	}
	answer := map[string]any{}
	if ctx.Err() != nil || code == 2 || strings.TrimSpace(string(out)) == "" {
		return answer, nil
	}
	if json.Unmarshal(out, &answer) != nil {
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

// stop runs the Stop hook until it lets the turn end. The pinned program overrides the ninth block
// in a row and ends the turn; so does the stand-in. Each Stop hook names the turn's last answer.
func (h *nativeHookSet) stop(last string) {
	for n := range 9 {
		answer, _ := h.run("Stop", map[string]any{"stop_hook_active": n > 0, "last_assistant_message": last})
		reason, _ := answer["reason"].(string)
		if answer["decision"] != "block" || n == 8 {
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
