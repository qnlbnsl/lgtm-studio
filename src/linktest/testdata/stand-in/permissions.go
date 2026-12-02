package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// The paired checks of permissions (docs/specs/2026-12-01-permissions-design.md, "How the part is
// proven done") make the stand-in ask the client in the shapes of both pinned adapters. A step of
// a turn names one of these as a call action whose server is permissionServer. Its tool names the
// step, its arguments describe the frames, and its result names the marker file that receives the
// step's record. Each text "@cwd@" in the arguments becomes the session's folder.
//
//   - ask sends a tool_call update when the arguments hold update, then the request
//     session/request_permission with the toolCall, the options and the _meta of the arguments.
//     It waits for the answer. While it waits, it withdraws the request with $/cancel_request
//     once the marker file named by withdraw exists. It records the outcome and the option.
//   - elicit sends a tool_call update when the arguments hold update, then the request
//     elicitation/create with the params of the arguments, and records the answer as it came.
//   - mode makes the session report its own mode: it sets the option mode to the value of the
//     arguments' mode, and sends current_mode_update, as Claude Code does, or config_option_update
//     with every option when shape says so, as Codex does.
//
// The step writes the marker <result>-asked once its request left, so that a check can act on a
// request that waits.
const permissionServer = "stand-in-permissions"

// permissionRecord is what one step did, as its result file holds it.
type permissionRecord struct {
	// Asked is true when the request left. Outcome is selected or cancelled, as the client
	// answered, and Option is the selected option. Withdrawn says that the stand-in withdrew it.
	Asked     bool   `json:"asked"`
	Outcome   string `json:"outcome,omitempty"`
	Option    string `json:"option,omitempty"`
	Withdrawn bool   `json:"withdrawn,omitempty"`
	// Result and Error are the answer as it came.
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
	// Ended says that the turn ended while the stand-in waited.
	Ended bool `json:"ended,omitempty"`
}

// permissionStep runs one step of the permission checks. It returns false when the turn ended or
// was cancelled.
func (s *standIn) permissionStep(current *turn, c call) bool {
	s.mu.Lock()
	cwd := s.cwd
	s.mu.Unlock()
	var arguments struct {
		Update   map[string]any  `json:"update"`
		ToolCall map[string]any  `json:"tool_call"`
		Options  []any           `json:"options"`
		Meta     json.RawMessage `json:"meta"`
		Withdraw string          `json:"withdraw"`
		Params   map[string]any  `json:"params"`
		Mode     string          `json:"mode"`
		Shape    string          `json:"shape"`
	}
	data, err := json.Marshal(c.Arguments)
	if err == nil {
		folder, _ := json.Marshal(cwd)
		data = []byte(strings.ReplaceAll(string(data), "@cwd@", strings.Trim(string(folder), `"`)))
		err = json.Unmarshal(data, &arguments)
	}
	if err != nil {
		return false
	}
	record := permissionRecord{}
	defer func() {
		if c.Result != "" {
			if body, err := json.Marshal(record); err == nil {
				_ = os.WriteFile(s.cfg.Marks+c.Result, body, 0o600)
			}
		}
	}()
	switch c.Tool {
	case "mode":
		s.mu.Lock()
		for _, option := range s.cfg.Options {
			if option["id"] == "mode" {
				option["currentValue"] = arguments.Mode
			}
		}
		s.mu.Unlock()
		update := object{{"sessionUpdate", "current_mode_update"}, {"currentModeId", arguments.Mode}}
		if arguments.Shape == "config_option_update" {
			update = object{{"sessionUpdate", "config_option_update"}, {"configOptions", s.options()}}
		}
		record.Asked = s.locked(current, func(session string) error { return s.update(session, update) })
		return record.Asked
	case "ask":
	case "elicit":
		if arguments.Params == nil {
			return false
		}
	default:
		return false
	}
	if arguments.Update != nil {
		update := object{{"sessionUpdate", "tool_call"}}
		for _, key := range sortedKeys(arguments.Update) {
			update = append(update, field{key, arguments.Update[key]})
		}
		if !s.locked(current, func(session string) error { return s.update(session, update) }) {
			return false
		}
	}
	s.mu.Lock()
	s.requests++
	key := fmt.Sprintf("%q", fmt.Sprintf("stand-in-permission-%d", s.requests))
	reply := make(chan frame, 1)
	s.waiting[key] = reply
	session := s.session
	s.mu.Unlock()
	var request object
	if c.Tool == "ask" {
		params := object{{"sessionId", session}, {"toolCall", arguments.ToolCall}}
		if len(arguments.Meta) > 0 {
			params = append(params, field{"_meta", arguments.Meta})
		}
		params = append(params, field{"options", arguments.Options})
		request = object{{"jsonrpc", "2.0"}, {"id", json.RawMessage(key)}, {"method", "session/request_permission"}, {"params", params}}
	} else {
		arguments.Params["sessionId"] = session
		request = object{{"jsonrpc", "2.0"}, {"id", json.RawMessage(key)}, {"method", "elicitation/create"}, {"params", arguments.Params}}
	}
	if s.write(request) != nil {
		return false
	}
	record.Asked = true
	if c.Result != "" {
		_ = os.WriteFile(s.cfg.Marks+c.Result+"-asked", nil, 0o600)
	}
	for {
		select {
		case message := <-reply:
			record.Result, record.Error = message.Result, message.Error
			var result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			}
			if message.Error == nil && json.Unmarshal(message.Result, &result) == nil {
				record.Outcome, record.Option = result.Outcome.Outcome, result.Outcome.OptionID
			}
			return true
		case <-time.After(5 * time.Millisecond):
		}
		s.mu.Lock()
		ended := current.finished || current.cancelled
		s.mu.Unlock()
		if ended {
			// ACP lets a client answer a cancelled turn's requests with the outcome cancelled after
			// it sent session/cancel, and both pinned adapters wait for that answer before the turn
			// ends. The stand-in waits for it as well, for a short while.
			select {
			case message := <-reply:
				record.Result, record.Error = message.Result, message.Error
				var result struct {
					Outcome struct {
						Outcome string `json:"outcome"`
					} `json:"outcome"`
				}
				if json.Unmarshal(message.Result, &result) == nil {
					record.Outcome = result.Outcome.Outcome
				}
			case <-time.After(cancelledAnswerWait):
				s.mu.Lock()
				delete(s.waiting, key)
				s.mu.Unlock()
			}
			record.Ended = true
			return false
		}
		if arguments.Withdraw != "" && !record.Withdrawn {
			if _, err := os.Stat(s.cfg.Marks + arguments.Withdraw); err == nil {
				record.Withdrawn = true
				if s.write(object{{"jsonrpc", "2.0"}, {"method", "$/cancel_request"},
					{"params", object{{"requestId", json.RawMessage(key)}}}}) != nil {
					return false
				}
			}
		}
	}
}

// cancelledAnswerWait bounds the wait for the client's answer to a request of a cancelled turn.
const cancelledAnswerWait = 5 * time.Second

// sortedKeys returns the keys of an object in order, so that a frame is written the same way each
// time.
func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
