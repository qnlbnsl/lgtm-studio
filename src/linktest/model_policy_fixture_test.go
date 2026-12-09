package linktest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// modelPolicySession advertises approved launch identities and the medium effort used by
// the shipped Models ladders. Synthetic aliases cannot establish model availability.
func modelPolicySession() itemSevenSession {
	session := itemSevenSmallSession()
	session.models = []itemSevenOption{{accountUsageOpus, "Opus"}, {"claude-sonnet-5-5", "Sonnet"}, {"gpt-6.1-sol", "Sol"}}
	session.efforts = []itemSevenOption{{"low", "Low"}, {"medium", "Medium"}, {"high", "High"}}
	return session
}

func modelPolicyWorkerArguments(role, task string) map[string]any {
	return map[string]any{"role": role, "task": task, "work_area": "backend", "complexity": "medium",
		"complexity_reason": "A bounded acceptance fixture task."}
}

// newInteractiveFixture retains the usage and terminal controls, and completes the account
// and Models setup that an owner needs before starting a governed Claude Code agent.
func newInteractiveFixture(t *testing.T) *accountUsageFixture {
	t.Helper()
	f := newAccountUsageFixture(t)
	session := modelPolicySession()
	// These terminal scenarios need Claude workers, including its permission-request shape.
	session.models = session.models[:2]
	session.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	description := f.standIn("describe")
	description.SessionID, description.Journal = sprintSixDescribe, ""
	description.Options = session.config(session.modes[0].id, accountUsageOpus, "medium", session.efforts)
	body, err := json.Marshal(description)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the governed harness description.")
	}
	f.lifecycleFixture.mu.Lock()
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		body := f.scenario(id, start)
		var config map[string]any
		if json.Unmarshal(body, &config) != nil {
			panic("the stand-in configuration cannot be decoded")
		}
		model, effort := start.GetModelId(), start.GetEffortId()
		if model == "" {
			model = accountUsageOpus
		}
		if effort == "" {
			effort = "medium"
		}
		config["options"] = session.config(session.modes[0].id, model, effort, session.efforts)
		body, err := json.Marshal(config)
		if err != nil {
			panic("the stand-in configuration cannot be encoded")
		}
		return body
	}
	f.lifecycleFixture.mu.Unlock()
	signIns := lgtmv1connect.NewSignInServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	added, err := signIns.AddSignIn(t.Context(), keyed(&v1.AddSignInRequest{Harness: "claude", Name: "Personal",
		Secret: &v1.AddSignInRequest_ClaudeToken{ClaudeToken: signInTokenA}}))
	if err != nil {
		t.Fatal(err)
	}
	f.rescan(t)
	waitFor(t, sprintSixWait, "the interactive fixture's Studio account", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&v1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *v1.HarnessChoice) bool {
			return choice.GetClientId() == f.id && choice.GetHarness() == "claude" &&
				choice.GetSignInId() == added.Msg.GetSignIn().GetId() && choice.GetDescription().GetSignedIn()
		})
	})
	f.server.KeepModelDefaults(t, newPairedID())
	return f
}
