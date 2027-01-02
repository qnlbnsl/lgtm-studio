package agents

import (
	"slices"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The server names the tools of each start, from the profile of its agent. These lists are the ones
// of the shipped profiles, for the tests of this package.
var (
	projectChatToolNames       = []string{"list_tasks", "read_task", "read_posts", "submit_session_report", "save_handoff", browserTabTool}
	leadAndRepositoryToolNames = []string{"start_worker", "read_worker", "stop_worker", "list_workers",
		answerWorkerTool, "plan_sprint", "update_sprint", "move_sprint", "wait_for_work", "pause_team", "add_tasks", "update_task", "assign_task",
		"list_tasks", "read_task", "post", "read_posts", "write_end_result", "move_project",
		"start_review_round", "close_review_round", "run_tests", "read_test_run", "submit_session_report", "save_handoff", "ask_owner", "request_personal_file", "record_mocks", "read_design_record", "reply_on_mockup", "run_action", "read_action_run", "openpencil", browserTabTool}
	workerToolNames = []string{"list_tasks", "read_task", "claim_task", "finish_task", "post", "read_posts",
		"run_tests", "read_test_run", "submit_session_report", "save_handoff", "ask_owner", "request_personal_file", "record_mocks", "read_design_record", "reply_on_mockup", "run_action", "read_action_run", browserTabTool}
	leadToolNames       = append([]string{readPromotedChatTool, "repair_checkout"}, leadAndRepositoryToolNames...)
	repositoryToolNames = append(slices.Clone(leadAndRepositoryToolNames), "start_project", "list_projects", "read_project",
		"stop_project", "merge_project", "archive_project", "restore_project", "delete_project", "list_plan", "set_plan_goal",
		"remove_plan_goal", "propose_promotion", "set_read_up", "record_design")
)

// testScope is the kind of a start, whose shipped profile gives its tools.
type testScope struct {
	toolSet                          linkv1.AgentToolSet
	repositoryChat, importLead       bool
	teamLead, importWorker, mapTools bool
	// steps adds the tools of a profile that works on a step.
	steps bool
	// explorer is an explorer that holds a part of the discovery of an import.
	explorer       bool
	importReviewer bool
}

func (s testScope) scope() toolScope {
	return toolScope{toolSet: s.toolSet, tools: s.names(), repositoryChat: s.repositoryChat, importLead: s.importLead}
}

func (s testScope) definitions() []map[string]any { return s.scope().definitions() }

func toolsOfSet(set linkv1.AgentToolSet) []map[string]any {
	return testScope{toolSet: set}.definitions()
}

// withTools gives a start the tools of its shipped profile, as the server does.
func withTools(start *linkv1.StartAgent) *linkv1.StartAgent {
	lead := start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	worker := start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	start.Tools = testScope{
		toolSet: start.GetToolSet(), importLead: lead && start.GetImportLead(), teamLead: lead && start.GetTeamLead(),
		importWorker: worker && start.GetImportWorker(), mapTools: (lead || worker) && start.GetMapTools(),
		repositoryChat: start.GetChatId() != "" && start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY,
	}.names()
	return start
}

func teamControlTool(name string) bool {
	switch name {
	case "start_worker", "message_worker", "read_worker", "stop_worker", "list_workers", answerWorkerTool:
		return true
	}
	return name != "post" && boardTools[name] && !slices.Contains(projectChatToolNames, name)
}

func (s testScope) names() []string {
	names := s.setNames()
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		switch name {
		case "plan_sprint", "write_end_result", "move_project", "pause_team", readPromotedChatTool, "set_read_up", "defer_import_baseline", "read_import_extras", "finish_import":
			return s.teamLead
		case "record_mocks", "reply_on_mockup":
			return s.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
		case "start_review_round", "close_review_round":
			return s.importLead
		case "ask_owner", "run_tests", "read_test_run":
			return s.importWorker || (s.importLead && s.teamLead)
		case browserTabTool:
			return s.importLead || s.importWorker
		case "propose_promotion":
			return !s.repositoryChat
		}
		return false
	})
	if s.steps && len(names) > 0 {
		names = append(names, "return_result", "decide_step")
	}
	if s.mapTools && (s.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || s.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER) {
		return append(names, mapToolNames...)
	}
	return names
}

func (s testScope) setNames() []string {
	switch s.toolSet {
	case linkv1.AgentToolSet_AGENT_TOOL_SET_STARTER:
		return []string{"propose_starter"}
	case linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD:
		if s.importLead {
			return append(slices.Clone(leadToolNames), "record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow", "record_design", "set_read_up", "start_import_preview", "defer_import_baseline", "read_import_extras", "finish_import")
		}
		return leadToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY:
		if s.repositoryChat {
			return slices.DeleteFunc(slices.Clone(repositoryToolNames), teamControlTool)
		}
		return repositoryToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER:
		if s.explorer {
			return []string{discoveryReportTool}
		}
		if s.importReviewer {
			return append(slices.Clone(workerToolNames), "submit_import_review")
		}
		return workerToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT:
		return projectChatToolNames
	case linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE:
		// The dedicated Architecture agent has its ten tools and no other (tools_architecture.go).
		return architectureToolNames
	default:
		return nil
	}
}
