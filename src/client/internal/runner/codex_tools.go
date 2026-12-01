package runner

// How the runner approves LGTM Studio's tools on Codex.
//
// The pinned Codex adapter 2.12.1 sends no mark of the tool's server in a permission request.
// Codex 0.172.0 asks to approve a call of an MCP tool with the request mcpServer/elicitation/request,
// after it has reported the call. The adapter shows that report as a tool_call update with
// rawInput {server, tool, arguments} and _meta.is_mcp_tool_call (McpToolReporter.started). It then
// turns the question into session/request_permission with _meta.is_mcp_tool_approval
// (buildMcpPermissionRequest). When exactly one call of that server waits, the request's toolCall
// names only that call's toolCallId (PermissionPromptContext.popPendingMcpApproval). When several
// wait, it names a call of its own, with rawInput.serverName and no tool (ElicitationReporter).
//
// The runner therefore remembers the calls of its own server lgtm in each turn, and approves a
// request only for those calls. A title or a tool name alone never grants it, and a mark of
// Claude Code does not either.

// codexCallLimit bounds the calls of the server lgtm that one turn remembers. A call beyond it is
// not remembered, so its approval is refused.
const codexCallLimit = 64

// lgtmTools are the five tools of the server lgtm.
var lgtmTools = map[string]bool{
	"start_worker": true, "message_worker": true, "read_worker": true, "stop_worker": true, "list_workers": true,
}

// codexCalls are the calls of the server lgtm that run in a turn, by call identifier, with their
// tool. Only the session's reading goroutine uses it: it decodes the tool updates and the
// permission requests.
type codexCalls struct {
	open map[string]string
}

// observe takes one decoded tool frame. A tool_call marked as an MCP call of the server lgtm opens
// a call. A later frame of an open call with a final status closes it.
func (c *codexCalls) observe(f *toolFrame) {
	if f.id == "" {
		return
	}
	final := f.status == "completed" || f.status == "failed"
	if _, open := c.open[f.id]; open {
		if final {
			delete(c.open, f.id)
		}
		return
	}
	if !f.start || !f.mcp || f.server != toolsServerName || final || len(c.open) >= codexCallLimit {
		return
	}
	if c.open == nil {
		c.open = make(map[string]string)
	}
	c.open[f.id] = f.tool
}

// approves says whether a Codex approval request is for a tool of the server lgtm. A request that
// names a call approves that call's tool. A request of the server lgtm that names no known call
// approves only when every open call of lgtm is one of its five tools.
func (c *codexCalls) approves(request acpPermission) bool {
	if !request.mcpApproval {
		return false
	}
	if tool, open := c.open[request.callID]; open {
		return lgtmTools[tool]
	}
	if request.serverName != toolsServerName || len(c.open) == 0 {
		return false
	}
	for _, tool := range c.open {
		if !lgtmTools[tool] {
			return false
		}
	}
	return true
}
