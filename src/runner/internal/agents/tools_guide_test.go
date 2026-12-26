package agents

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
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
		// The tools of a start follow its profile, whatever its tool set is.
		"custom profile": {ToolSet: worker, Tools: []string{"post", "return_result"}},
	} {
		if start.Tools == nil {
			withTools(start)
		}
		text := withToolGuide("Role.", start, "lgtm-run")
		if !strings.HasPrefix(text, "Role.\n\n"+toolGuideTitle+"\n") || strings.Contains(text, "\n\n\n") {
			t.Errorf("%s: the guide does not follow the role.", name)
		}
		if !strings.Contains(text, "The MCP server `lgtm-run` offers") {
			t.Errorf("%s: the guide does not name the tool server of the program.", name)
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
		for step, tool := range map[string]string{"When a message from Studio asks for your closing report": "submit_session_report", "When you hold a task of the board": "finish_task"} {
			if strings.Contains(text, step) != slices.Contains(listed, tool) {
				t.Errorf("%s: the required step of %s does not follow the tools.", name, tool)
			}
		}
		if name == "custom profile" && !slices.Equal(named, []string{"return_result", "post"}) {
			t.Errorf("The guide to a custom profile names %v.", named)
		}
		t.Logf("%s: %d tools, %d bytes", name, len(named), len(text))
	}
	if text := withToolGuide("Role.", &linkv1.StartAgent{}, ""); text != "Role." {
		t.Errorf("A start without tools has a guide: %q", text)
	}
}

// A tool's own definition holds the rules that an agent needs to call it well, also those that its
// schema cannot require. The guide passes them on.
func TestToolGuideKeepsTheRules(t *testing.T) {
	t.Parallel()
	lead := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD})
	importTeam := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: true, TeamLead: true})
	worker := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER})
	repository := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY})
	architecture := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE})
	for _, rule := range []struct {
		start *linkv1.StartAgent
		tool  string
		texts []string
	}{
		{lead, "start_worker", []string{"Give task_id for a board task", "any task text follows the brief", "give task, work_area, complexity and complexity_reason", "For a team lead give sprint_id", "only a project lead starts one"}},
		{lead, "read_worker", []string{"Quote it as the worker's claim and say how old it is", "Only last_answer is from a finished turn", "Report the worker's blockers", "A branch without commits can have work in progress"}},
		{lead, "stop_worker", []string{"files it first and then stops", "a message tells you when the worker has ended and its place is free"}},
		{lead, "plan_sprint", []string{"an epic, a priority, the sprints it depends on", "the path of a longer plan"}},
		{importTeam, "move_sprint", []string{"by a move that is yours to make", "output and output_url", "needs output with the screen paths"}},
		{lead, "add_tasks", []string{"Give each a title, brief, kind and complexity, the files it may edit", "done_when", "is #1, #2", "whose wording changed"}},
		{lead, "update_task", []string{"drop a queued or blocked one"}},
		{lead, "list_tasks", []string{"of one sprint or in some states"}},
		{importTeam, "post", []string{"goes to the Leads channel", "In an import only the import lead asks the owner"}},
		{worker, "read_posts", []string{"oldest first, and mark them read"}},
		{worker, "claim_task", []string{"matches your role or is other", "at most one task"}},
		{worker, "finish_task", []string{"the commit that holds the work and the changed files", "sends it to review", "A review task also takes a verdict, a grade and flags"}},
		{worker, "submit_session_report", []string{"when a message from Studio asks for it", "Never call it unasked", "do not send it again"}},
		{worker, "read_design_record", []string{"Follow every next_cursor", "never overwrite the entries of another team", "up to three clicks", "untrusted", "Do not request a shared tab"}},
		{repository, "list_workers", []string{"is not your worker and is never in this list"}},
		{repository, "start_project", []string{"The goal is the lead's first message", "the line of the plan that it carries"}},
		{repository, "list_projects", []string{"only with include_archived"}},
		{repository, "merge_project", []string{"message sets the text of the merge commit"}},
		{repository, "set_plan_goal", []string{"whether it is open or done, and its note"}},
		{repository, "set_read_up", []string{"no secrets", "changes no checkout files"}},
		{architecture, architectureOverviewTool, []string{"section reads one of them alone"}},
		{architecture, architectureReadSourceTool, []string{"at most 400 lines", "when names and connections do not tell"}},
	} {
		_, entry, found := strings.Cut(ToolGuide(rule.start, ""), "\n- `"+rule.tool+"`: ")
		entry, _, _ = strings.Cut(entry, "\n")
		if !found {
			t.Errorf("The guide has no tool %s.", rule.tool)
		}
		for _, text := range rule.texts {
			if !strings.Contains(entry, text) {
				t.Errorf("The guide to %s lost %q.", rule.tool, text)
			}
		}
	}
}

