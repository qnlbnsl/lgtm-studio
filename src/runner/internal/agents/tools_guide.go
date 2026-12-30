package agents

import (
	"cmp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// toolGuideTitle opens the guide to the tools of one start.
const toolGuideTitle = "# Your LGTM Studio tools"

// toolGuide returns the guide to the tools of one start. It is made from the definitions that the
// tool server lists for the same scope, so that the guide never names a tool that the agent does
// not have and never leaves one out. The runner adds it to the instructions of every start, new or
// resumed, and every harness keeps those instructions outside the conversation, or receives them
// again (rolePromptBlocks). server is the name under which the harness offers the tools. A start
// without tools has no guide.
func (s toolScope) guide(server string) string {
	definitions := s.definitions()
	if len(definitions) == 0 {
		return ""
	}
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition["name"].(string))
	}
	var text strings.Builder
	text.WriteString(toolGuideTitle + "\n\nThe MCP server `" + server + "` offers these tools and no other. " +
		"If your program loads tools on demand, load a tool by its name before you call it.\n\n## Required steps\n\n")
	if slices.Contains(names, "start_worker") {
		text.WriteString("- For help, use Studio's `start_worker` tool. Built-in helpers are disabled.\n")
	} else {
		text.WriteString("- For help, ask for assistance in your report to Studio. Built-in helpers are disabled.\n")
	}
	if slices.Contains(names, "finish_task") {
		text.WriteString("- You may use the listed Studio tools, including `finish_task`, at Read only and in plan mode. " +
			"Filing updates Studio records and leaves the checkout unchanged.\n" +
			"- When you hold a task of the board, call `finish_task` before your last answer. File the result or report what blocks you.\n")
	}
	if slices.Contains(names, "submit_session_report") {
		text.WriteString("- When a message from Studio asks for your closing report, call `submit_session_report` once with a concrete lesson, " +
			"or with `no_lesson` and the reason, and end the turn. Without that message, do not call it.\n")
	}
	text.WriteString("- A refused call returns one sentence with the reason. Change the call to match the reason, and never repeat the same call. " +
		"When a tool that your work needs stays refused, errors or is missing from the list, name the tool and the reason in your answer, " +
		"and do not report that step as done.\n\n## Tools\n\n")
	for _, definition := range definitions {
		// The first paragraph says what the tool is for. A later one gives the shape of its
		// arguments, which the tool's own schema holds.
		description, _ := definition["description"].(string)
		description, _, _ = strings.Cut(description, "\n")
		text.WriteString("- `" + definition["name"].(string) + "`: " + description)
		schema, _ := definition["inputSchema"].(map[string]any)
		if required, _ := schema["required"].([]string); len(required) > 0 {
			text.WriteString(" Required: `" + strings.Join(required, "`, `") + "`.")
		}
		text.WriteString("\n")
	}
	return strings.TrimSuffix(text.String(), "\n")
}

// ToolGuide returns the guide to the tools of a start, or an empty text for a start without tools.
// server is the name of the tool server in the agent's program (acpSessionSetup.toolServer), and an
// empty one is the name that most harnesses use.
func ToolGuide(request *linkv1.StartAgent, server string) string {
	return startToolScope(request).guide(cmp.Or(server, toolsServerName))
}

// withToolGuide adds the guide to the fetched instructions of a start.
func withToolGuide(instructions string, request *linkv1.StartAgent, server string) string {
	return withRepositoryFile(instructions, ToolGuide(request, server))
}

// startReportRoom is the room that a start's report may fill, below the link's limit of 48 KiB for
// one report.
const startReportRoom = 46 << 10

// reportToolGuide puts the guide into the start's report, so that the setup of the agent shows
// what its session received. A report that also carries the text of a large repository file has no
// room for it, and that text goes first because the owner decides about it.
func reportToolGuide(started *linkv1.AgentStarted, request *linkv1.StartAgent, server string) {
	started.ToolGuide = ToolGuide(request, server)
	if proto.Size(started) > startReportRoom {
		started.ToolGuide = ""
	}
}
