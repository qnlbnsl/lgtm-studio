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
//
// The time limit of one call of the server lgtm. The client holds a tool call for up to 10 minutes
// while the server is away. Codex 0.172.0 ends an MCP tool call after its server's
// tool_timeout_sec, which is 300 seconds when it is not set (codex-rs/codex-mcp/src/rmcp_client.rs,
// DEFAULT_TOOL_TIMEOUT). The pinned Codex adapter 2.12.1 copies only command, args and env of a
// session's stdio server into Codex's configuration (prepareMcpServer). So a Codex session names
// no MCP server, and the adapter's CODEX_CONFIG holds the whole server lgtm with its
// tool_timeout_sec, which the adapter passes on as it is (codexSessionConfig). Claude Code needs
// no setting. In Claude Code 2.1.322, a call of a stdio MCP server ends after
// 100,000,000 milliseconds, and after 30 minutes without progress, when neither MCP_TOOL_TIMEOUT
// nor the server's own timeout is set. The pinned adapter 0.113.0 uses Claude Code 2.1.331.

// codexCallLimit bounds the calls of the server lgtm that one turn remembers. A call beyond it is
// not remembered, so its approval is refused.
const codexCallLimit = 64

// lgtmTools are the tools of the server lgtm, of every set: the five tools of a lead's workers,
// the twelve tools of the board, the two tools of sprint B, the two tools of the review rounds of
// sprint C, the tools of repository agents and chats, the two tools of test runs of stage 2,
// part 11, and ask_owner, request_personal_file, record_mocks, reply_on_mockup, record_design and
// run_action of stage 2, part 9, and answer_worker of issue 1904. A start's tool server lists only the tools of its set, and the
// server refuses a tool of another set, so the approval does not depend on the set.
var lgtmTools = map[string]bool{
	proposeModelsTool: true, answerWorkerTool: true, readPromotedChatTool: true, browserTabTool: true,

	"start_worker": true, "message_worker": true, "read_worker": true, "stop_worker": true, "list_workers": true,
	"plan_sprint": true, "update_sprint": true, "move_sprint": true, "add_tasks": true, "update_task": true,
	"assign_task": true, "list_tasks": true, "read_task": true, "claim_task": true, "finish_task": true,
	"post": true, "read_posts": true, "write_end_result": true, "move_project": true,
	"start_review_round": true, "close_review_round": true,
	"start_project": true, "list_projects": true, "read_project": true, "message_project": true, "stop_project": true,
	"merge_project": true, "archive_project": true, "list_plan": true, "set_plan_goal": true, "remove_plan_goal": true,
	"propose_promotion": true, "set_read_up": true, "start_import_preview": true, "defer_import_baseline": true,
	"run_tests": true, "read_test_run": true, "submit_session_report": true, "ask_owner": true, "request_personal_file": true,
	"record_mocks": true, "read_design_record": true, "reply_on_mockup": true, "record_design": true, "run_action": true, "read_action_run": true, "openpencil": true,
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
	final := f.status == "completed" || f.status == "failed" || f.status == "cancelled"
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
// approves only when every open call of lgtm is one of its tools.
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
