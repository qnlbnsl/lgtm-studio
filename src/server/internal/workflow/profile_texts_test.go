package workflow

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
)

// The prompt of a shipped profile names no tool that the profile lacks. A line that a prompt shares
// between kinds of projects says so in its own words.
func TestShippedPromptsNameTheirOwnTools(t *testing.T) {
	t.Parallel()
	toolName := regexp.MustCompile("`([a-z][a-z_]+)`")
	offered := map[string]bool{}
	for _, p := range shippedProfiles() {
		// An explorer starts only through its import, so no person writes its kind of profile.
		if problems := ProfileProblems(p); len(problems) != 0 && p.GetId() != "import-explorer" {
			t.Errorf("The shipped profile %s is not valid: %q", p.GetId(), problems)
		}
		for _, tool := range p.GetTools() {
			offered[tool] = true
		}
		importing := strings.HasPrefix(p.GetId(), "import-")
		if p.GetId() == ProfileRepositoryChat || p.GetId() == ProfileArchitecture || p.GetId() == ProfileGlobalChat {
			// These share the text of another profile, and their start adds what differs.
			continue
		}
		for _, line := range strings.Split(p.GetPrompt(), "\n") {
			if strings.Contains(line, "The project lead keeps") || importing && strings.HasPrefix(line, "- For ordinary projects only.") ||
				p.GetId() == "team-lead" && (strings.Contains(line, "start_import_preview") || strings.Contains(line, "For interface cells set to Now during Import,")) ||
				p.GetId() == "builder" && (strings.HasPrefix(line, "When an import task names interface items,") || strings.HasPrefix(line, "For an import preview,")) {
				continue
			}
			line = strings.ReplaceAll(line, "Never use `browser_tab`", "")
			for _, tool := range toolName.FindAllStringSubmatch(line, -1) {
				if _, known := agentactions.Of(tool[1]); known && !slices.Contains(p.GetTools(), tool[1]) {
					t.Errorf("The profile %s is told to use %s, which it lacks.", p.GetId(), tool[1])
				}
			}
		}
	}
	for _, p := range agentactions.All() {
		for _, tool := range p.Tools {
			// Only a custom profile decides about a step.
			if !offered[tool] && tool != "decide_step" {
				t.Errorf("No shipped profile has the tool %s.", tool)
			}
		}
	}
}

func TestShippedImportAndCheckoutTools(t *testing.T) {
	t.Parallel()
	check := func(profile string, want bool, tools ...string) {
		t.Helper()
		p := shippedProfile(profile)
		if p == nil {
			t.Fatalf("Missing shipped profile %s.", profile)
		}
		for _, tool := range tools {
			if slices.Contains(p.Tools, tool) != want {
				t.Errorf("Profile %s has the wrong grant for %s. Expected %t.", profile, tool, want)
			}
		}
	}
	for _, id := range []string{"lead", "team-lead", "import-lead", "import-team-lead", "builder", "import-builder", "import-reviewer", "import-test-writer", repositoryAgent, ProfileProjectChat} {
		check(id, id == "import-lead" || id == "import-team-lead", "record_ui_inventory", "check_ui_item", "decide_ui_region", "add_ui_flow")
		check(id, id == "import-lead" || id == "import-team-lead" || id == "import-builder", "capture_ui_page", "start_import_preview")
		check(id, id == "lead" || id == "team-lead" || id == "import-lead" || id == "import-team-lead", "repair_checkout")
	}
	for _, id := range []string{"import-lead", "import-team-lead", "import-builder", "import-reviewer", "import-test-writer"} {
		check(id, id == "import-lead", "run_tests", "read_test_run", "finish_import")
	}
	builder := shippedProfile("import-builder")
	if !allows(builder, "start_import_preview") || !allows(builder, "read_design_record") || allows(builder, "finish_import") {
		t.Errorf("The import builder needs its preview and design record without import management. Got %v.", builder.Permissions)
	}
	check("import-builder", false, "browser_tab", "defer_import_baseline", "read_import_extras", "finish_import", "set_read_up")
	check("import-lead", true, "write_end_result", "ask_owner", "start_worker")
	check("import-team-lead", false, "ask_owner")
	for _, id := range []string{"import-lead", "lead"} {
		check(id, id == "import-lead", "start_import_preview", "defer_import_baseline", "read_import_extras", "finish_import", "set_read_up")
	}
}
