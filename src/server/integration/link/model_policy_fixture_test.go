package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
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
	return accountUsageWithHarnesses(t, true)
}

// Both interactive and testing scenarios launch real governed projects. Supply
// a signed-in fixture account and models matching the shipped lead policy.
func configureGovernedLead(t *testing.T, f *sprintSixFixture, reviewer bool) {
	t.Helper()
	session := modelPolicySession()
	// Only the independent review needs a different provider. Keep terminal
	// scenarios on Claude, including its permission-request shape.
	if reviewer {
		program := "#!/bin/sh\nprintf '%s\\n' '" + sprintEightCodexVersion + "'\n"
		if err := os.WriteFile(filepath.Join(f.opts.Getenv("HOME"), "bin", "codex"), []byte(program), 0o700); err != nil {
			t.Fatal(err)
		}
	} else {
		session.models = session.models[:2]
	}
	session.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	description := f.standIn("describe")
	description.SessionID, description.Journal = sprintSixDescribe, ""
	description.Options = session.config(session.modes[0].id, accountUsageOpus, "medium", session.efforts)
	body, err := json.Marshal(description)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the governed harness description.")
	}
	f.lifecycleFixture.mu.Lock()
	scenario := f.lifecycleFixture.scenario
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		body := scenario(id, start)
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
		launch := session
		if start.GetHarness() == "codex" {
			config["codex"] = true
			launch.modes = sprintEightCodexModes
		} else if start.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
			launch.modes = slices.Concat(launch.modes, []itemSevenOption{{"acceptEdits", "Accept edits"}})
		}
		config["options"] = launch.config(launch.modes[0].id, model, effort, launch.efforts)
		body, err := json.Marshal(config)
		if err != nil {
			panic("the stand-in configuration cannot be encoded")
		}
		return body
	}
	f.lifecycleFixture.mu.Unlock()
	f.lifecycleFixture.prepareProjectAccounts(t, reviewer)
}

// seedOwnerProfile lets a signed-in account start an agent with the owner's own choice, which a
// Models assignment does not govern. Such a start needs a description that the machine checked with
// the account's current session. Only the login of an account of the public agent registry records
// that revision, and it downloads the agent, so this fixture records it for a stand-in's account.
// The session and the description themselves come from the real runner.
func seedOwnerProfile(t *testing.T, db *pgx.Conn, signIn, machine string) {
	t.Helper()
	waitFor(t, sprintSixWait, "the account's own description on the machine", func() bool {
		tag, err := db.Exec(t.Context(), `UPDATE sign_in_machines AS m SET description_revision = s.document_revision
FROM sign_ins AS s WHERE s.id = m.sign_in_id AND s.id = $1 AND m.machine_id = $2 AND m.state = 'works'
    AND s.document_revision > 0 AND m.session_revision = s.document_revision AND m.harness_description IS NOT NULL`, signIn, machine)
		if err != nil {
			t.Fatal(err)
		}
		return tag.RowsAffected() == 1
	})
}

// Project fixtures save Models only after the machine has described the account.
// A second lead must use the same account and the owner's existing settings.
func (f *lifecycleFixture) prepareProjectAccounts(t *testing.T, reviewer bool) {
	t.Helper()
	f.modelsOnce.Do(func() {
		f.claudeAccount = setupProjectAccounts(t, f.server, f.id, reviewer)
	})
}

func setupProjectAccounts(t *testing.T, server *servertest.Server, machine string, reviewer bool) string {
	t.Helper()
	httpClient := copyProjectHTTPClient(server.HTTPClient)
	page := lgtmv1connect.NewRunnerServiceClient(httpClient, server.URL)
	agents := lgtmv1connect.NewAgentServiceClient(httpClient, server.URL)
	signIns := lgtmv1connect.NewSignInServiceClient(httpClient, server.URL)
	added, err := signIns.AddSignIn(t.Context(), keyed(&v1.AddSignInRequest{Harness: "claude", Name: "Personal",
		Secret: &v1.AddSignInRequest_ClaudeToken{ClaudeToken: signInTokenA}}))
	if err != nil {
		t.Fatal(err)
	}
	claudeAccount := added.Msg.GetSignIn().GetId()
	var reviewerID string
	if reviewer {
		other, err := signIns.AddSignIn(t.Context(), keyed(&v1.AddSignInRequest{Harness: "codex", Name: "Independent reviewer", Secret: &v1.AddSignInRequest_ApiKey{ApiKey: methodCodexKey}}))
		if err != nil {
			t.Fatal(err)
		}
		reviewerID = other.Msg.GetSignIn().GetId()
	}
	// A reconnect can deliver Welcome before the server publishes the
	// machine as online. A scan requires the latter.
	waitForClient(t, page, machine, v1.RunnerState_RUNNER_STATE_ONLINE)
	if _, err := page.ScanRunnerHarnesses(t.Context(), keyed(&v1.ScanRunnerHarnessesRequest{Id: machine})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the fixture's Studio account", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := agents.WatchHarnessChoices(ctx, connect.NewRequest(&v1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		ready := func(harness, account string) bool {
			return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *v1.HarnessChoice) bool {
				return choice.GetRunnerId() == machine && choice.GetHarness() == harness && choice.GetSignInId() == account && choice.GetDescription().GetSignedIn()
			})
		}
		return ready("claude", claudeAccount) && (!reviewer || ready("codex", reviewerID))
	})
	// A connection can report the account before the scan it started has
	// finished describing the other harnesses. Keep the signed-in inventory
	// stable between the preview and the keyed save.
	observer := openObserver(t, server)
	// Snapshot cases copy this database before test cleanup. PostgreSQL
	// needs every observer to have disconnected by then.
	defer closeSprintFiveObserver(t, observer)
	waitFor(t, sprintSixWait, "the model inventory used by the fixture", func() bool {
		return scalar[bool](t, observer, `SELECT NOT EXISTS(SELECT 1 FROM link_commands WHERE machine_id=$1 AND action IN ('scan_harnesses','describe_harness') AND outcome IS NULL)`, machine)
	})
	server.KeepModelDefaults(t, newPairedID())
	return claudeAccount
}
