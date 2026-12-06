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
	"fmt"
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
	Decisions         []nativeDecision `json:"decisions"`
	Context           []string         `json:"context"`
	Continued         []string         `json:"continued"`
	ModelHookMessages []string         `json:"model_hook_messages"`
}

// nativeHookTrace is one hook that ran.
type nativeHookTrace struct {
	Event    string `json:"event"`
	PromptID string `json:"prompt_id"`
	// Prompt is the prompt that a UserPromptSubmit hook named, with the keeper's marker line, so
	// that a check can read the receipt of a delivery.
	Prompt string `json:"prompt,omitempty"`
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
	// trace is the event and the prompt identifier of each hook that ran, in order, which the
	// stand-in writes to hooks-<session>.json beside itself, so that a check can read the identifiers
	// that the program gave its hooks (finding 9 of the review of x8). traceMu guards it: a permission
	// hook runs beside the other hooks.
	traceMu   sync.Mutex
	trace     []nativeHookTrace
	tracePath string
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
		record:    nativeGateRecord{Decisions: []nativeDecision{}, Context: []string{}, Continued: []string{}},
		tracePath: filepath.Join(dir, "hooks-"+session+".json"),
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

// set changes a field that every hook's input carries, between two hooks.
func (h *nativeHookSet) set(key, value string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.common[key] = value
}

// run runs the hook of an event with its input and returns its output as JSON, or an empty map.
func (h *nativeHookSet) run(event string, extra map[string]any) (map[string]any, error) {
	// The hook of a permission request does not take the lock (runContext): it stays alive while the
	// owner answers the program's own dialog, and the call's PostToolUse hook runs beside it.
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runContext(context.Background(), event, extra)
}

// runLate runs the hook of an event after a delay, and no other hook runs before it: the prompt hook
// of a prompt that the program queued meanwhile waits for it (native_mode.go, "slow-hook").
func (h *nativeHookSet) runLate(delay time.Duration, event string, extra map[string]any) (map[string]any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	time.Sleep(delay)
	return h.runContext(context.Background(), event, extra)
}

func (h *nativeHookSet) runContext(parent context.Context, event string, extra map[string]any) (map[string]any, error) {
	entry, ok := h.commands[event]
	tool, _ := extra["tool_name"].(string)
	if matcher := h.matchers[event]; !ok || matcher != nil && !matcher.MatchString(tool) {
		return map[string]any{}, nil
	}
	limit := 600 * time.Second
	if entry.Timeout > 0 {
		limit = time.Duration(entry.Timeout) * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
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
	id, _ := input["prompt_id"].(string)
	prompt, _ := input["prompt"].(string)
	h.traceMu.Lock()
	h.trace = append(h.trace, nativeHookTrace{Event: event, PromptID: id, Prompt: prompt})
	if data, err := json.Marshal(h.trace); err == nil {
		_ = os.WriteFile(h.tracePath+".new", data, 0o600)
		_ = os.Rename(h.tracePath+".new", h.tracePath)
	}
	h.traceMu.Unlock()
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
			message := fmt.Sprintf("[%s]: failed; blocking because onFailure is \"block\"", entry.Command)
			return fixturePermissionAnswer("deny", message), nil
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

func fixturePermissionAnswer(behavior, message string) map[string]any {
	return map[string]any{"hookSpecificOutput": map[string]any{"decision": map[string]any{"behavior": behavior, "message": message}}}
}

// permission runs the permission hook of a call. As the pinned program does (the runs
// x7b_terminal_enter, x7b_terminal_escape and x7b_terminal_no of issue 1913), the stand-in draws
// its own dialog half a second into a hook that still waits. Enter or 1 allows there, and Escape
// or 4 refuses. An answer in the dialog leaves the hook's process running: the program neither
// ends it nor tells it anything. The second result says that the dialog gave the answer.
func (h *nativeHookSet) permission(extra map[string]any, display *nativeScreen) (map[string]any, bool) {
	result := make(chan map[string]any, 1)
	go func() {
		answer, _ := h.runContext(context.Background(), "PermissionRequest", extra)
		result <- answer
	}()
	delay := time.NewTimer(500 * time.Millisecond)
	defer delay.Stop()
	select {
	case answer := <-result:
		return answer, false
	case <-delay.C:
	}
	if display.terminal == nil {
		return <-result, false
	}
	// The reader of the editor (native_forms.go) passes each key to the dialog while it shows.
	keys := make(chan byte, 64)
	display.mu.Lock()
	display.keys = keys
	fmt.Fprint(display.output, "\x1b[2J\x1b[H Bash command\r\n Do you want to proceed?\r\n ❯ 1. Yes\r\n   4. No\r\n\r\n Esc to cancel · Tab to amend")
	display.mu.Unlock()
	defer func() {
		display.mu.Lock()
		display.keys = nil
		display.mu.Unlock()
	}()
	for {
		var key byte
		select {
		case answer := <-result:
			return answer, false
		case key = <-keys:
		}
		var behavior string
		switch key {
		case '\r', '\n', '1':
			behavior = "allow"
		case '\x1b', '4':
			behavior = "deny"
		default:
			continue
		}
		return fixturePermissionAnswer(behavior, "Answered in the terminal."), true
	}
}

// tools makes the tool calls of a prompt. It reports false when the owner refused a call in the
// program's own dialog: the pinned program then interrupts the turn and runs no further hook.
func (h *nativeHookSet) tools(text string, display *nativeScreen) bool {
	for _, part := range strings.Split(text, ";") {
		command, ok := strings.CutPrefix(strings.TrimSpace(part), "ASK ")
		if !ok || command == "" {
			continue
		}
		tool := map[string]any{"command": command, "description": "Run " + command}
		answer, terminal := h.permission(map[string]any{"tool_name": "Bash", "tool_input": tool}, display)
		specific, _ := answer["hookSpecificOutput"].(map[string]any)
		decision, _ := specific["decision"].(map[string]any)
		behavior, _ := decision["behavior"].(string)
		message, _ := decision["message"].(string)
		if strings.HasPrefix(message, "[") {
			h.record.ModelHookMessages = append(h.record.ModelHookMessages, message)
		}
		h.record.Decisions = append(h.record.Decisions, nativeDecision{Command: command, Behavior: behavior, Message: message})
		h.write()
		if behavior != "allow" {
			if terminal {
				return false
			}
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
	return true
}

// stop runs the Stop hook until it lets the turn end. The pinned program overrides the ninth block
// in a row and ends the turn; so does the stand-in. Each Stop hook names the turn's last answer.
func (h *nativeHookSet) stop(last string) {
	for n := range 9 {
		answer, _ := h.run("Stop", map[string]any{"stop_hook_active": n > 0, "last_assistant_message": last})
		reason, _ := answer["reason"].(string)
		if answer["decision"] != "block" {
			return
		}
		h.record.ModelHookMessages = append(h.record.ModelHookMessages,
			fmt.Sprintf("Stop hook blocking error from command: %q: %s", h.commands["Stop"].Command, reason))
		if n == 8 {
			h.write()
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
