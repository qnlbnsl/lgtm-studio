package workflow

import (
	"crypto/sha256"
	"embed"
	"slices"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// The identifiers of the workflows that ship with the server.
const (
	// BuildLoop is the workflow of a project that chose none.
	BuildLoop = "build-loop"
	// RepositoryImport is the workflow of an import project.
	RepositoryImport = "repository-import"
	// OneWriter is one agent that returns one result.
	OneWriter = "one-writer"
	// repositoryAgent is the workflow of a repository's own agent: the build loop with the repository
	// agent in the place of the lead. It is not listed, because a person cannot choose it.
	repositoryAgent = "repository-agent"
)

// The profiles of the conversations outside a run.
const (
	ProfileProjectChat    = "project-chat"
	ProfileRepositoryChat = "repository-chat"
	ProfileStarterChat    = "starter-chat"
	ProfileGlobalChat     = "global-chat"
	ProfileArchitecture   = "architecture"
)

//go:embed shipped/*.json
var shippedFiles embed.FS

func shippedRef(kind webv1.DefinitionKind, id string) *webv1.DefinitionRef {
	return &webv1.DefinitionRef{Kind: kind, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED, Id: id}
}

var shippedWorkflows = sync.OnceValue(func() []Effective {
	var list []Effective
	add := func(body []byte) {
		w, err := Parse(body)
		if err != nil {
			// The files are part of the server's build, and a test reads them.
			panic(err)
		}
		list = append(list, Effective{
			Workflow: w, Source: webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED, Body: body, SHA256: sha256.Sum256(body),
			Ref: shippedRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, w.GetId()),
		})
	}
	for _, id := range []string{BuildLoop, OneWriter, RepositoryImport} {
		body, err := shippedFiles.ReadFile("shipped/" + id + ".json")
		if err != nil {
			panic(err)
		}
		add(body)
	}
	w := proto.CloneOf(list[0].Workflow)
	w.Id, w.Agents[0].Profile = repositoryAgent, repositoryAgent
	body, err := Marshal(w)
	if err != nil {
		panic(err)
	}
	add(body)
	return list
})

// Shipped returns the build loop that ships with the server.
func Shipped() Effective { return shippedWorkflows()[0] }

// ShippedWorkflow returns a workflow that ships with the server.
func ShippedWorkflow(id string) (Effective, bool) {
	for _, e := range shippedWorkflows() {
		if e.Workflow.GetId() == id {
			return e, true
		}
	}
	return Effective{}, false
}

// The tools of the shipped profiles. A custom profile can name any of them.
var (
	workerTools = []string{"list_tasks", "read_task", "claim_task", "finish_task", "post", "read_posts", "run_tests", "read_test_run",
		"submit_session_report", "save_handoff", "ask_owner", "request_personal_file", "read_design_record", "run_action", "read_action_run", "browser_tab"}
	teamLeadTools = []string{"repair_checkout", "start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
		"update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task", "list_tasks", "read_task", "post", "read_posts",
		"start_review_round", "close_review_round", "run_tests", "read_test_run", "submit_session_report", "save_handoff",
		"ask_owner", "request_personal_file", "record_mocks", "read_design_record", "reply_on_mockup", "run_action", "read_action_run",
		"openpencil", "browser_tab", "wait_for_work"}
	leadTools       = append(slices.Clone(teamLeadTools), "plan_sprint", "write_end_result", "move_project", "read_promoted_chat", "pause_team")
	mapTools        = []string{"map_find", "map_show", "map_path"}
	repositoryTools = append(without(leadTools, "repair_checkout", "read_promoted_chat"), "start_project", "list_projects", "read_project",
		"stop_project", "merge_project", "archive_project", "restore_project", "delete_project", "list_plan", "set_plan_goal",
		"remove_plan_goal", "set_read_up", "record_design")
	inventoryTools = []string{"record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow", "record_design", "start_import_preview"}
)

func without(names []string, removed ...string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(removed, name) })
}

func permissionTools(permission string) []string {
	for _, p := range agentactions.All() {
		if p.Name == permission {
			return p.Tools
		}
	}
	return nil
}

