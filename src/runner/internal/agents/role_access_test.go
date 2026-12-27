package agents

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The client offers every tool that a profile can name, and no tool that no permission covers. A
// start with another tool is refused by its name.
func TestToolCatalogMatchesTheAgentActions(t *testing.T) {
	t.Parallel()
	catalog := map[string]bool{}
	for _, d := range toolDefinitions() {
		name := d["name"].(string)
		catalog[name] = true
		if _, known := agentactions.Of(name); !known {
			t.Errorf("No permission covers the tool %s.", name)
		}
	}
	for _, p := range agentactions.All() {
		for _, name := range p.Tools {
			if !catalog[name] {
				t.Errorf("The client does not offer the tool %s of the permission %s.", name, p.Name)
			}
		}
	}
	if got := unknownTool(&link.StartAgent{Tools: []string{"post", "launch_rocket"}}); got != "launch_rocket" {
		t.Errorf("The unknown tool of the start is %q.", got)
	}
}
