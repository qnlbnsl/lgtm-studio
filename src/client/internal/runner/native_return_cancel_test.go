package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestNativeCancelDuringThePasteAbandonsTheReturn checks finding 6 of the review of x8: a
// cancellation that arrives while the keeper's paste waits for its Return is decided under the
// lock that decides the Return. The keeper writes no Return, the program never runs the cancelled
// message, the paste is erased from the editor, and the turn ends as cancelled.
func TestNativeCancelDuringThePasteAbandonsTheReturn(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	native := nativeFixture(t)
	f := newRunnerFixture(t, buildACPFixture(t), 2, func(o *Options) {
		o.StartGuard = startGuard
		o.toolsSocket = shortRunnerSocket(t)
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "Open"
	start := f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil)
	<-start.done
	start.require(t, runnerDone)
	waitRow(t, f, "goal to end", func(row *linkv1.Event) bool { return row.GetTurnEnded().GetTurn() == 1 })

	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	page, err := manager.Attach(f.ctx, request.GetTerminalId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	defer context.AfterFunc(f.ctx, func() { _ = page.Close() })()
	const text = "Never run this cancelled message."
	prompt := f.prompt(t, runnerStart, 2, text)
	var seen strings.Builder
	for !strings.Contains(seen.String(), text) {
		chunk, err := page.Receive()
		if err != nil {
			t.Fatal(err)
		}
		seen.Write(chunk.Data)
	}
	// The paste is in the editor, and the Return follows half a second later.
	cancel := f.admit(t, &linkv1.Command{Id: "cancel-2", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 2,
	}}}, nil)
	cancel.require(t, runnerDone)
	<-prompt.done
	ended := waitRow(t, f, "the cancelled turn", func(row *linkv1.Event) bool { return row.GetTurnEnded().GetTurn() == 2 })
	if ended.GetTurnEnded().GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatalf("Turn 2 ended as %v, want cancelled.", ended.GetTurnEnded().GetOutcome())
	}
	// The erased paste leaves the editor empty, and the program ran no prompt hook for the message.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if l, _ := f.runner.natives.Load(runnerStart); l != nil && l.(*lead).native.host.EmptyInput() {
			break
		}
		if time.Now().After(deadline) {
			l, _ := f.runner.natives.Load(runnerStart)
			t.Fatalf("The abandoned paste stayed in the program's editor: %+v.", l.(*lead).native.host.Screen())
		}
		time.Sleep(50 * time.Millisecond)
	}
	home, _ := agentHarnessHome(f.root, runnerAgent)
	hooks, _ := os.ReadFile(filepath.Join(home, "fake-hooks.jsonl"))
	if strings.Contains(string(hooks), text) {
		t.Fatalf("The program ran the cancelled message: %s", hooks)
	}
}
