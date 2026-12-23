package agents

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"google.golang.org/protobuf/proto"
)

func TestInteractiveSeatbeltRunsKeeperAndHooks(t *testing.T) {
	t.Parallel()
	program, ok := sandbox.Choose("")
	if !ok {
		t.Skip("Seatbelt is unavailable on this machine")
	}
	build, native := buildACPFixture(t), nativeFixture(t)
	// The stand-in checks the selected sign-in, the private temporary folder, and Git's empty
	// helper. Its SessionStart and Stop then have to reach the keeper through Seatbelt.
	launcher := filepath.Join(t.TempDir(), "claude")
	source := "#!/bin/sh\n" +
		"test \"$CLAUDE_CODE_OAUTH_TOKEN\" = '" + signInTestToken + "' || exit 21\n" +
		"helper=$(/usr/bin/git config --get credential.helper) || exit 22\n" +
		"test -z \"$helper\" || exit 23\n" +
		"test \"$CLAUDE_CODE_TMPDIR\" = \"$TMPDIR\" && test -d \"$TMPDIR\" || exit 24\n" +
		"exec '" + native.Program + "' \"$@\"\n"
	if err := os.WriteFile(launcher, []byte(source), 0o500); err != nil {
		t.Fatal(err)
	}
	native.Program, native.ClaudeOverride = launcher, launcher
	native.Members[launcher] = sha256.Sum256([]byte(source))
	signIns := &signInFetcherDouble{}
	ownerHome := claimTestRoot(t)
	f := newRunnerFixture(t, build, 1, func(o *Options) {
		o.Keepers = true
		o.Env = []string{"HOME=" + ownerHome, "PATH=/usr/bin:/bin"}
		o.SignIns = signIns
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
		o.Isolation = NewIsolation(t.Context(), IsolationOptions{
			StateFolder: o.StateDir, Home: ownerHome, ClientProgram: build.helper, SearchPath: "/usr/bin:/bin",
		})
		o.Isolation.record(sandbox.Result{State: sandbox.StateWorks, Program: program})
	})
	defer func() {
		if EndAgentsMain(f.root) != 0 {
			t.Error("a keeper of the test did not end")
		}
	}()
	checkout := f.repo(t, "lead")
	f.git(t, checkout, "config", "credential.helper", "osxkeychain")
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.SignInId = runnerAgent, checkout, proto.String(signInTestID)
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	turn := waitRow(t, f, "the opening turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil }).GetTurnEnded()
	if turn.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("the opening turn ended with %v", turn)
	}
	if asked := signIns.requests(); len(asked) != 1 || asked[0] != signInTestID {
		t.Fatalf("the runner requested the sign-ins %q, want the selected sign-in", asked)
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}
