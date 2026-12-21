package linktest

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestAntigravityClientRecordedChoices pairs the real client and server, replaying
// the version and session choices from the scrubbed Antigravity exchange.
func TestAntigravityClientRecordedChoices(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	opts := newClient(t, new(diagnostics))
	home := opts.Getenv("HOME")
	bin, scripts, root := filepath.Join(home, "bin"), filepath.Join(home, "scripts"), filepath.Join(home, "repos")
	for _, dir := range []string{bin, scripts, root} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte("#!/bin/sh\nprintf '%s\\n' '1.5.23'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalGetenv := opts.Getenv
	opts.Getenv = func(name string) string {
		if name == "PATH" {
			return bin
		}
		return originalGetenv(name)
	}

	cfg := sprintSevenConfig{}
	cfg.Version, cfg.SessionID, cfg.Options = "1.5.23", "session-1", recordedAntigravityChoices(t)
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLifecycleFile(filepath.Join(scripts, "describe.json"), data); err != nil {
		t.Fatal(err)
	}
	fixture := f.tools
	fixture.ScriptDirectory = scripts
	attachSprintFiveRunner(&opts, fixture)
	id := join(t, f.page, opts, f.server.URL)
	writeItemSevenSettings(t, opts.StateDir, root, 8)
	approve(t, f.page, id, "Antigravity client fixture")
	startClient(t, opts)
	waitForClient(t, f.page, id, webv1.ClientState_CLIENT_STATE_ONLINE)
	added, err := f.signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{
		Harness: "antigravity", Name: "Fixture API key",
		Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: "synthetic-agy-key"},
	}))
	if err != nil {
		t.Fatalf("Adding the fixture key failed (%s).", connect.CodeOf(err))
	}
	if _, err := f.page.ScanClientHarnesses(t.Context(), keyed(&webv1.ScanClientHarnessesRequest{Id: id})); err != nil {
		t.Fatalf("Scanning the fixture harness failed (%s).", connect.CodeOf(err))
	}

	ctx, cancel := context.WithTimeout(t.Context(), filesWait)
	defer cancel()
	watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
	if err != nil {
		t.Fatalf("Opening the harness choices failed (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	for watch.Receive() {
		choices := watch.Msg().GetAll().GetChoices()
		if choice := watch.Msg().GetSaved(); choice != nil {
			choices = []*webv1.HarnessChoice{choice}
		}
		for _, choice := range choices {
			if choice.GetClientId() != id || choice.GetHarness() != "antigravity" ||
				choice.GetSignInId() != added.Msg.GetSignIn().GetId() || !choice.GetDescription().GetSignedIn() {
				continue
			}
			desc := choice.GetDescription()
			for _, model := range desc.GetModels() {
				if model.GetId() == "gemini-4-hydrogen" {
					return
				}
			}
			t.Fatal("The recorded Hydrogen model did not cross the machine link.")
		}
	}
	t.Fatalf("The Antigravity choices did not arrive (%s).", connect.CodeOf(watch.Err()))
}

func recordedAntigravityChoices(t *testing.T) []map[string]any {
	t.Helper()
	path := filepath.Join("..", "client", "internal", "runner", "testdata", "harnesses", "antigravity", "exchange.jsonl")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var frame struct {
			ID     json.RawMessage
			Result struct {
				Options []map[string]any `json:"configOptions"`
			}
		}
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		if string(frame.ID) == "2" && len(frame.Result.Options) > 0 {
			return frame.Result.Options
		}
	}
	t.Fatalf("The Antigravity recording has no session choices (%v).", scanner.Err())
	return nil
}
