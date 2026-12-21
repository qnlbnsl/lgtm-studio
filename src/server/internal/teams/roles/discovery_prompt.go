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
	scope := "Expand statement 1 for a portable, secret-free .lgtm/repository.md guide. Resolve product selection, UI scope and external design sources with the owner before adding optional deliverables."
	if len(parts) > 0 {
		opening = "Update only the following parts of the existing Studio import at commit " + head + ": " + strings.Join(parts, ", ") + ". Begin Define in this project. Read .lgtm/repository.md and the saved setup first. Preserve unaffected assets and decisions."
		scope = "Keep the repository guide current. Ask only about choices required for this update. Do not install packages or run tests without this import's explicit choice."
	}
	sections := []string{opening,
		"Start independent read-only discovery workers in parallel as capacity permits, one per assignment below. Use start_worker with role explorer, permission_level read_only, read_only_boundary true, in_lead_checkout true, required_capabilities [read_only_scouting], complexity medium, complexity_reason and the relevant work_area. Escalate only unresolved assignments to high complexity with the exact question, prior findings and a reason. Use no sprint_id, task_id or branch. Start each task with Subject: and its short name. Collect reports through Studio. Reuse completed findings. Release completed workers after saving their findings. As slots open start the remaining assignments. Do not poll."}
	for _, part := range DiscoveryParts(parts) {
		if task, ok := DiscoveryTask(part); ok {
			sections = append(sections, "Set discovery_part to "+part+". "+task)
		} else {
			sections = append(sections, "Studio handles Architecture separately. Do not start a map yourself.")
		}
	}
	if len(parts) == 0 || slices.Contains(parts, "tests") {
		scope += " Use import_choice testing when suites exist."
	}
	if len(parts) == 0 || slices.Contains(parts, "interface") || slices.Contains(parts, "dependencies") {
		scope += " Use import_choice environment before package preparation for requested previews."
	}
	return strings.Join(append(sections,
		"Each report must include the commit, supporting paths and gaps. Read only during discovery. No installs, test runs, app launches, product edits or product plans. Never claim a complete architecture map from a folder listing.",
		scope+" Preserve explicit skips. Studio writes .lgtm/studio.json. Never request approval for that file or ask whether to start this project again."), "\n\n")
}
