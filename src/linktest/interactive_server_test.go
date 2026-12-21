package linktest

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestInteractiveServerAdvertisesOnlyTheProvenKeeper(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	clients := server.Clients(t)
	wire, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(issueToken(t, clients, server.URL), "lgtm1_"))
	if err != nil {
		t.Fatal(err)
	}
	var token linkv1.JoinToken
	if err := proto.Unmarshal(wire, &token); err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := server.Link().Join(t.Context(), connect.NewRequest(&linkv1.JoinRequest{
		TokenId: token.GetTokenId(), TokenSecret: token.GetSecret(), MachinePublicKey: publicKey, HostName: "interactive-fixture",
	}))
	if err != nil {
		t.Fatal(err)
	}
	machineID := joined.Msg.GetMachineId()
	approve(t, clients, machineID, "Interactive fixture")
	httpClient := copyProjectHTTPClient(server.HTTPClient)
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(httpClient, server.URL)
	models := lgtmv1connect.NewSettingsServiceClient(httpClient, server.URL)
	scope := &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
	readModels := func() *webv1.ResolvedModelDefaults {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		watch, err := models.WatchModelDefaults(ctx, connect.NewRequest(&webv1.WatchModelDefaultsRequest{Scope: scope}))
		if err != nil {
			t.Fatal(err)
		}
		defer watch.Close()
		if !watch.Receive() {
			t.Fatalf("The Models settings snapshot was not received: %v", watch.Err())
		}
		views := watch.Msg().GetAll().GetViews()
		if len(views) != 1 {
			t.Fatalf("The Models settings snapshot has %d views, want one.", len(views))
		}
		return views[0]
	}
	before := readModels()
	// Before inventory arrives, Models records empty default ladders without inventing a model.
	savedModels, err := models.SetModelDefaults(t.Context(), keyed(&webv1.SetModelDefaultsRequest{
		Scope: scope, BaseRevision: before.GetLocal().GetRevision(), PreviewSources: before.GetSources(), InitialFill: true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if savedModels.Msg.GetView().GetLocal().GetRevision() != before.GetLocal().GetRevision()+1 {
		t.Fatal("The Models settings did not record the initial defaults.")
	}

	save := func(harness string) (*webv1.HarnessDefault, error) {
		t.Helper()
		res, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{
			Settings: &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
				Harness: harness, RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
			}}},
		}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetSettings().GetHarnesses()[0], nil
	}
	row, err := save("claude")
	if err != nil || row.GetInteractiveSupport() != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_NO_MACHINE {
		t.Fatalf("Before the scan, Claude should be saved with no eligible machine: %v, %v", row, err)
	}

	stream := openPairedStream(t, server.Link())
	hello := &linkv1.Hello{MachineId: machineID, LinkRevision: linkRevision, RunId: newPairedID(), FirstEventNumber: 1}
	challenge := scriptedChallenge(t, stream, server.SigningPublicKey, hello)
	if err := sendScriptedProof(stream, privateKey, hello, challenge); err != nil {
		t.Fatal(err)
	}
	requirePairedWelcome(t, stream, 0)
	sendPairedFrame(t, stream, pairedEvent(&linkv1.Event{Number: 1, HappenedAt: timestamppb.Now(),
		Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
			{Name: "claude", Version: proto.String("2.1.331"), Interactive: true},
			{Name: "codex", Version: proto.String("fixture"), Interactive: true},
		}}},
	}))
	for got := receivePairedFrame(t, stream).GetEventAck(); got.GetThrough() != 1; {
		got = receivePairedFrame(t, stream).GetEventAck()
	}
	row, err = save("claude")
	if err != nil || row.GetInteractiveSupport() != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE ||
		row.GetRunMode() != webv1.RunMode_RUN_MODE_INTERACTIVE {
		t.Fatalf("The admitted inventory did not enable Claude's saved default: %v, %v", row, err)
	}
	if _, err := save("codex"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The server accepted a machine's claim for unproven Codex: %v", err)
	}
	if !proto.Equal(readModels().GetLocal(), savedModels.Msg.GetView().GetLocal()) {
		t.Fatal("The run-mode and inventory updates changed the saved Models defaults.")
	}
}
