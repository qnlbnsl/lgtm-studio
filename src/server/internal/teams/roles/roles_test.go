package roles

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var allRoles = []webv1.AgentRole{
	webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_BUILDER,
	webv1.AgentRole_AGENT_ROLE_TEST_WRITER, webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

// The four shipped files compose within the limits, each role has its own text, and the lead's
// text lists LGTM Studio's five tools.
func TestShippedInstructions(t *testing.T) {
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
	lead, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, "Project lead")
	for _, tool := range []string{"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers"} {
		if !strings.Contains(lead.Text, "`"+tool+"`") {
			t.Errorf("The lead's instructions do not list the tool %s.", tool)
		}
	}
}

func TestComposeRefusesUnknownRoleAndName(t *testing.T) {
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
