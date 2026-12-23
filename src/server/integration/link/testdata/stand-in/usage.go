package main

// The stand-in's parts of the paired checks of account usage (stage 1, part 4,
// docs/specs/2026-12-01-account-usage-design.md).
//
// The client reads an account through two programs that the pinned adapters carry, and the stand-in
// plays both when the scripts folder holds a copy of it under their names:
//
//   - claude, the companion of Claude Code. The client starts it for a control-only exchange on
//     standard input and output. It answers the control request initialize with the account's
//     address and organization, and get_usage with the plan windows, as the pinned SDK 0.3.331
//     declares them. It reads both from usage-claude.json beside itself.
//   - codex app-server, the pinned Codex 0.172.0. It answers initialize, account/read and
//     account/rateLimits/read from usage-codex.json beside itself. A request standin/echo makes it
//     write the request's parameters as one frame, so that a Codex adapter can make it send a limit
//     update through the client's relay.
//
// An adapter's configuration may hold usage turns. Each prompt's reply then carries the turn's
// token counts in _meta.quota.model_usage, as both pinned adapters send them, and may end the turn
// with no usage left in the shape of the AIR extension. Before the reply, a Claude Code turn sends
// its rate-limit events in usage_update frames under _meta["_claude/rateLimit"], and a Codex turn
// starts CODEX_PATH app-server, as the pinned adapter 2.12.1 starts Codex, and has it send
// account/rateLimits/updated. Every program appends what it was asked to a log file beside the
// scripts, so a check can count the reads.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const (
	usageClaudeAnswers = "usage-claude.json"
	usageCodexAnswers  = "usage-codex.json"
	usageClaudeLog     = "usage-claude.log"
	usageCodexLog      = "usage-codex.log"
	// usageEchoMethod asks the Codex stand-in to write its parameters as a frame.
	usageEchoMethod = "standin/echo"
	// usageChildLimit bounds the wait of a Codex turn for its limit updates to return.
	usageChildLimit = 20 * time.Second
)

// usageClaude is the account that the companion of Claude Code reports. Usage is the response of
// get_usage as it is; null makes the control fail.
type usageClaude struct {
	Email        string          `json:"email"`
	Organization string          `json:"organization"`
	Usage        json.RawMessage `json:"usage"`
}

// usageCodex is the account that the Codex stand-in reports. Type is the account's type in
// account/read, and empty means signed out. Limits is the result of account/rateLimits/read
// as it is.
type usageCodex struct {
	Type   string          `json:"type"`
	Limits json.RawMessage `json:"limits"`
}

// usageConfig is the part of an adapter's configuration that the paired checks of usage add.
type usageConfig struct {
	Codex     bool         `json:"codex"`
	SessionID string       `json:"session_id"`
	Usage     *promptUsage `json:"usage"`
}

type promptUsage struct {
	Turns []usageTurn `json:"turns"`
}

func (u *promptUsage) exhausted(turn int) bool {
	return u != nil && turn < len(u.Turns) && u.Turns[turn].NoUsageLeft
}

// usageTurn is what one prompt's reply reports. A prompt beyond the list reports nothing.
type usageTurn struct {
	// Quota is _meta.quota.model_usage of the prompt's reply.
	Quota []json.RawMessage `json:"quota,omitempty"`
	// NoUsageLeft ends the turn as the adapter does when the account has no usage left.
	NoUsageLeft bool `json:"no_usage_left,omitempty"`
	// RateLimits are the forwarded rate-limit events of Claude Code, each the value of
	// _meta["_claude/rateLimit"].
	RateLimits []json.RawMessage `json:"rate_limits,omitempty"`
	// CodexUpdates are the rateLimits of account/rateLimits/updated that Codex sends.
	CodexUpdates []json.RawMessage `json:"codex_updates,omitempty"`
}

