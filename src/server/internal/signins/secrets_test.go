package signins

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAntigravityPairValidation(t *testing.T) {
	for _, tc := range []struct {
		name, document string
		valid          bool
	}{
		{"opaque bytes", `{"oauth_token":"/wAB","credential_user_scope":"Yg=="}`, true},
		{"missing scope", `{"oauth_token":"YQ=="}`, false},
		{"empty token", `{"oauth_token":"","credential_user_scope":"Yg=="}`, false},
		{"null scope", `{"oauth_token":"YQ==","credential_user_scope":null}`, false},
		{"bad pad bits", `{"oauth_token":"YR==","credential_user_scope":"Yg=="}`, false},
		{"missing padding", `{"oauth_token":"YQ","credential_user_scope":"Yg=="}`, false},
		{"line break", `{"oauth_token":"YQ==\n","credential_user_scope":"Yg=="}`, false},
		{"duplicate", `{"oauth_token":"YQ==","credential_user_scope":"Yg==","oauth_token":"YQ=="}`, false},
		{"unknown", `{"oauth_token":"YQ==","credential_user_scope":"Yg==","third":"Yw=="}`, false},
		{"trailing object", `{"oauth_token":"YQ==","credential_user_scope":"Yg=="}{}`, false},
		{"retired document", `{"refresh_token":"fixture"}`, false},
		{"at decoded limit", antigravityPair(23999), true},
		{"over decoded limit", antigravityPair(24000), false},
		{"over document limit", strings.Repeat(" ", 32768) + antigravityPair(1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validSession("antigravity", []byte(tc.document)); got != tc.valid {
				t.Fatalf("Pair validation returned %t, want %t.", got, tc.valid)
			}
		})
	}
}

func antigravityPair(size int) string {
	return `{"oauth_token":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'a'}, size)) + `","credential_user_scope":"Yg=="}`
}

