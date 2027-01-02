// Package agentactions is the one list of the Studio tools and permissions that an agent profile can
// name. The server checks a profile and each call against it, and the runner offers a start's tools
// by the same names.
package agentactions

import "slices"

// The permissions of a profile. A permission is asked for by a profile. What an agent may decide
// with it comes from its place in a workflow.
const (
	RepositoryRead  = "repository.read"
	RepositoryWrite = "repository.write"
	RepositoryGuide = "repository.guide"
	AgentsStart     = "agents.start"
	BoardRead       = "board.read"
	BoardPost       = "board.post"
	BoardPlan       = "board.plan"
	BoardWork       = "board.work"
	ProjectDefine   = "project.define"
	ProjectsManage  = "projects.manage"
	PlanManage      = "plan.manage"
	ResultReturn    = "result.return"
	StepDecide      = "step.decide"
	TestsRun        = "tests.run"
	ActionsRun      = "actions.run"
	OwnerAsk        = "owner.ask"
	DesignRead      = "design.read"
	DesignWrite     = "design.write"
	ImportManage    = "import.manage"
	BrowserUse      = "browser.use"
	MapRead         = "map.read"
	MapPlan         = "map.plan"
	SessionRecord   = "session.record"
)

// Permission is one permission with the tools that need it.
type Permission struct {
	Name        string
	Description string
	Tools       []string
}

var permissions = []Permission{
	{RepositoryRead, "Read the files of the project", nil},
	{RepositoryWrite, "Change the files of the project", []string{"repair_checkout"}},
	{RepositoryGuide, "Write the repository's guide", []string{"set_read_up"}},
	{AgentsStart, "Start, stop and answer other agents", []string{"start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker", "pause_team"}},
	{BoardRead, "Read tasks and posts", []string{"list_tasks", "read_task", "read_posts", "read_promoted_chat"}},
	{BoardPost, "Write posts", []string{"post"}},
	{BoardPlan, "Plan sprints and tasks, and move sprints", []string{"plan_sprint", "update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task", "start_review_round", "close_review_round", "wait_for_work"}},
	{BoardWork, "Claim and finish tasks", []string{"claim_task", "finish_task"}},
	{ProjectDefine, "Write the end result and move the project", []string{"write_end_result", "move_project"}},
	{ProjectsManage, "Start, merge and archive projects", []string{"start_project", "list_projects", "read_project", "stop_project", "merge_project", "archive_project", "restore_project", "delete_project", "propose_promotion"}},
	{PlanManage, "Change the repository's plan", []string{"list_plan", "set_plan_goal", "remove_plan_goal"}},
	{ResultReturn, "Return the result of a step", []string{"return_result", "propose_starter", "submit_discovery_report", "submit_import_review"}},
	{StepDecide, "Accept or refuse the result of a step", []string{"decide_step"}},
	{TestsRun, "Run the repository's tests", []string{"run_tests", "read_test_run"}},
	{ActionsRun, "Run the repository's actions", []string{"run_action", "read_action_run"}},
	{OwnerAsk, "Ask the owner", []string{"ask_owner", "request_personal_file"}},
	{DesignRead, "Read the design record", []string{"read_design_record"}},
	{DesignWrite, "Change designs and mockups", []string{"record_mocks", "reply_on_mockup", "record_design", "openpencil", "record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow"}},
	{ImportManage, "Use the import tools assigned to this profile", []string{"start_import_preview", "defer_import_baseline", "read_import_extras", "finish_import"}},
	{BrowserUse, "Use the browser tab", []string{"browser_tab"}},
	{MapRead, "Read the saved architecture map", []string{"map_find", "map_show", "map_path"}},
	{MapPlan, "Write the architecture map", []string{
		"architecture_overview", "architecture_find", "architecture_show", "architecture_path", "architecture_files",
		"architecture_read_source", "architecture_submit_plan", "architecture_describe", "architecture_answer", "architecture_submit_review",
	}},
	{SessionRecord, "Record the session", []string{"submit_session_report", "save_handoff"}},
}

var permissionOf = func() map[string]string {
	of := map[string]string{}
	for _, p := range permissions {
		for _, tool := range p.Tools {
			of[tool] = p.Name
		}
	}
	return of
}()

// All returns every permission in the order that a person reads. The caller must not change it.
func All() []Permission { return permissions }

// Of returns the permission that a tool needs, and false for a name that is no tool.
func Of(tool string) (string, bool) {
	p, ok := permissionOf[tool]
	return p, ok
}

// Known reports whether a name is a permission.
func Known(permission string) bool {
	return slices.ContainsFunc(permissions, func(p Permission) bool { return p.Name == permission })
}

// Needs returns the permissions that a list of tools needs, in the order of All.
func Needs(tools []string) []string {
	var needed []string
	for _, p := range permissions {
		if slices.ContainsFunc(p.Tools, func(tool string) bool { return slices.Contains(tools, tool) }) {
			needed = append(needed, p.Name)
		}
	}
	return needed
}