// usageMain runs a role of the usage checks, and reports false when the arguments ask for none.
func usageMain(args []string) bool {
	switch {
	case len(args) > 0 && filepath.Base(args[0]) == "claude":
		os.Exit(exitCode(serveClaudeUsage(filepath.Dir(args[0]), os.Stdin, os.Stdout)))
	case len(args) > 1 && filepath.Base(args[0]) == "codex" && args[1] == "app-server":
		os.Exit(exitCode(serveCodexUsage(filepath.Dir(args[0]), os.Stdin, os.Stdout)))
	case len(args) == 2:
		data, err := os.ReadFile(args[1])
		var cfg usageConfig
		if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Usage == nil {
			return false
		}
		writer := &usageWriter{out: os.Stdout, cfg: cfg, session: cfg.SessionID}
		os.Exit(exitCode(run(args[1], os.Stdin, writer)))
	}
	return false
}

func exitCode(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// appendUsageLog appends one line to a log file of the usage stand-ins.
func appendUsageLog(dir, name, line string) {
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(line + "\n")
}

func readUsageAnswers(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, into) != nil {
		return errors.New("Could not read the usage answers.")
	}
	return nil
}

func writeUsageFrame(out io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}

// serveClaudeUsage answers the control requests of a control-only exchange until the input ends.
// It sends no message of its own, as the pinned companion sends none before a user turn.
func serveClaudeUsage(dir string, input io.Reader, output io.Writer) error {
	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var message struct {
				Type      string `json:"type"`
				RequestID string `json:"request_id"`
				Request   struct {
					Subtype string `json:"subtype"`
				} `json:"request"`
			}
			if json.Unmarshal(line, &message) != nil {
				return errors.New("The companion received a line that is not JSON.")
			}
			appendUsageLog(dir, usageClaudeLog, message.Type+" "+message.Request.Subtype)
			if message.Type == "control_request" {
				if err := answerClaudeControl(dir, output, message.RequestID, message.Request.Subtype); err != nil {
					return err
				}
			}
		}
		if err != nil {
			return nil
		}
	}
}

func answerClaudeControl(dir string, output io.Writer, id, subtype string) error {
	var answers usageClaude
	failure := map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "error", "request_id": id, "error": "unsupported"}}
	if readUsageAnswers(filepath.Join(dir, usageClaudeAnswers), &answers) != nil {
		return writeUsageFrame(output, failure)
	}
	var response any
	switch subtype {
	case "initialize":
		response = map[string]any{"commands": []any{}, "account": map[string]any{
			"email": answers.Email, "organization": answers.Organization}}
	case "get_usage":
		if len(answers.Usage) == 0 || string(answers.Usage) == "null" {
			return writeUsageFrame(output, failure)
		}
		response = answers.Usage
	default:
		return writeUsageFrame(output, failure)
	}
	return writeUsageFrame(output, map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": response}})
}

// serveCodexUsage answers the account requests of the Codex app-server until the input ends.
func serveCodexUsage(dir string, input io.Reader, output io.Writer) error {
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
			if werr := answerCodex(dir, output, message.ID, message.Method, message.Params); werr != nil {
				return werr
			}
		}
		if err != nil {
			return nil
		}
	}
}

func answerCodex(dir string, output io.Writer, id json.RawMessage, method string, params json.RawMessage) error {
	if method == usageEchoMethod {
		_, err := output.Write(append(bytes.TrimSpace(params), '\n'))
		return err
	}
	if len(id) == 0 {
		// initialized and other notifications need no answer.
		return nil
	}
	var answers usageCodex
	if readUsageAnswers(filepath.Join(dir, usageCodexAnswers), &answers) != nil {
		return writeUsageFrame(output, map[string]any{"id": id, "error": map[string]any{"code": -32603, "message": "unavailable"}})
	}
	var result any
	switch method {
	case "initialize":
		result = map[string]any{"userAgent": "stand-in"}
	case "account/read":
		var account any
		if answers.Type != "" {
			account = map[string]any{"type": answers.Type}
		}
		result = map[string]any{"account": account, "requiresOpenaiAuth": true}
	case "account/rateLimits/read":
		result = answers.Limits
	default:
		return writeUsageFrame(output, map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "Method not found"}})
	}
	return writeUsageFrame(output, map[string]any{"id": id, "result": result})
}

// usageWriter adds the usage of each turn to the frames of an adapter. The stand-in writes one
// whole frame in each call, under its writing lock.
type usageWriter struct {
	mu      sync.Mutex
	out     io.Writer
	cfg     usageConfig
	session string
	prompts int
}

