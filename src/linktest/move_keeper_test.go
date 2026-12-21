package linktest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestKeeperStartsAgentWithLongTemporaryDirectory(t *testing.T) {
	// Serial. This case changes the process environment.
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	f.useScenario(lifecycleRunning)
	long := filepath.Join(t.TempDir(), strings.Repeat("x", 110))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	t.Setenv("XDG_RUNTIME_DIR", "")

	lead, start, _ := f.createLead(t, "Start an agent with a long temporary directory.")
	settled := f.log.wait(t, 15*time.Second, "the lead to start or fail", lead, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) || agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED
	})
	if !lifecycleWorking(settled) {
		t.Fatalf("the lead failed to start: %v", settled.GetFailure())
	}
	f.waitMarker(t, start, "answered")
}

func TestInstalledHarnessWithoutAccountIsSignedOut(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	opts := newClient(t, new(diagnostics))
	installVersionProbe(t, &opts)
	scripts := t.TempDir()
	fixture := f.tools
	fixture.ScriptDirectory = scripts
	attachSprintFiveRunner(&opts, fixture)
	// The stand-in opens an invalid session, which the client cannot describe.
	script := []byte(`{"session_id":"` + strings.Repeat("x", 257) + `"}`)
	if err := writeLifecycleFile(filepath.Join(scripts, "describe.json"), script); err != nil {
		t.Fatal(err)
	}
	id := join(t, f.page, opts, f.server.URL)
	approve(t, f.page, id, "Signed-out fixture")
	startClient(t, opts)
	waitForClient(t, f.page, id, webv1.ClientState_CLIENT_STATE_ONLINE)

	ctx, cancel := context.WithTimeout(t.Context(), filesWait)
	defer cancel()
	watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	for watch.Receive() {
		choices := watch.Msg().GetAll().GetChoices()
		if choice := watch.Msg().GetSaved(); choice != nil {
			choices = []*webv1.HarnessChoice{choice}
		}
		for _, choice := range choices {
			if choice.GetClientId() != id || choice.GetHarness() != "claude" || choice.GetResult() == nil {
				continue
			}
			if choice.GetSignInId() != "" || choice.GetFailure() != webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT {
				t.Fatalf("the installed harness reported %v without an account", choice.GetResult())
			}
			return
		}
	}
	t.Fatalf("the harness choice did not arrive: %v", watch.Err())
}
