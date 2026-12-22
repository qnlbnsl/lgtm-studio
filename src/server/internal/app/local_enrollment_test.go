package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

func TestLocalHostEnrollmentSurvivesRestart(t *testing.T) {
	t.Parallel()
	cfg := localConfig(t)
	// The desktop serves the website on a different port from the machine link.
	cfg.PublicURL = "http://" + testAddress(t)
	keys := &testUserKeys{}
	server := startLocal(t, cfg, keys)
	owner := appClient(t)
	signIn(t, owner, useAddress(cfg, cfg.ListenAddr))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// The join-token command runs alongside the server without the website password.
	command := cfg
	command.Password = ""
	text, err := CreateLocalJoinToken(ctx, command, keys, true)
	if err != nil {
		t.Fatalf("Issuing a local host token while the server was running failed: %v", err)
	}
	token, err := machines.DecodeToken(text)
	if err != nil || token.GetAddress() != "http://"+server.Addr().String() {
		t.Fatal("The local host token did not name the machine listener.")
	}
	link := linkv1connect.NewLinkServiceClient(&http.Client{Transport: owner.Transport}, token.GetAddress())
	machine, err := machinetest.Join(ctx, link, text, "desktop")
	if err != nil {
		t.Fatalf("The desktop could not join with its pinned server identity: %v", err)
	}
	stream, welcome, err := ConnectSprintFiveAppPeer(t, ctx, link, machine)
	if err != nil {
		t.Fatalf("The desktop could not open its first signed stream: %v", err)
	}
	if welcome.GetState().GetApproval() != linkv1.Approval_APPROVAL_WAITING || welcome.GetConnectionToken() != "" {
		t.Fatal("The local host bypassed approval.")
	}
	peer := &projectPeer{stream: stream}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 2}}})
	machine.AcknowledgedEventNumber, machine.LastEventNumber = peer.mark, peer.mark
	_ = stream.CloseRequest()
	_ = stream.CloseResponse()

	clients := lgtmv1connect.NewClientServiceClient(owner, token.GetAddress())
	const name = "Local desktop"
	approved, err := clients.ApproveClient(ctx, connect.NewRequest(&webv1.ApproveClientRequest{Id: machine.ID, Name: name}))
	if err != nil || !approved.Msg.GetClient().GetHostsServer() {
		t.Fatalf("The owner could not approve the machine as the server host: %v", err)
	}
	closeApp(t, server)
	owner.CloseIdleConnections()
	startLocal(t, cfg, keys)

	// The original website session must still see the durable machine before it reconnects.
	watch, err := clients.WatchClients(ctx, connect.NewRequest(&webv1.WatchClientsRequest{}))
	if err != nil {
		t.Fatalf("The owner could not watch machines after restart: %v", err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("The owner received no machine snapshot after restart: %v", watch.Err())
	}
	rows := watch.Msg().GetAll().GetClients()
	if len(rows) != 1 || rows[0].GetId() != machine.ID || !rows[0].GetHostsServer() ||
		rows[0].GetState() != webv1.ClientState_CLIENT_STATE_OFFLINE || rows[0].GetOs() != "Fixture" {
		t.Fatal("Restart lost the offline host or its saved report.")
	}
	_, err = machinetest.Join(ctx, link, text, "another desktop")
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != connect.CodePermissionDenied ||
		refusal.Meta().Get("Lgtm-Join-Refusal") != string(machines.RefusalUsed) {
		t.Fatal("The server did not reject a second machine with the used token.")
	}
	stream, resumed, err := ConnectSprintFiveAppPeer(t, ctx, link, machine)
	if err != nil {
		t.Fatalf("The enrolled desktop could not authenticate after restart: %v", err)
	}
	if resumed.GetState().GetApproval() != linkv1.Approval_APPROVAL_APPROVED || resumed.GetState().GetName() != name ||
		resumed.GetConnectionToken() == "" || resumed.GetLastEventNumber() != peer.mark {
		t.Fatal("The signed reconnect did not restore the approved desktop and its acknowledged event.")
	}
	peer.stream = stream
	peer.qualify(t, &linkv1.Facts{Os: "Fixture", Cores: 4})
	for watch.Receive() {
		row := watch.Msg().GetSaved()
		if row.GetId() == machine.ID && row.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE && row.GetCores() == 4 {
			check := connect.NewRequest(&webv1.RecheckLocalAccountsRequest{Id: machine.ID})
			check.Header().Set("Lgtm-Request-Key", "desktop-after-restart")
			if _, err := clients.RecheckLocalAccounts(ctx, check); err != nil {
				t.Fatalf("Local check after restart: %v", err)
			}
			return
		}
	}
	t.Fatalf("The website did not see the enrolled host online with fresh reports: %v", watch.Err())
}
