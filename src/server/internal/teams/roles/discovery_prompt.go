package roles

import (
	"slices"
	"strings"
)

// DiscoveryParts is shared by the opening prompt and the saved assignments.
// The guide always needs a product inventory. Studio owns the architecture job.
func DiscoveryParts(parts []string) []string {
	if len(parts) == 0 {
		return []string{"products", "dependencies", "interface", "tests", "architecture"}
	}
	result := []string{"products"}
	if slices.Contains(parts, "dependencies") || slices.Contains(parts, "tests") || slices.Contains(parts, "interface") {
		result = append(result, "dependencies")
	}
	for _, part := range []string{"interface", "tests", "architecture"} {
		if slices.Contains(parts, part) {
			result = append(result, part)
		}
	}
	return result
}

// DiscoveryPrompt supplies the operational instructions for Define.
func DiscoveryPrompt(head string, parts []string) string {
	opening := "Import this repository from commit " + head + ". You are the import project lead. The owner already started this project. Begin Define."
	scope := "Expand statement 1 for a portable, secret-free .lgtm/repository.md guide. Use the confirmed Extras scope for optional deliverables."
	if len(parts) > 0 {
		opening = "Update only the following parts of the existing Studio import at commit " + head + ": " + strings.Join(parts, ", ") + ". Begin Define in this project. Read .lgtm/repository.md and the saved setup first. Preserve unaffected assets and decisions."
		scope = "Keep the repository guide current. Ask only about choices required for this update. Do not install packages or run tests without this import's explicit choice."
	}
	sections := []string{opening,
		"Only when the owner explicitly says the import is done, even with unfinished work, wait for any pending publication and call finish_import as your last act. Include a compact session_report of results, decisions, blockers and remaining work without secrets. While session recording is on, add retrospective for one concrete lesson, or no_lesson for the reason that there is none. Studio reconciles the selection, returns complete or partial and archives you. On resume use read_import_extras and continue only remaining work and changed paths. On refresh, complete any reported merge conflict in the import worktree without asking the owner for Git work. Wait for any pending map, reconcile the guide, then call move_project to delivery even for a map-only refresh.",
		"Call read_import_extras on startup, on resume, before scope questions and before assigning work. The discovery comes first. Studio refuses every import_choice and single_product until the architecture map is ready and each explorer has reported, or the owner goes on without the missing part. Start each explorer before you end the turn, then end it when only running parts remain. Studio sends you a message for each result and for each decision of the owner. After the discovery resolve Products. For one product record single_product true with set_read_up without asking. For several products use ask_owner with import_choice products and component_paths per option. Give one option per product, up to 32 options. Use exact component_paths from inventory.components or their subpaths in read_import_extras. Separate inventory components such as src and src/web are independent. Within one component, use distinct subpaths and never combine a folder with its descendant. Repeat shared paths in each product that uses them. Reuse confirmed decisions. Read timing on each entry in extras.cells. Only 'now' selects work for this import. With 'as_you_go', defer test proposals until first use and capture the original screen before its first edit. 'skip' excludes the cell.",
		"Start independent read-only discovery workers in parallel as capacity permits, one per assignment below. Leave harness, model_id, effort_id and fallback_harnesses to the saved assignment policy. Use start_worker with role explorer, permission_level read_only, read_only_boundary true, in_lead_checkout true, required_capabilities [read_only_scouting], complexity medium, complexity_reason and the relevant work_area. Escalate only unresolved assignments to high complexity with the exact question, prior findings and a reason. Use no sprint_id, task_id or branch. Start each task with Subject: and its short name. Collect reports through Studio. Reuse completed findings. Release completed workers after saving their findings. As slots open start the remaining assignments. Do not poll."}
	for _, part := range DiscoveryParts(parts) {
		if task, ok := DiscoveryTask(part); ok {
			sections = append(sections, "Set discovery_part to "+part+". "+task)
		} else {
			sections = append(sections, "Studio handles Architecture separately. Do not start a map yourself. The owner retries a map that did not complete.")
		}
	}
	if len(parts) == 0 || slices.Contains(parts, "tests") {
		scope += " The owner decides about tests, coverage, design and previews in Extras. Ask no question about them. When read_import_extras returns testing_candidate false, document discovered commands in the repository guide without configuring a runner."
	}
	if len(parts) == 0 || slices.Contains(parts, "interface") {
		scope += " After the owner saves Extras in Define, resolve import_choice environment once for all selected interface paths, even when packages are installed. Reuse the answer. Only Prepare when needed permits installation. Run with existing packages allows launch alone. Skip previews forbids both."
	}
	return strings.Join(append(sections,
		"Each explorer hands in its report with submit_discovery_report. Each report must include the commit, supporting paths and gaps. Read only during discovery. No installs, test runs, app launches, product edits or product plans. Never claim a complete architecture map from a folder listing.",
		scope+" Wait until the owner selects “Save and start import” in Extras, discovery is complete and all applicable scope questions have answers. Then confirm the final Define draft with import_scope_ready true in write_end_result. Declare what each statement covers in its scope: the guide, the original design or cells of extras.cells. The confirmation starts Import when the guide and every Now cell are covered and nothing lies beyond the saved Extras. Send anything beyond them as a proposal, which the owner decides in Deliverables. Preserve explicit skips. Studio writes .lgtm/studio.json. Never request approval for that file or ask whether to start this project again."), "\n\n")
}
