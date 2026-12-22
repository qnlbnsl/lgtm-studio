package runner

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Check the actual shipped tool catalog and each role's instructions, including
// the narrower import profiles carried over the tool socket.
func TestRoleToolAgreement(t *testing.T) {
	t.Parallel()
	lead, worker, repo := link.AgentToolSet_AGENT_TOOL_SET_LEAD, link.AgentToolSet_AGENT_TOOL_SET_WORKER, link.AgentToolSet_AGENT_TOOL_SET_REPOSITORY
	catalog := map[string]bool{}
	for _, d := range toolDefinitions() {
		catalog[d["name"].(string)] = true
	}
	seen := map[string]bool{}
	toolName := regexp.MustCompile("`([a-z][a-z_]+)`")
	for _, rule := range []struct {
		role   string
		start  *link.StartAgent
		denied []string
	}{
		{"lead", &link.StartAgent{ToolSet: lead, MapTools: true}, nil},
		{"import-lead", &link.StartAgent{ToolSet: lead, ImportLead: true}, []string{"start_review_round", "close_review_round", "browser_tab"}},
		{"team-lead", &link.StartAgent{ToolSet: lead, TeamLead: true, ImportLead: true}, []string{"start_review_round", "close_review_round", "run_tests", "read_test_run", "ask_owner", "plan_sprint", "move_project", "write_end_result", "browser_tab", "read_promoted_chat", "defer_import_baseline", "read_import_extras", "set_read_up"}},
		{"team-lead", &link.StartAgent{ToolSet: lead, TeamLead: true}, []string{"plan_sprint", "write_end_result", "move_project", "read_promoted_chat"}},
		{"builder", &link.StartAgent{ToolSet: worker, ImportWorker: true}, []string{"run_tests", "read_test_run", "record_mocks", "reply_on_mockup", "ask_owner", "browser_tab"}},
		{"reviewer", &link.StartAgent{ToolSet: worker, ImportWorker: true}, []string{"run_tests", "read_test_run", "record_mocks", "reply_on_mockup", "ask_owner", "browser_tab"}},
		{"test-writer", &link.StartAgent{ToolSet: worker, ImportWorker: true}, []string{"run_tests", "read_test_run", "record_mocks", "reply_on_mockup", "ask_owner", "browser_tab"}},
		{"builder", &link.StartAgent{ToolSet: worker}, []string{"record_mocks", "reply_on_mockup"}},
		{"reviewer", &link.StartAgent{ToolSet: worker}, []string{"record_mocks", "reply_on_mockup"}},
		{"test-writer", &link.StartAgent{ToolSet: worker}, []string{"record_mocks", "reply_on_mockup"}},
		{"repository", &link.StartAgent{ToolSet: repo}, []string{"propose_promotion", "read_import_extras"}},
		{"", &link.StartAgent{ToolSet: repo, ChatId: "chat"}, []string{"start_worker", "move_project"}},
		{"", &link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE}, []string{"start_worker"}},
	} {
		scope := startToolScope(rule.start)
		names := scope.names()
		for _, name := range names {
			seen[name] = true
			if !catalog[name] || slices.Contains(rule.denied, name) {
				t.Errorf("%s offered unexpected tool %s", rule.role, name)
			}
		}
		if rule.role == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("../../../server/internal/teams/roles/shipped", rule.role+".md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "The project lead keeps") || (!rule.start.ImportLead && rule.role == "team-lead" && (strings.Contains(line, "start_import_preview") || strings.Contains(line, "For interface cells set to Now during Import,"))) {
				continue
			}
			line = strings.ReplaceAll(line, "Never use `browser_tab`", "")
			for _, tool := range toolName.FindAllStringSubmatch(line, -1) {
				// Shared roles qualify ordinary testing and manual rounds on separate lines.
				// The ordinary profile above still has to offer the named tool.
				if (testTools[tool[1]] || tool[1] == "start_review_round" || tool[1] == "close_review_round") && (rule.start.ImportLead || rule.start.ImportWorker) && strings.HasPrefix(line, "- For ordinary projects only.") {
					continue
				}
				if catalog[tool[1]] && !slices.Contains(names, tool[1]) {
					t.Errorf("%s instructed to use unavailable %s", rule.role, tool[1])
				}
			}
		}
	}
	for name := range catalog {
		if !seen[name] {
			t.Errorf("no tested role offers %s", name)
		}
	}
}
