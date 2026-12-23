package agents

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// This follows the runner's launch into the sandbox's actual home mount. No sandbox program
// needs to run to reproduce two agents reading and changing the same backing file.
func TestAgentSandboxHomesArePrivateAndSurviveRestart(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	checkout := filepath.Join(layout.home, "work")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	newIsolation := func() *Isolation {
		iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home})
		iso.record(sandbox.Result{State: sandbox.StateWorks, Program: "/usr/bin/true", Nested: []string{codexHarness}})
		return iso
	}
	iso := newIsolation()
	launchHome := func(agent, start, harness string, level linkv1.PermissionLevel) (adapterLaunch, string) {
		t.Helper()
		launch, err := iso.startLaunch(adapterLaunch{Program: "/usr/bin/true", Harness: harness}, start, checkout, "",
			&linkv1.StartAgent{AgentId: agent, Harness: harness, PermissionLevel: level})
		if err != nil {
			t.Fatal(err)
		}
		_, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin", "HOME=" + layout.home}, dir)
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		for _, row := range plan.Rows {
			if row.Kind == sandbox.RowBind && row.Target == layout.home {
				return launch, row.Source
			}
		}
		t.Fatal("the sandbox has no home mount")
		return adapterLaunch{}, ""
	}
	first, home := launchHome("agent-1", "start-1", codexHarness, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS)
	if err := os.WriteFile(filepath.Join(home, "conversation"), []byte("agent one's conversation"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{codexHarness, claudeHarness, cursorHarness, antigravityHarness, "other-harness"} {
		t.Run(harness, func(t *testing.T) {
			// Serial. The parent closes the checkout when it returns.
			_, other := launchHome("agent-2-"+harness, "start-2-"+harness, harness, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			if data, err := os.ReadFile(filepath.Join(other, "conversation")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("another agent sees agent one's home file: %q, %v", data, err)
			}
			if err := os.WriteFile(filepath.Join(other, "conversation"), []byte("other agent's conversation"), 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
	removeSandboxTemp(first)
	iso = newIsolation() // A new client process has no in-memory mapping of the agent's home.
	_, resumed := launchHome("agent-1", "start-resumed", codexHarness, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
	if resumed != home {
		t.Errorf("a restart changed the agent's home: %s, want %s", resumed, home)
	}
	if data, err := os.ReadFile(filepath.Join(resumed, "conversation")); err != nil || string(data) != "agent one's conversation" {
		t.Errorf("a restart lost or another agent changed the conversation: %q, %v", data, err)
	}
}

func TestCodexAgentHomesKeepSignInLinksAndConversationAfterRestart(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	fetcher := &signInFetcherDouble{reply: codexSessionReply(codexTestSession("initial"), 1)}
	newRunner := func() *Runner { return &Runner{opts: Options{StateDir: state, SignIns: fetcher}} }
	r := newRunner()
	prepare := func(agent, start string) harnessSignIn {
		t.Helper()
		signInID := signInTestID
		request := signInStartRequest(codexHarness, &signInID)
		request.AgentId = agent
		signIn, err := r.leadSignIn(t.Context(), &lead{agent: agent, id: start}, request)
		if err != nil {
			t.Fatal(err)
		}
		return signIn
	}
	first := prepare(signInTestAgent, signInTestStart)
	second := prepare(codexTestAgent2, codexTestStart2)
	if first.Home == second.Home || first.CodexSession == "" || first.CodexSession != second.CodexSession {
		t.Fatal("the agents did not get separate harness homes with one sign-in session")
	}
	if err := os.WriteFile(filepath.Join(first.Home, "conversation.jsonl"), []byte("first agent's conversation"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(second.Home, "conversation.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("another agent sees the harness conversation: %v", err)
	}
	renewed := codexTestSession("renewed")
	if err := os.WriteFile(filepath.Join(first.Home, "auth.json"), renewed, 0o600); err != nil {
		t.Fatal(err)
	}
	r = newRunner()
	resumed := prepare(signInTestAgent, "resumed-start")
	if resumed.Home != first.Home {
		t.Fatal("a new runner lost the agent's harness home")
	}
	if data, err := os.ReadFile(filepath.Join(resumed.Home, "conversation.jsonl")); err != nil || string(data) != "first agent's conversation" {
		t.Errorf("a restart lost the harness conversation: %q, %v", data, err)
	}
	for _, signIn := range []harnessSignIn{resumed, second} {
		for _, name := range []string{"auth.json", "auth.lock"} {
			if target, err := os.Readlink(filepath.Join(signIn.Home, name)); err != nil || target != filepath.Join(first.CodexSession, name) {
				t.Errorf("a restart changed the %s credential link: %q, %v", name, target, err)
			}
		}
		if data, err := os.ReadFile(filepath.Join(signIn.Home, "auth.json")); err != nil || string(data) != string(renewed) {
			t.Errorf("a restart lost the renewed credential: %q, %v", data, err)
		}
	}
}