func TestAntigravityAndCursorTerminalCredentials(t *testing.T) {
	f := newAttemptFixture(t, "sign_in_new_terminals")
	first := f.addMachine(t, "First sign-in machine", "antigravity", "cursor")
	second := f.addMachine(t, "Other sign-in machine", "antigravity", "cursor")
	f.link.online[first], f.link.online[second] = true, true
	f.service.SetCurrentStart(func(context.Context, *store.Tx, string, string) (bool, error) { return true, nil })
	for _, tc := range []struct{ harness, document string }{
		{"antigravity", `{"oauth_token":"Zml4dHVyZS1pbml0aWFs","credential_user_scope":"Yg=="}`},
		{"cursor", `{"accessToken":"fixture-cursor-terminal"}`},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			signIn := f.add(t, tc.harness, tc.harness, "")
			id := signIn.GetId()
			if tc.harness == "antigravity" && machineState(record{harness: tc.harness, kind: subscriptionKind}, machineRow{}, false, false) != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION {
				t.Error("A machine without a Google pair should show No session.")
			}
			put := func(machine, document string, attempt *string, base, revision uint64, stored bool) {
				t.Helper()
				reply, err := f.receive(t, machine, &linkv1.PutSignInRequest{
					SignInId: id, AttemptId: attempt, BaseRevision: base,
					Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(document)},
				})
				if err != nil || reply.GetStored() != stored || reply.GetRevision() != revision {
					t.Fatalf("Expected stored=%t at revision %d, got %v (%s).", stored, revision, reply, connect.CodeOf(err))
				}
			}
			read := func(machine, document string, revision uint64) {
				t.Helper()
				reply, err := f.handOut(t, machine, id)
				if err != nil || string(reply.GetSessionDocument()) != document || reply.GetRevision() != revision {
					t.Fatalf("Machine did not receive its expected pair at revision %d (%s).", revision, connect.CodeOf(err))
				}
			}
			terminal, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
			if err != nil {
				t.Fatal(err)
			}
			attemptID := terminal.GetId()
			put(first, tc.document, &attemptID, 0, 1, true)
			put(first, tc.document, &attemptID, 0, 1, true)
			read(first, tc.document, 1)
			_, err = f.handOut(t, second, id)
			requireCode(t, err, connect.CodeFailedPrecondition)
			if tc.harness != "antigravity" {
				return
			}
			_, err = f.receive(t, second, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1,
				Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(tc.document)}})
			requireCode(t, err, connect.CodeFailedPrecondition)
			_, err = f.receive(t, first, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1,
				Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"oauth_token":"YQ=="}`)}})
			requireCode(t, err, connect.CodeInvalidArgument)
			read(first, tc.document, 1)
			f.settleBegin(t, first, f.link.last(t), link.OutcomeDone)
			f.report(t, first, finished(attemptID, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
			imported, err := f.start(t, id, second, webv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, nil)
			if err != nil {
				t.Fatal(err)
			}
			importID := imported.GetId()
			other := antigravityPair(2)
			put(second, other, &importID, 0, 1, true)
			fresh := antigravityPair(3)
			put(first, fresh, nil, 1, 2, true)
			put(first, tc.document, nil, 1, 2, false)
			read(first, fresh, 2)
			read(second, other, 1)
			f.settleBegin(t, second, f.link.last(t), link.OutcomeDone)
			f.report(t, second, finished(importID, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
			replacement, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
			if err != nil {
				t.Fatal(err)
			}
			replacementID := replacement.GetId()
			replaced := antigravityPair(4)
			put(first, replaced, &replacementID, 0, 3, true)
			put(first, fresh, nil, 2, 3, false)
			read(first, replaced, 3)
			read(second, other, 1)
			if document, exists := f.secrets.get(sessionName(id, first)); !exists || document != replaced {
				t.Fatal("The vault did not store the complete replacement pair in one machine entry.")
			}
			f.settleBegin(t, first, f.link.last(t), link.OutcomeDone)
			f.report(t, first, finished(replacementID, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
			alternate := f.add(t, tc.harness, "Alternate Google account", "")
			alternateAttempt, err := f.start(t, alternate.GetId(), first, webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
			if err != nil {
				t.Fatal(err)
			}
			f.service.refreshDescription = func(context.Context, *store.Tx, string, string, *string) (bool, error) {
				return false, nil
			}
			reply, err := f.receive(t, first, &linkv1.PutSignInRequest{
				SignInId: alternate.GetId(), AttemptId: new(alternateAttempt.GetId()),
				Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(tc.document)},
			})
			if err != nil || !reply.GetStored() || f.link.last(t).command.GetDescribeHarness().GetSignInId() != alternate.GetId() {
				t.Fatal("Capturing a nonpreferred Google account should queue a check for that account.")
			}
			f.service.refreshDescription = nil
			if _, exists := f.secrets.get(tokenName(id)); exists {
				t.Fatal("The Google pair must have no shared vault entry.")
			}
			if dump := f.dump(t); strings.Contains(dump, "Zml4dHVyZS1pbml0aWFs") {
				t.Fatal("The database contains the credential pair.")
			}
		})
	}
}

func TestNewHarnessSignInMethods(t *testing.T) {
	f := newFixture(t, "sign_in_new_methods")
	machine := f.addMachine(t, "Methods machine", "antigravity", "cursor")
	f.service.SetCurrentStart(func(context.Context, *store.Tx, string, string) (bool, error) { return true, nil })
	methods := f.service.methodCatalogue()
	if len(methods) != 4 || methods[2].GetHarness() != "antigravity" || methods[3].GetHarness() != "cursor" {
		t.Fatal("The catalogue should list Antigravity third and Cursor fourth.")
	}
	platforms := methods[2].GetPlatforms()
	if len(platforms) != 1 || platforms[0].GetPlatform() != "vertex" ||
		!slices.Equal(platforms[0].GetVariables(), []string{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION"}) ||
		len(platforms[0].GetSecretVariables()) != 0 || !platforms[0].GetCredentialsFile() {
		t.Fatal("The Antigravity platform should offer the project, location and credentials file.")
	}
	f.service.catalogue.agents = []*webv1.RegistryAgent{{Id: "gemini", Name: "Gemini CLI", Version: "fixture"}}
	f.service.catalogue.checked = time.Now()
	_, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "gemini", RegistryId: "gemini", SyncSession: true, Name: "Registered"}))
	if err != nil {
		t.Fatalf("adding a published harness account: %v", err)
	}
	_, err = f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "unpublished", Name: "Unknown"}))
	requireCode(t, err, connect.CodeInvalidArgument)
	for _, harness := range []string{"antigravity", "cursor"} {
		_, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{
			Harness: harness, Name: "Invalid key", Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: "two words"},
		}))
		requireCode(t, err, connect.CodeInvalidArgument)
		added, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{
			Harness: harness, Name: "Key", Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: "fixture.key"},
		}))
		if err != nil {
			t.Fatalf("Adding a %s key failed: %v", harness, err)
		}
		reply, err := f.handOut(t, machine, added.Msg.GetSignIn().GetId())
		if err != nil || reply.GetApiKey() != "fixture.key" {
			t.Fatalf("The %s key was not handed out: %v", harness, err)
		}
	}
	vertex := &webv1.AddSignInRequest_Platform{Platform: &webv1.PlatformSecret{
		Platform: "vertex", Variables: []*webv1.SecretVariable{{Name: "GOOGLE_CLOUD_PROJECT", Value: "fixture-project"},
			{Name: "GOOGLE_CLOUD_LOCATION", Value: "fixture-location"}},
		CredentialsFile: []byte(`{"type":"service_account"}`),
	}}
	_, err = f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "cursor", Name: "Cloud", Secret: vertex}))
	requireCode(t, err, connect.CodeInvalidArgument)
	for _, invalid := range []*webv1.PlatformSecret{
		{Platform: "vertex", Variables: vertex.Platform.Variables},
		{Platform: "vertex", CredentialsFile: vertex.Platform.CredentialsFile,
			Variables: []*webv1.SecretVariable{{Name: "GOOGLE_API_KEY", Value: "fixture-key"}}},
	} {
		_, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{
			Harness: "antigravity", Name: "Invalid cloud", Secret: &webv1.AddSignInRequest_Platform{Platform: invalid},
		}))
		requireCode(t, err, connect.CodeInvalidArgument)
	}
	added, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "antigravity", Name: "Cloud", Secret: vertex}))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := f.handOut(t, machine, added.Msg.GetSignIn().GetId())
	if err != nil || reply.GetPlatform().GetPlatform() != "vertex" ||
		!bytes.Equal(reply.GetPlatform().GetCredentialsFile(), vertex.Platform.GetCredentialsFile()) {
		t.Fatalf("The Antigravity platform credentials were not handed out (%s).", connect.CodeOf(err))
	}
}