func (w *usageWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var frame struct {
		ID     json.RawMessage `json:"id"`
		Params struct {
			SessionID string `json:"sessionId"`
		} `json:"params"`
		Result map[string]json.RawMessage `json:"result"`
	}
	if json.Unmarshal(p, &frame) != nil {
		return w.out.Write(p)
	}
	if frame.Params.SessionID != "" {
		w.session = frame.Params.SessionID
	}
	if session, ok := frame.Result["sessionId"]; ok {
		_ = json.Unmarshal(session, &w.session)
	}
	if _, reply := frame.Result["stopReason"]; !reply || len(frame.ID) == 0 {
		return w.out.Write(p)
	}
	index := w.prompts
	w.prompts++
	if index >= len(w.cfg.Usage.Turns) {
		return w.out.Write(p)
	}
	turn := w.cfg.Usage.Turns[index]
	for _, limit := range turn.RateLimits {
		update := object{{"jsonrpc", "2.0"}, {"method", "session/update"}, {"params", object{{"sessionId", w.session},
			{"update", object{{"sessionUpdate", "usage_update"}, {"used", 1000}, {"size", 200000},
				{"_meta", object{{"_claude/rateLimit", limit}}}}}}}}
		if err := writeUsageFrame(w.out, update); err != nil {
			return 0, err
		}
	}
	if len(turn.CodexUpdates) > 0 {
		if err := sendCodexUpdates(turn.CodexUpdates); err != nil {
			return 0, err
		}
	}
	result := make(map[string]any, len(frame.Result)+1)
	for key, value := range frame.Result {
		result[key] = value
	}
	meta := map[string]any{}
	if len(turn.Quota) > 0 {
		meta["quota"] = map[string]any{"model_usage": turn.Quota}
	}
	if turn.NoUsageLeft {
		meta["jetbrains"] = map[string]any{"air": map[string]any{"version": 1, "sessionFailure": map[string]any{
			"severity": "error", "category": "limit", "actions": []any{}}}}
	}
	if len(meta) > 0 {
		result["_meta"] = meta
	}
	if err := writeUsageFrame(w.out, map[string]any{"jsonrpc": "2.0", "id": frame.ID, "result": result}); err != nil {
		return 0, err
	}
	return len(p), nil
}

// sendCodexUpdates starts Codex as the pinned adapter does, through CODEX_PATH, has it send each
// limit update, and waits until every update came back through Codex's output.
func sendCodexUpdates(updates []json.RawMessage) error {
	path := os.Getenv("CODEX_PATH")
	if path == "" {
		return errors.New("The adapter was given no CODEX_PATH.")
	}
	child := exec.Command(path, "app-server")
	child.Stderr = os.Stderr
	input, err := child.StdinPipe()
	if err != nil {
		return err
	}
	output, err := child.StdoutPipe()
	if err != nil {
		return err
	}
	if err := child.Start(); err != nil {
		return errors.New("Could not start Codex through CODEX_PATH.")
	}
	returned := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(output)
		for seen := 0; seen < len(updates); {
			line, err := reader.ReadBytes('\n')
			if bytes.Contains(line, []byte(`"account/rateLimits/updated"`)) {
				seen++
			}
			if err != nil {
				returned <- errors.New("Codex ended before its limit updates came back.")
				return
			}
		}
		returned <- nil
	}()
	for _, update := range updates {
		frame := map[string]any{"method": usageEchoMethod, "params": map[string]any{
			"method": "account/rateLimits/updated", "params": map[string]any{"rateLimits": update}}}
		if err := writeUsageFrame(input, frame); err != nil {
			_ = child.Process.Kill()
			_ = child.Wait()
			return errors.New("Could not write to Codex.")
		}
	}
	var result error
	select {
	case result = <-returned:
	case <-time.After(usageChildLimit):
		result = errors.New("Codex's limit updates did not come back in time.")
	}
	_ = input.Close()
	if result != nil {
		_ = child.Process.Kill()
	}
	_ = child.Wait()
	return result
}
