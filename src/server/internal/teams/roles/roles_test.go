package roles

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var allRoles = []webv1.AgentRole{
	webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_BUILDER,
	webv1.AgentRole_AGENT_ROLE_TEST_WRITER, webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

// The four shipped files compose within the limits, each role has its own text, and the lead's
// text lists LGTM Studio's five tools.
func TestShippedInstructions(t *testing.T) {
	t.Parallel()
	library := Library{}
	seen := map[[sha256.Size]byte]bool{}
	for _, role := range allRoles {
		file, _ := fileName(role)
		body, err := shipped.ReadFile("shipped/" + file)
		if err != nil || len(body) == 0 || len(body) > MaxRoleTextBytes {
			t.Fatalf("The shipped file %s is missing or larger than a saved role text may be.", file)
		}
		got, err := library.Compose(role, "Builder 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %s did not compose.", file)
		}
		if got.Role != role || !strings.HasPrefix(got.Text, "LGTM Studio calls you Builder 1.\n\n") ||
			!strings.HasSuffix(got.Text, string(body)) || got.SHA256 != sha256.Sum256([]byte(got.Text)) ||
			!bytes.Equal(got.Hash(), got.SHA256[:]) {
			t.Fatalf("The instructions of %s are not the name line, the shipped file and its hash.", file)
		}
		if seen[got.SHA256] {
			t.Fatalf("The instructions of %s repeat another role's.", file)
		}
		seen[got.SHA256] = true
	}
}

func TestComposeRefusesUnknownRoleAndName(t *testing.T) {
	t.Parallel()
	library := Library{}
	if _, err := library.Compose(webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, "Builder 1"); err == nil {
		t.Error("A role without a file composed instructions.")
	}
	for _, name := range []string{"", "Builder\n1", strings.Repeat("a", maxNameBytes+1), "\xff"} {
		if _, err := library.Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, name); err == nil {
			t.Errorf("The name %q composed instructions.", name)
		}
	}
}

func TestImportLeadInstructions(t *testing.T) {
	t.Parallel()
	l := Library{}
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD} {
		regular, err := l.Compose(role, "Lead")
		if err != nil {
			t.Fatal(err)
		}
		for _, importing := range []bool{true, false} {
			start := &linkv1.StartAgent{ImportLead: importing}
			got, _, err := l.ComposeStart(t.Context(), nil, role, "Lead", "project", "", start, "")
			if err != nil || got.SHA256 != sha256.Sum256([]byte(got.Text)) || !bytes.Equal(got.Hash(), start.InstructionsSha256) {
				t.Fatal("incorrect start hash", err)
			}
			for _, rule := range []string{"fallback_harnesses", "user_model_grant_id", "assignment policy"} {
				if !strings.Contains(got.Text, rule) {
					t.Errorf("%v lacks launch guidance for %s", role, rule)
				}
			}
			if importing && role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
				for _, text := range []string{got.Text, DiscoveryPrompt("head", nil), DiscoveryPrompt("head", []string{"tests"})} {
					if !strings.Contains(text, "Save and start import") || strings.Contains(text, "Finish in Extras") || strings.Contains(text, "After Finish") {
						t.Error("The Import lead must use the label on the Extras button.")
					}
					if !strings.Contains(text, "finish_import") || !strings.Contains(text, "session_report") {
						t.Error("The lead needs the final report tool.")
					}
					if !strings.Contains(text, "testing_candidate") {
						t.Error("The testing question needs the staged candidate signal.")
					}
				}
				if !strings.Contains(got.Text, "# Repository import lead") || strings.Contains(got.Text, "plan_sprint") || !strings.Contains(got.Text, ".lgtm/studio.json") {
					t.Fatal("import received the wrong workflow")
				}
			} else if got.Text != regular.Text {
				t.Fatal("ordinary project or team lead instructions changed")
			}
		}
	}
}

func TestImportBrowserInstructions(t *testing.T) {
	t.Parallel()
	l := Library{}
	for _, role := range []webv1.AgentRole{
		webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
		webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_REVIEWER,
	} {
		start := &linkv1.StartAgent{ImportLead: role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD}
		got, _, err := l.ComposeStart(t.Context(), nil, role, "Agent", "project", "", start, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"read_design_record", "preview_id", "route", "viewport", "clicks", "screenshot",
			"style_selector", "style_properties", "style_attributes", "color_scheme", "browser.computedStyles", "preview_failure",
			"Never use `browser_tab`", "saved revision"} {
			if !strings.Contains(got.Text, key) {
				t.Errorf("%v lacks import browser guidance for %q", role, key)
			}
		}
		isLead := role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD || role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
		var rules []string
		if isLead || role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
			rules = append(rules, "one pixel higher or lower", "edges of letters, icons and lines", "softer previews",
				"complete lines, icons and dots", "corners", "wrong text", "colour", "position", "broken links")
		}
		if isLead {
			rules = append(rules, "decide_ui_region", "evidence hash with a reason", "false_positive", "without recapturing or asking the owner",
				"before handoff", "two linked pages", "second page is visible", "both themes", "once with `record_design`")
		} else if role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
			rules = append(rules, "Reviewers cannot decide regions")
		}
		if role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD || role == webv1.AgentRole_AGENT_ROLE_BUILDER {
			rules = append(rules, "same folder", "without a leading slash")
		}
		if role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
			rules = append(rules, "exact submitted commit", "read-only", "private preview", "shared reference", "verify its revision", "pending integration checks", "every task check")
			if strings.Contains(got.Text, "start_import_preview") {
				t.Error("reviewers cannot launch previews")
			}
		} else {
			rules = append(rules, "start_import_preview", "$PORT", "preferred port", "Never install project packages from the shell")
		}
		if role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
			rules = append(rules, "update_sprint", "depends_on", "queued", "shared example", "Serialize writes")
		}
		for _, rule := range rules {
			if !strings.Contains(got.Text, rule) {
				t.Errorf("%v lacks %q", role, rule)
			}
		}
	}
}

func TestImportTeamAssignments(t *testing.T) {
	t.Parallel()
	l := Library{}
	team, _, err := l.ComposeStart(t.Context(), nil, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, "Team", "project", "", &linkv1.StartAgent{TeamLead: true, ImportLead: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"Decompose", "During an import, report questions to the import lead", "For ordinary projects only. When `start_worker` finds no other vendor", "without a manual round", "For ordinary projects only. Call `start_review_round`", "For ordinary projects only. Call `close_review_round`",
		"For ordinary projects, also run a check yourself. During an import, read the command and the exit code that the builder recorded.", "only the packages of the interface paths on Now", "inputs for writing", "complete candidate in parallel", "approved base", "shared reference", "Integrate saved work before the independent review"} {
		if !strings.Contains(team.Text, rule) {
			t.Errorf("missing team rule %q", rule)
		}
	}
	builder, _, err := l.ComposeStart(t.Context(), nil, webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder", "project", "", &linkv1.StartAgent{ImportWorker: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"For an import, use only the assigned observations and local fixtures", "Do not run test suites during an import", "For ordinary projects only. Search for other tests", "writable worktree", "claimed build task", "private preview", "Never capture or save", "Never merge", "new name", "team preview_id", "Prepare when needed", "expected and observed"} {
		if !strings.Contains(builder.Text, rule) {
			t.Errorf("missing builder rule %q", rule)
		}
	}
	for _, stale := range []string{"generated review task", "Never integrate before review", "independent verdict in Verify", "single limited installation", "ask your team lead for the running preview", "A builder installs"} {
		if strings.Contains(builder.Text+team.Text, stale) {
			t.Errorf("obsolete import instruction %q", stale)
		}
	}
}
