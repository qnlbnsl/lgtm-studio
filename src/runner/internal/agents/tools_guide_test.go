package agents

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The guide names exactly the tools that the tool server lists for the same start, in every set and
// variation of a set.
func TestToolGuideMatchesTheListedTools(t *testing.T) {
	t.Parallel()
	const (
		lead       = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
		worker     = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
		repository = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY
	)
	chat := "chat-1"
	for name, start := range map[string]*linkv1.StartAgent{
		"lead":            {ToolSet: lead},
		"team lead":       {ToolSet: lead, TeamLead: true},
		"import lead":     {ToolSet: lead, ImportLead: true},
		"import team":     {ToolSet: lead, ImportLead: true, TeamLead: true},
		"lead with map":   {ToolSet: lead, MapTools: true},
		"worker":          {ToolSet: worker},
		"import worker":   {ToolSet: worker, ImportWorker: true},
		"repository":      {ToolSet: repository},
		"repository chat": {ToolSet: repository, ChatId: chat},
		"project chat":    {ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT, ChatId: chat},
		"architecture":    {ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE},
	} {
		text := withToolGuide("Role.", start)
		if !strings.HasPrefix(text, "Role.\n\n"+toolGuideTitle+"\n") || strings.Contains(text, "\n\n\n") {
			t.Errorf("%s: the guide does not follow the role.", name)
		}
		_, list, _ := strings.Cut(text, "\n## Tools\n\n")
		var named, listed []string
		for line := range strings.Lines(list) {
			tool, _, found := strings.Cut(strings.TrimPrefix(line, "- `"), "`: ")
			if !found {
				t.Errorf("%s: the line %q names no tool.", name, line)
			}
			named = append(named, tool)
		}
		scope := startToolScope(start)
		for _, definition := range scope.definitions() {
			listed = append(listed, definition["name"].(string))
		}
		if len(named) == 0 || !slices.Equal(named, listed) {
			t.Errorf("%s: the guide names %v, and the tool server lists %v.", name, named, listed)
		}
		for step, tool := range map[string]string{"Before your work ends": "submit_session_report", "When you hold a task of the board": "finish_task"} {
			if strings.Contains(text, step) != slices.Contains(listed, tool) {
				t.Errorf("%s: the required step of %s does not follow the tools.", name, tool)
			}
		}
		t.Logf("%s: %d tools, %d bytes", name, len(named), len(text))
	}
	if text := withToolGuide("Role.", &linkv1.StartAgent{}); text != "Role." {
		t.Errorf("A start without tools has a guide: %q", text)
	}
}
