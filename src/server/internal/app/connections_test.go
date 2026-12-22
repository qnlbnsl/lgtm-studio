package app

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestConnectionsAppRegistration checks that the assembled server mounts the Connections part
// with the vault client: discovery lists it, and the list of GitHub accounts answers.
func TestConnectionsAppRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.ConnectionServiceName) {
		t.Fatalf("The assembled application did not advertise the Connection service: %v.", err)
	}
	client := lgtmv1connect.NewConnectionServiceClient(f.http, f.cfg.PublicURL)
	reply, err := client.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil || len(reply.Msg.GetAccounts()) != 0 {
		t.Fatalf("The list of GitHub accounts on a new server answered %v with %v.", reply, err)
	}
}
