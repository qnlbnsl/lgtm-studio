package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// The stand-in plays the pinned Codex adapter 2.12.1 when its configuration sets codex. These parts
// differ from Claude Code, each as the pinned sources have it:
//
//   - Codex 0.172.0 starts a tool server with an empty environment, beside a short list taken from
//     its own (codex-rs/rmcp-client/src/utils.rs, DEFAULT_ENV_VARS and create_env_for_mcp_server),
//     and takes each value of the server's environment as it is. The adapter copies that list from
//     the opening request (dist/index.js, prepareMcpServer).
//   - A call of an MCP tool starts as McpToolReporter.started renders it for a client of the AIR
//     extension: the title mcp.<server>.<tool>, kind execute, rawInput {server, tool, arguments} and
//     _meta.is_mcp_tool_call.
//   - Codex asks to approve the call. The adapter sends session/request_permission whose toolCall
//     names only the call (buildMcpPermissionRequest with a correlated call), with
//     _meta.is_mcp_tool_approval and the options allow_once and cancel (buildMcpPermissionOptions).
//   - An approved call continues with a tool_call_update to in_progress (ElicitationReporter.accepted),
//     and ends as McpToolReporter.completed renders it, with the result in rawOutput.

// codexEnvironmentNames are the variables that Codex 0.172.0 passes to a tool server on Unix.
var codexEnvironmentNames = []string{"HOME", "LOGNAME", "PATH", "SHELL", "USER", "__CF_USER_TEXT_ENCODING", "LANG", "LC_ALL", "TERM", "TMPDIR", "TZ"}

func codexBaseEnvironment() []string {
	env := make([]string, 0, len(codexEnvironmentNames))
	for _, name := range codexEnvironmentNames {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// callCodexTool runs one call of an MCP tool as Codex does. It returns false when the turn ended or
// was cancelled.
func (s *standIn) callCodexTool(current *turn, c call, server string, client *mcpClient, id string, arguments map[string]any, record *callRecord) bool {
	input := object{{"server", server}, {"tool", c.Tool}, {"arguments", arguments}}
	if !s.locked(current, func(session string) error {
		return s.update(session, object{{"sessionUpdate", "tool_call"}, {"toolCallId", id}, {"kind", "execute"},
			{"title", "mcp." + server + "." + c.Tool}, {"status", "in_progress"}, {"rawInput", input},
			{"_meta", object{{"is_mcp_tool_call", true}}}})
	}) {
		return false
	}
	if s.cfg.AskTools {
		record.Asked = true
		answer, running := s.askCodex(current, id)
		record.Permission = answer
		if answer != "allow_once" {
			if !running {
				return false
			}
			return s.locked(current, func(session string) error {
				return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", "failed"},
					{"rawInput", input}, {"rawOutput", object{{"result", nil}, {"error", object{{"message", "user cancelled MCP tool call"}}}}}})
			})
		}
		if !s.locked(current, func(session string) error {
			return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", "in_progress"}})
		}) {
			return false
		}
	}
	reply, err := client.request("tools/call", map[string]any{"name": c.Tool, "arguments": arguments}, mcpCallLimit)
	status := "completed"
	var output object
	switch {
	case err != nil:
		record.Error, _ = json.Marshal(err.Error())
		status = "failed"
		output = object{{"result", nil}, {"error", object{{"message", err.Error()}}}}
	case reply.Error != nil:
		record.Error = reply.Error
		status = "failed"
		output = object{{"result", nil}, {"error", reply.Error}}
	default:
		record.Result = reply.Result
		if mcpIsError(reply.Result) {
			status = "failed"
		}
		output = object{{"result", reply.Result}, {"error", nil}}
	}
	return s.locked(current, func(session string) error {
		return s.update(session, object{{"sessionUpdate", "tool_call_update"}, {"toolCallId", id}, {"status", status},
			{"rawInput", input}, {"rawOutput", output}})
	})
}

// askCodex sends the permission request of an MCP tool approval and returns the selected option,
// or cancelled. running is false when the turn ended while the stand-in waited.
func (s *standIn) askCodex(current *turn, id string) (answer string, running bool) {
	s.mu.Lock()
	s.requests++
	key := fmt.Sprintf("%q", fmt.Sprintf("stand-in-%d", s.requests))
	reply := make(chan frame, 1)
	s.waiting[key] = reply
	session := s.session
	s.mu.Unlock()
	option := func(id, name, kind, description string) object {
		return object{{"optionId", id}, {"name", name}, {"kind", kind},
			{"_meta", object{{"jetbrains", object{{"air", object{{"permission", object{{"version", 1}, {"description", description}}}}}}}}}}
	}
	request := object{{"jsonrpc", "2.0"}, {"id", json.RawMessage(key)}, {"method", "session/request_permission"},
		{"params", object{{"sessionId", session}, {"toolCall", object{{"toolCallId", id}, {"kind", "execute"}, {"status", "pending"}}},
			{"_meta", object{{"is_mcp_tool_approval", true}}},
			{"options", []object{
				option("allow_once", "Allow", "allow_once", "Run the tool and continue."),
				option("cancel", "Cancel", "reject_once", "Cancel this tool call"),
			}}}}}
	if s.write(request) != nil {
		return "cancelled", false
	}
	for {
		select {
		case message := <-reply:
			var result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			}
			if message.Error != nil || json.Unmarshal(message.Result, &result) != nil || result.Outcome.Outcome != "selected" {
				return "cancelled", true
			}
			return result.Outcome.OptionID, true
		case <-time.After(5 * time.Millisecond):
			s.mu.Lock()
			ended := current.finished || current.cancelled
			s.mu.Unlock()
			if ended {
				return "cancelled", false
			}
		}
	}
}