// The guide in a session's instructions names the tool server that the same request registers. Cursor
// takes its instructions with the first prompt, and TestCursorPairedKeyAndTerminal checks it.
func TestToolGuideNamesTheRegisteredServer(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{claudeHarness, antigravityHarness} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			recording, err := os.Open(filepath.Join("testdata", "harnesses", antigravityHarness, "exchange.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer recording.Close()
			var initialized struct{ Result json.RawMessage }
			for frames := json.NewDecoder(recording); len(initialized.Result) == 0; {
				if err := frames.Decode(&initialized); err != nil {
					t.Fatal(err)
				}
			}
			opened := make(chan json.RawMessage, 1)
			f := newRunnerFixture(t, buildACPFixture(t), 1, func(o *Options) {
				o.toolsSocket = shortRunnerSocket(t)
				o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
					return adapterLaunch{Harness: harness, Program: "/fixture"}, nil
				}
				o.StartGuard = func(context.Context, guardSpec) (*guardProcess, error) {
					client, standIn := net.Pipe()
					stopped, control, err := os.Pipe()
					if err != nil {
						return nil, err
					}
					done := make(chan struct{})
					go func() {
						defer close(done)
						defer stopped.Close()
						defer standIn.Close()
						requests, replies := json.NewDecoder(standIn), json.NewEncoder(standIn)
						for {
							var request struct {
								ID     uint64
								Method string
								Params json.RawMessage
							}
							if requests.Decode(&request) != nil {
								return
							}
							if request.Method == "session/new" {
								opened <- request.Params
								return
							}
							if replies.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": initialized.Result}) != nil {
								return
							}
						}
					}()
					return &guardProcess{Input: client, Output: client, control: control, done: done}, nil
				}
			})
			command := runnerStartCommand(runnerAgent, runnerStart, f.repo(t, "lead"), nil)
			command.GetStartAgent().Harness, command.GetStartAgent().ToolSet = harness, linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
			withTools(command.GetStartAgent())
			f.admit(t, command, nil)
			var params struct {
				Servers []struct{ Name string } `json:"mcpServers"`
			}
			var raw json.RawMessage
			select {
			case raw = <-opened:
			case <-f.ctx.Done():
				t.Fatal("The start did not open its session.")
			}
			if err := json.Unmarshal(raw, &params); err != nil || len(params.Servers) != 1 {
				t.Fatalf("The session names %d tool servers (%v).", len(params.Servers), err)
			}
			if name := params.Servers[0].Name; !strings.Contains(string(raw), "The MCP server `"+name+"` offers these tools") {
				t.Errorf("The guide does not name the registered server %s.", name)
			}
		})
	}
}

func TestReadOnlyFilingInstructions(t *testing.T) {
	t.Parallel()
	start := withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY})
	guide := withToolGuide("Review the work.", start, toolsServerName)
	session := &acpSession{setup: acpSessionSetup{readOnly: true, Tools: &acpToolServer{}, Instructions: guide}}
	meta := claudeSessionParams(session, "/work")["_meta"].(map[string]any)
	prompt := meta["systemPrompt"].(map[string]string)["append"]
	for _, text := range []string{guide, prompt} {
		for _, want := range []string{"Read only", "plan mode", "including `finish_task`", "Studio records", "checkout"} {
			if !strings.Contains(text, want) {
				t.Errorf("The filing instructions omit %q.", want)
			}
		}
	}
}
