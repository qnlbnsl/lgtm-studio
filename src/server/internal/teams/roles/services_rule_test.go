package roles

import (
	"strings"
	"testing"
)

// Sprint 10: every shipped role file carries the one rule on LGTM Studio's own services.
// An agent never installs, updates, restarts or stops them, and it asks instead.
func TestShippedInstructionsKeepAgentsOffTheServices(t *testing.T) {
	t.Parallel()
	library := Library{}
	for _, role := range allRoles {
		got, err := library.Compose(role, "Builder 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %v did not compose.", role)
		}
		text := got.Text
		for _, part := range []string{
			"LGTM Studio's own services run the machine you work on.",
			"Never install, update, restart or stop them",
			"`deploy/stack-service.sh`",
			"`deploy/install-client.sh`",
		} {
			if !strings.Contains(text, part) {
				t.Errorf("The shipped instructions of %v lack the services rule part %q.", role, part)
			}
		}
	}
}