var shippedProfiles = sync.OnceValue(func() []*webv1.AgentProfile {
	text := func(role webv1.AgentRole) string {
		body, err := roles.ShippedText(role)
		if err != nil {
			panic(err)
		}
		return body
	}
	importWorker := without(workerTools, "ask_owner", "run_tests", "read_test_run", "browser_tab")
	importLead := append(append(without(leadTools, "start_review_round", "close_review_round", "browser_tab"), inventoryTools...),
		"set_read_up", "defer_import_baseline", "read_import_extras", "finish_import")
	importTeamLead := append(without(teamLeadTools, "ask_owner", "start_review_round", "close_review_round", "browser_tab", "run_tests", "read_test_run"), inventoryTools...)
	list := []*webv1.AgentProfile{
		{Id: "lead", Name: "Project lead", Purpose: "Plans a project, starts its teams and moves it to its end", Label: "Lead", Prompt: text(webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD), Tools: append(slices.Clone(leadTools), mapTools...)},
		{Id: "team-lead", Name: "Team lead", Purpose: "Leads one sprint and its workers", Label: "Lead", Prompt: text(webv1.AgentRole_AGENT_ROLE_TEAM_LEAD), Tools: append(slices.Clone(teamLeadTools), mapTools...)},
		{Id: "builder", Name: "Builder", Purpose: "Builds one task of a sprint", Label: "Builder", Prompt: text(webv1.AgentRole_AGENT_ROLE_BUILDER), Tools: append(slices.Clone(workerTools), mapTools...)},
		{Id: "test-writer", Name: "Test writer", Purpose: "Writes the tests of one task", Label: "Test writer", Prompt: text(webv1.AgentRole_AGENT_ROLE_TEST_WRITER), Tools: workerTools},
		{Id: "reviewer", Name: "Reviewer", Purpose: "Reviews finished work", Label: "Reviewer", Prompt: text(webv1.AgentRole_AGENT_ROLE_REVIEWER), Tools: workerTools},
		{Id: "writer", Name: "Writer", Purpose: "Writes one result alone", Label: "Builder", Prompt: roles.WriterText, Tools: []string{"return_result", "save_handoff", "submit_session_report"}},
		{Id: repositoryAgent, Name: "Repository agent", Purpose: "Looks after one repository and its projects", Label: "Lead", Prompt: text(webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT), Tools: repositoryTools},
		{Id: "import-lead", Name: "Import lead", Purpose: "Leads the import of a repository", Label: "Lead", Prompt: roles.ImportLeadText(), Tools: append(importLead, mapTools...)},
		{Id: "import-team-lead", Name: "Import team lead", Purpose: "Leads one part of an import", Label: "Lead", Prompt: text(webv1.AgentRole_AGENT_ROLE_TEAM_LEAD), Tools: append(importTeamLead, mapTools...)},
		{Id: "import-builder", Name: "Import builder", Purpose: "Makes one asset of an import", Label: "Builder", Prompt: text(webv1.AgentRole_AGENT_ROLE_BUILDER), Tools: append(append(slices.Clone(importWorker), "capture_ui_page", "start_import_preview"), mapTools...)},
		{Id: "import-test-writer", Name: "Import checker", Purpose: "Checks the assets of an import", Label: "Test writer", Prompt: roles.ImportCheckerText, Tools: importWorker},
		{Id: "import-reviewer", Name: "Import reviewer", Purpose: "Reviews an import", Label: "Reviewer", Prompt: text(webv1.AgentRole_AGENT_ROLE_REVIEWER), Tools: append(slices.Clone(importWorker), "submit_import_review")},
		{Id: "import-explorer", Name: "Import explorer", Purpose: "Reads one part of a repository for its import", Label: "Explorer", Prompt: roles.ImportExplorerText, Tools: []string{"submit_discovery_report"}},
		{Id: ProfileProjectChat, Name: "Project chat", Purpose: "Talks with the owner beside a project", Label: "Builder", Prompt: roles.ProjectChatText, Tools: []string{"list_tasks", "read_task", "read_posts", "submit_session_report", "save_handoff", "browser_tab"}},
		{Id: ProfileRepositoryChat, Name: "Repository chat", Purpose: "Talks with the owner about a repository", Label: "Lead", Prompt: text(webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT),
			Tools: append(slices.DeleteFunc(slices.Clone(repositoryTools), func(tool string) bool {
				of, _ := agentactions.Of(tool)
				return of == agentactions.AgentsStart || of == agentactions.BoardPlan || of == agentactions.ProjectDefine
			}), "propose_promotion")},
		{Id: ProfileStarterChat, Name: "Repository starter", Purpose: "Proposes a complete starter file list for review", Label: "Builder", Prompt: roles.GlobalChatText, Tools: []string{"propose_starter"}},
		{Id: ProfileGlobalChat, Name: "Global chat", Purpose: "Talks with the owner about anything", Label: "Builder", Prompt: roles.GlobalChatText},
		{Id: ProfileArchitecture, Name: "Architecture agent", Purpose: "Writes and explains the architecture map", Label: "Builder", Prompt: roles.GlobalChatText, Tools: permissionTools(agentactions.MapPlan)},
	}
	for _, p := range list {
		p.Prompt = importInstructions(p.Id, p.Prompt)
		p.Permissions = append([]string{agentactions.RepositoryRead}, agentactions.Needs(p.Tools)...)
		switch p.Id {
		case "import-explorer", ProfileStarterChat, ProfileGlobalChat, ProfileArchitecture:
		default:
			if !slices.Contains(p.Permissions, agentactions.RepositoryWrite) {
				p.Permissions = append(p.Permissions, agentactions.RepositoryWrite)
			}
		}
	}
	return list
})

// ownerTexts names the shipped profiles whose prompt the owner can replace in the settings of the role
// texts. The import's lead and the import's checker and explorer have texts of their own.
var ownerTexts = map[string]webv1.AgentRole{
	"lead": webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, "team-lead": webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
	"builder": webv1.AgentRole_AGENT_ROLE_BUILDER, "test-writer": webv1.AgentRole_AGENT_ROLE_TEST_WRITER,
	"reviewer": webv1.AgentRole_AGENT_ROLE_REVIEWER, "import-team-lead": webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
	"import-builder": webv1.AgentRole_AGENT_ROLE_BUILDER, "import-reviewer": webv1.AgentRole_AGENT_ROLE_REVIEWER,
	repositoryAgent: webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT, ProfileRepositoryChat: webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT,
}

func shippedProfile(id string) *webv1.AgentProfile {
	for _, p := range shippedProfiles() {
		if p.GetId() == id {
			return p
		}
	}
	return nil
}
