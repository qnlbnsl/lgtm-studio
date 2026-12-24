package agents

import (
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
// again (cursorPromptBlocks). A start without tools has no guide.
func (s toolScope) guide() string {
	definitions := s.definitions()
	if len(definitions) == 0 {
		return ""
	}
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition["name"].(string))
	}
	var text strings.Builder
	text.WriteString(toolGuideTitle + "\n\nThe MCP server `" + toolsServerName + "` offers these tools and no other. " +
		"If your program loads tools on demand, load a tool by its name before you call it.\n\n## Required steps\n\n")
	if slices.Contains(names, "finish_task") {
		text.WriteString("- When you hold a task of the board, call `finish_task` before your last answer.\n")
	}
	if slices.Contains(names, "submit_session_report") {
		text.WriteString("- Before your work ends, call `submit_session_report` once with a concrete lesson, or with `no_lesson` and the reason. " +
			"Studio asks for it when the session closes without one. Skip it when the reply says that recording is off.\n")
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
func ToolGuide(request *linkv1.StartAgent) string { return startToolScope(request).guide() }

// withToolGuide adds the guide to the fetched instructions of a start.
func withToolGuide(instructions string, request *linkv1.StartAgent) string {
	return withRepositoryFile(instructions, ToolGuide(request))
}

// startReportRoom is the room that a start's report may fill, below the link's limit of 48 KiB for
// one report.
const startReportRoom = 46 << 10

// reportToolGuide puts the guide into the start's report, so that the setup of the agent shows
// what its session received. A report that also carries the text of a large repository file has no
// room for it, and that text goes first because the owner decides about it.
func reportToolGuide(started *linkv1.AgentStarted, request *linkv1.StartAgent) {
	started.ToolGuide = ToolGuide(request)
	if proto.Size(started) > startReportRoom {
		started.ToolGuide = ""
	}
}
