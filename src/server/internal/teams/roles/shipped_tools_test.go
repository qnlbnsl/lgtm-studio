package roles

import (
	"os"
	"slices"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The runner writes the list of an agent's tools from the tools that its start has, so no shipped
// text holds a list of its own, which could name another set.
func TestShippedInstructionsPointAtTheGeneratedToolList(t *testing.T) {
	t.Parallel()
	library := Library{}
	for _, role := range append(slices.Clone(allRoles), webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT) {
		got, err := library.Compose(role, "Builder 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose.", role)
		}
		if strings.Contains(got.Text, "| Tool |") || strings.Contains(got.Text, "\n| `") {
			t.Errorf("The shipped instructions of %v hold a table of tools.", role)
		}
		if !strings.Contains(got.Text, "under the heading `Your LGTM Studio tools`") {
			t.Errorf("The shipped instructions of %v do not name the list of tools.", role)
		}
	}
}

func TestShippedLeadsFollowCommandsToCompletion(t *testing.T) {
	t.Parallel()
	library := Library{}
	for role, recipient := range map[webv1.AgentRole]string{
		webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD: "the owner",
		webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:    "the project lead",
	} {
		got, err := library.Compose(role, "Lead 1")
		if err != nil {
			t.Fatal(err)
		}
		_, section, found := strings.Cut(got.Text, "\n## Waiting for commands\n")
		if !found {
			t.Errorf("%v has no instructions for waiting for commands", role)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for _, rule := range []string{
			"foreground", "exit code", "background shell command",
			"same job", "before ending your turn", "still running",
			"`run_tests`", "`read_test_run`", "run identifier",
			"report the result to " + recipient, "how to recheck", "another message is needed",
			"Never promise an automatic follow-up", "recheck the original job",
		} {
			if !strings.Contains(section, rule) {
				t.Errorf("%v lacks %q in its instructions for waiting for commands", role, rule)
			}
		}
	}
}

// Issue 1892: the project lead's and the team lead's shipped instructions name the two tools of a
// review round where they describe a review.
func TestShippedLeadsNameTheReviewRoundTools(t *testing.T) {
	t.Parallel()
	library := Library{}
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD} {
		got, err := library.Compose(role, "Lead 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose: %v", role, err)
		}
		_, rounds, found := strings.Cut(got.Text, "\n## Review rounds\n")
		if !found {
			t.Errorf("The shipped instructions of %v have no section on review rounds.", role)
			continue
		}
		rounds, _, _ = strings.Cut(rounds, "\n## ")
		for _, rule := range []string{
			"`start_review_round`", "`close_review_round`", "one full", "unresolved blockers",
			"owner's approval before round 3", "`plan_growth_warning`", "`blockers_and_majors`",
			"`scope_after`", "`next_scope_after`",
		} {
			if !strings.Contains(rounds, rule) {
				t.Errorf("The review rounds of %v lack %q.", role, rule)
			}
		}
	}
}

func TestAllShippedMessagingRules(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("shipped")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile("shipped/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if strings.Contains(text, "message_worker") || strings.Contains(text, "message_project") {
			t.Errorf("%s offers a retired tool", entry.Name())
		}
		if !strings.Contains(text, "`post`") {
			continue
		}
		for _, rule := range []string{"needs_reply", "action_required", "reply_to_post_id", "answer", "passive", "Never repeat a handoff"} {
			if !strings.Contains(text, rule) {
				t.Errorf("%s is missing %q", entry.Name(), rule)
			}
		}
	}
}
