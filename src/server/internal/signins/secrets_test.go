package signins

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestGeminiDocumentValidation(t *testing.T) {
	for _, input := range []struct {
		document string
		valid    bool
	}{
		{`{"refresh_token":"fixture"}`, true},
		{`{"refresh_token":""}`, false},
		{`{"refresh_token":123}`, false},
		{`{"refresh_token":null}`, false},
		{`{"access_token":"fixture"}`, false},
		{`["refresh_token","fixture"]`, false},
		{`{"refresh_token":"` + strings.Repeat("x", 32748) + `"}`, true},
		{`{"refresh_token":"` + strings.Repeat("x", 32749) + `"}`, false},
	} {
		if got := validSession("gemini", []byte(input.document)); got != input.valid {
			t.Errorf("Gemini validation returned %t for a %d-byte document, want %t.", got, len(input.document), input.valid)
		}
	}
	if validSession("cursor", []byte(`{"refresh_token":"fixture"}`)) ||
		validSession("claude", []byte(`{"refresh_token":"fixture"}`)) {
		t.Fatal("A Gemini document was accepted as a different harness's session.")
	}
}

func TestGeminiSharedDocumentRenewal(t *testing.T) {
	f := newFixture(t, "sign_in_gemini_renewal")
	first := f.addMachine(t, "First Gemini machine", "gemini")
	second := f.addMachine(t, "Second Gemini machine", "gemini")
	const initial = `{"refresh_token":"fixture-gemini-original","access_token":"fixture-gemini-access"}`
	added, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{
		Harness: "gemini", Name: "Shared Gemini",
		Secret: &webv1.AddSignInRequest_GeminiDocument{GeminiDocument: initial},
	}))
	if err != nil {
		t.Fatalf("Adding a Gemini document failed: %v", err)
	}
	id := added.Msg.GetSignIn().GetId()
	f.service.SetCurrentStart(func(_ context.Context, _ *store.Tx, machineID, signInID string) (bool, error) {
		return (machineID == first || machineID == second) && signInID == id, nil
	})
	read := func(machineID, want string, revision uint64) {
		t.Helper()
		reply, err := f.handOut(t, machineID, id)
		if err != nil || !bytes.Equal(reply.GetGeminiDocument(), []byte(want)) || reply.GetRevision() != revision {
			t.Fatalf("The machine did not receive the Gemini document at revision %d: %v", revision, err)
		}
	}
	read(second, initial, 1)
	const renewed = `{"refresh_token":"fixture-gemini-renewed"}`
	refresh := &linkv1.PutSignInRequest{
		SignInId: id, BaseRevision: 1, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(renewed)},
	}
	_, err = f.receive(t, "unnamed-machine", refresh)
	requireCode(t, err, connect.CodePermissionDenied)
	result, err := f.receive(t, first, refresh)
	if err != nil || !result.GetStored() || result.GetRevision() != 2 {
		t.Fatalf("The renewal did not advance the revision to two: %v", err)
	}
	refresh.Document = &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(initial)}
	result, err = f.receive(t, second, refresh)
	if err != nil || result.GetStored() || result.GetRevision() != 2 {
		t.Fatalf("The stale renewal did not return the current revision without writing: %v", err)
	}
	read(second, renewed, 2)
	_, err = f.service.ReplaceSignInSecret(t.Context(), request(f, &webv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &webv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: "fixture-token"},
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.ReplaceSignInSecret(t.Context(), request(f, &webv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &webv1.ReplaceSignInSecretRequest_GeminiDocument{GeminiDocument: initial},
	}))
	if err != nil {
		t.Fatal(err)
	}
	read(first, initial, 3)
	if dump := f.dump(t); strings.Contains(dump, "fixture-gemini-") {
		t.Fatal("The database contains Gemini credential material.")
	}
}

func TestGeminiAndCursorTerminalCredentials(t *testing.T) {
	f := newAttemptFixture(t, "sign_in_new_terminals")
	first := f.addMachine(t, "Shared sign-in machine", "gemini", "cursor")
	second := f.addMachine(t, "Other sign-in machine", "gemini", "cursor")
	f.link.online[first] = true
	for _, harness := range []string{"gemini", "cursor"} {
		t.Run(harness, func(t *testing.T) {
			signIn := f.add(t, harness, harness, "")
			id := signIn.GetId()
			attempt, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
			if err != nil {
				t.Fatalf("Starting the terminal failed: %v", err)
			}
			document := []byte(`{"refresh_token":"fixture-gemini-terminal"}`)
			if harness == "cursor" {
				document = []byte(`{"accessToken":"fixture-cursor-terminal"}`)
			}
			attemptID := attempt.GetId()
			request := &linkv1.PutSignInRequest{
				SignInId: id, AttemptId: &attemptID,
				Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
			}
			result, err := f.receive(t, first, request)
			if err != nil || !result.GetStored() || result.GetRevision() != 1 {
				t.Fatalf("Storing the terminal credential failed: %v", err)
			}
			result, err = f.receive(t, first, request)
			if err != nil || !result.GetStored() || result.GetRevision() != 1 {
				t.Errorf("A retry advanced the terminal credential revision or failed: %v", err)
			}
			f.service.SetCurrentStart(func(context.Context, *store.Tx, string, string) (bool, error) { return true, nil })
			if harness == "cursor" {
				reply, err := f.handOut(t, first, id)
				if err != nil || !bytes.Equal(reply.GetSessionDocument(), document) {
					t.Fatalf("Cursor's machine did not receive its session: %v", err)
				}
				_, err = f.handOut(t, second, id)
				requireCode(t, err, connect.CodeFailedPrecondition)
			} else {
				reply, err := f.handOut(t, second, id)
				if err != nil || !bytes.Equal(reply.GetGeminiDocument(), document) {
					t.Fatalf("Gemini's second machine did not receive the document: %v", err)
				}
			}
		})
	}
}

func TestNewHarnessSignInMethods(t *testing.T) {
	f := newFixture(t, "sign_in_new_methods")
	machine := f.addMachine(t, "Methods machine", "gemini", "cursor")
	f.service.SetCurrentStart(func(context.Context, *store.Tx, string, string) (bool, error) { return true, nil })
	methods := f.service.methodCatalogue()
	if len(methods) != 4 || methods[2].GetHarness() != "gemini" || methods[3].GetHarness() != "cursor" ||
		len(methods[2].GetPlatforms()) != 1 || methods[2].GetPlatforms()[0].GetPlatform() != "vertex" {
		t.Error("The catalogue is missing Gemini (including Vertex) or Cursor.")
	}
	for _, harness := range []string{"gemini", "cursor"} {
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
		Platform: "vertex", Variables: []*webv1.SecretVariable{{Name: "GOOGLE_CLOUD_PROJECT", Value: "fixture-project"}},
		CredentialsFile: []byte(`{"type":"service_account"}`),
	}}
	_, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "cursor", Name: "Cloud", Secret: vertex}))
	requireCode(t, err, connect.CodeInvalidArgument)
	added, err := f.service.AddSignIn(t.Context(), request(f, &webv1.AddSignInRequest{Harness: "gemini", Name: "Cloud", Secret: vertex}))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := f.handOut(t, machine, added.Msg.GetSignIn().GetId())
	if err != nil || reply.GetPlatform().GetPlatform() != "vertex" ||
		!bytes.Equal(reply.GetPlatform().GetCredentialsFile(), vertex.Platform.GetCredentialsFile()) {
		t.Fatalf("The Gemini Vertex sign-in was not handed out: %v", err)
	}
}
