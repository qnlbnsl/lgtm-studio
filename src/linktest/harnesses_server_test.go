package linktest

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The two signed peers speak the real link without starting a harness. This checks the server's
// part of H3 while the Gemini program and its preflight remain separate from the server task.
func TestGeminiDocumentRenewalAcrossMachineLinks(t *testing.T) {
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	page := server.Clients(t)
	signIns := lgtmv1connect.NewSignInServiceClient(server.HTTPClient, server.URL)
	link := server.Link()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	const initial = `{"refresh_token":"fixture-first-refresh"}`
	const renewal = `{"refresh_token":"fixture-second-refresh"}`
	added, err := signIns.AddSignIn(ctx, keyed(&webv1.AddSignInRequest{
		Harness: "gemini", Name: "Shared Gemini",
		Secret: &webv1.AddSignInRequest_GeminiDocument{GeminiDocument: initial},
	}))
	if err != nil {
		t.Fatalf("Adding the shared Gemini sign-in failed (%s).", connect.CodeOf(err))
	}
	id := added.Msg.GetSignIn().GetId()
	open := func(name string) string {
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
		version := "0.72.0"
		event := &linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessesFound{
			HarnessesFound: &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "gemini", Version: &version}}},
		}}
		if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}); err != nil {
			t.Fatal("Sending the Gemini scan failed.")
		}
		for {
			frame, err := stream.Receive()
			if err != nil {
				t.Fatalf("Receiving the Gemini description command failed (%s).", connect.CodeOf(err))
			}
			if describe := frame.GetCommand().GetDescribeHarness(); describe.GetHarness() == "gemini" && describe.GetSignInId() == id {
				break
			}
		}
		return welcome.GetConnectionToken()
	}
	first := open("Gemini first machine")
	second := open("Gemini second machine")
	read := func(token, want string, revision uint64) {
		t.Helper()
		req := connect.NewRequest(&linkv1.GetSignInRequest{SignInId: id})
		req.Header().Set(sprintSevenTokenHeader, token)
		reply, err := link.GetSignIn(ctx, req)
		if err != nil || reply.Msg.GetRevision() != revision || !bytes.Equal(reply.Msg.GetGeminiDocument(), []byte(want)) {
			t.Fatalf("The machine link did not receive the Gemini document at revision %d (%s).", revision, connect.CodeOf(err))
		}
	}
	read(first, initial, 1)
	write := connect.NewRequest(&linkv1.PutSignInRequest{
		SignInId: id, BaseRevision: 1,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(renewal)},
	})
	write.Header().Set(sprintSevenTokenHeader, first)
	reply, err := link.PutSignIn(ctx, write)
	if err != nil || !reply.Msg.GetStored() || reply.Msg.GetRevision() != 2 {
		t.Fatalf("The first machine could not store its renewal (%s).", connect.CodeOf(err))
	}
	read(second, renewal, 2)
}
