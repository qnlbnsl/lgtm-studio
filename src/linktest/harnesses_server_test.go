package linktest

import (
	"context"
	"encoding/json"
	"maps"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Two signed peers exercise the protobuf transport and machine isolation of the Google pair.
func TestAntigravitySessionAcrossMachineLinks(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	page := server.Clients(t)
	signIns := lgtmv1connect.NewSignInServiceClient(server.HTTPClient, server.URL)
	link := server.Link()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	const initial = `{"oauth_token":"Zmlyc3Q=","credential_user_scope":"c2NvcGU="}`
	const renewal = `{"oauth_token":"cmVuZXdlZA==","credential_user_scope":"c2NvcGU="}`
	const other = `{"oauth_token":"c2Vjb25k","credential_user_scope":"b3RoZXI="}`
	added, err := signIns.AddSignIn(ctx, keyed(&webv1.AddSignInRequest{
		Harness: "antigravity", Name: "Google",
	}))
	if err != nil {
		t.Fatalf("Adding the Antigravity subscription failed (%s).", connect.CodeOf(err))
	}
	id := added.Msg.GetSignIn().GetId()
	type peer struct {
		machineID string
		token     string
		stream    *connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]
	}
	open := func(name string) peer {
		t.Helper()
		opts := newClient(t, new(diagnostics))
		machineID := join(t, page, opts, server.URL)
		approve(t, page, machineID, name)
		stream := link.Open(ctx)
		t.Cleanup(func() {
			_ = stream.CloseRequest()
			_ = stream.CloseResponse()
		})
		welcome := authenticateScriptedLink(t, stream, server.SigningPublicKey, opts, machineID, 1)
		version := "1.5.23"
		sendPairedFrame(t, stream, pairedEvent(&linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessesFound{
			HarnessesFound: &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "antigravity", Version: &version}}},
		}}))
		return peer{machineID: machineID, token: welcome.GetConnectionToken(), stream: stream}
	}
	begin := func(machine peer, method webv1.SignInMethod) *linkv1.Command {
		t.Helper()
		var attemptID string
		waitFor(t, 5*time.Second, "the Antigravity machine to accept the sign-in attempt", func() bool {
			reply, err := signIns.StartMachineSignIn(ctx, keyed(&webv1.StartMachineSignInRequest{
				SignInId: id, ClientId: machine.machineID, Method: method,
			}))
			switch connect.CodeOf(err) {
			case connect.CodeFailedPrecondition, connect.CodeAlreadyExists:
				return false
			}
			if err != nil {
				t.Fatalf("Starting an Antigravity sign-in attempt failed (%s).", connect.CodeOf(err))
			}
			attemptID = reply.Msg.GetAttempt().GetId()
			return attemptID != ""
		})
		for {
			command := receivePairedFrame(t, machine.stream).GetCommand()
			attempt := command.GetBeginSignIn()
			if attempt.GetAttemptId() != attemptID {
				continue
			}
			if attempt.GetHarness() != "antigravity" || attempt.GetSignInId() != id || int32(attempt.GetMethod()) != int32(method) {
				t.Fatal("BeginSignIn carried the wrong harness, sign-in or method.")
			}
			return command
		}
	}
	read := func(machine peer, want string, revision uint64) {
		t.Helper()
		req := connect.NewRequest(&linkv1.GetSignInRequest{SignInId: id})
		req.Header().Set(sprintSevenTokenHeader, machine.token)
		reply, err := link.GetSignIn(ctx, req)
		if revision == 0 {
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("The second machine should have no session yet (%s).", connect.CodeOf(err))
			}
			return
		}
		var expected, actual map[string]string
		if err != nil || reply.Msg.GetRevision() != revision ||
			json.Unmarshal([]byte(want), &expected) != nil ||
			json.Unmarshal(reply.Msg.GetSessionDocument(), &actual) != nil ||
			!maps.Equal(actual, expected) {
			t.Fatalf("The machine did not receive its Antigravity pair at revision %d (%s).", revision, connect.CodeOf(err))
		}
	}
	write := func(machine peer, attemptID *string, document string, base, revision uint64, stored bool) {
		t.Helper()
		req := connect.NewRequest(&linkv1.PutSignInRequest{
			SignInId: id, AttemptId: attemptID, BaseRevision: base,
			Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(document)},
		})
		req.Header().Set(sprintSevenTokenHeader, machine.token)
		reply, err := link.PutSignIn(ctx, req)
		if err != nil || reply.Msg.GetStored() != stored || reply.Msg.GetRevision() != revision {
			t.Fatalf("PutSignIn with base revision %d should return stored=%t at revision %d (%s).",
				base, stored, revision, connect.CodeOf(err))
		}
	}
	finish := func(machine peer, command *linkv1.Command) {
		t.Helper()
		sendPairedFrame(t, machine.stream, pairedEvent(&linkv1.Event{
			Number: 2, Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
				AttemptId: command.GetBeginSignIn().GetAttemptId(), Outcome: linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN,
			}},
		}))
		sendPairedFrame(t, machine.stream, pairedResult(command.GetId(), command.GetAttempt(), 2))
	}

	first := open("Antigravity first machine")
	firstAttempt := begin(first, webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL)
	firstAttemptID := firstAttempt.GetBeginSignIn().GetAttemptId()
	write(first, &firstAttemptID, initial, 0, 1, true)
	read(first, initial, 1)
	write(first, nil, renewal, 1, 2, true)
	write(first, nil, initial, 1, 2, false)
	read(first, renewal, 2)
	finish(first, firstAttempt)

	second := open("Antigravity second machine")
	secondAttempt := begin(second, webv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER)
	read(second, "", 0)
	secondAttemptID := secondAttempt.GetBeginSignIn().GetAttemptId()
	write(second, &secondAttemptID, other, 0, 1, true)
	read(second, other, 1)
	finish(second, secondAttempt)
}
