package main

import (
	"encoding/json"
	"os"
	"slices"
)

// From stage 1, part 3, sprint A, a start offers one set of LGTM Studio's tools: the set of a lead
// or the set of a worker. Claude Code learns the tools of a server with the MCP request tools/list,
// so the stand-in can do the same. A call action whose tool is listToolsTool lists the tools of
// its server instead of calling one, and writes a listRecord to its Result file.
const listToolsTool = "tools/list"

// listRecord is what a listing found, as the Result file holds it.
type listRecord struct {
	// Given is true when the opening request named the server.
	Given bool `json:"given"`
	// Status is connected or failed: whether the server answered its MCP handshake.
	Status string `json:"status,omitempty"`
	// Tools are the names of the listed tools, in the order of the server.
	Tools []string `json:"tools"`
	// Error is the JSON-RPC error, or the stand-in's sentence when no answer came.
	Error json.RawMessage `json:"error,omitempty"`
}

// listTools runs one listing. It returns false when the turn ended or was cancelled.
func (s *standIn) listTools(current *turn, c call) bool {
	server := c.Server
	if server == "" {
		server = "lgtm"
	}
	record := listRecord{Tools: []string{}}
	if c.Result != "" {
		defer func() {
			if data, err := json.Marshal(record); err == nil {
				_ = os.WriteFile(s.cfg.Marks+c.Result, data, 0o600)
			}
		}()
	}
	s.mu.Lock()
	client := s.clients[server]
	record.Given = slices.ContainsFunc(s.servers, func(given mcpServer) bool { return given.Name == server })
	ended := current.finished || current.cancelled
	s.mu.Unlock()
	if ended {
		return false
	}
	if client == nil {
		return true
	}
	record.Status = client.status
	if client.status != "connected" {
		return true
	}
	reply, err := client.request("tools/list", map[string]any{}, mcpCallLimit)
	switch {
	case err != nil:
		record.Error, _ = json.Marshal(err.Error())
	case reply.Error != nil:
		record.Error = reply.Error
	default:
		var listed struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if json.Unmarshal(reply.Result, &listed) != nil {
			record.Error, _ = json.Marshal("The listing is not a list of tools.")
			break
		}
		for _, tool := range listed.Tools {
			record.Tools = append(record.Tools, tool.Name)
		}
	}
	return true
}
