package workflow

import "strings"

const importDispatch = `
## Keep the import moving

Start independent approved tasks together. Studio shares the available resources between projects. A start returns started, failed or waiting. For waiting, keep the identifier and wait for the notice. Do not resubmit. Resolve an actual failure before replacing a worker.

Queue shared components first. To find outstanding capture_ui_page or check_ui_item batches use list_queued true. Follow next_cursor using cursor. To withdraw a queued duplicate send cancel true, list_id and, for another worker, agent_id. Never cancel active work.

On a wake, read the new notice and unread posts. Use list_tasks with your sprint_id and the relevant states. Keep task identifiers and last_event. Read a changed task with read_task and status_only true for progress. Read the full task before judging its work or if summary_cut is true. Avoid polling, replaying logs and pasting full tool replies. Hand over just the commit, changed states, evidence references, blockers and next action.
`

// Import leads need their own acceptance rules and the shared protections.
// Ordinary product development and its manual review rounds are out of scope.
func importInstructions(id, prompt string) string {
	switch id {
	case "import-lead":
		return prompt + "\nUse list_queued true on capture_ui_page or check_ui_item. Follow next_cursor using cursor. Cancel queued duplicates with cancel true, list_id and agent_id. A waiting start reports started or failed. Wait for its notice. Use read_task with status_only true for progress. Read full evidence before acceptance.\n"
	case "import-team-lead":
		var kept []string
		for _, section := range strings.Split(prompt, "\n## ") {
			name, _, _ := strings.Cut(section, "\n")
			switch name {
			case "LGTM Studio's tools":
				section = name + "\nUse wait_for_work for explicit dependencies. Name the affected statements when wording changes. Stay in your assigned sprint. Coordinate a combined save with the import lead."
			case "Waiting for commands":
				section = name + "\nWait for an exit code and verify results. Recheck the original job on resume. Never promise a follow-up without a confirmed wake."
			case "Sizing work":
				section = name + "\nChoose the riskiest changed surface and explain complexity. Split high-risk tasks into smaller independently verifiable changes when possible."
			case "Ordinary work with As you go", "The build loop for ordinary projects", "Review rounds", "Testing in proportion on ordinary projects":
				continue
			}
			kept = append(kept, section)
		}
		return strings.Join(kept, "\n## ") + importDispatch
	}
	return prompt
}
