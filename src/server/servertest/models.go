package servertest

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// KeepModelDefaults completes the owner's initial Models save using the current inventory.
// Call it after the fixture's Studio accounts and model descriptions are ready.
func (s *Server) KeepModelDefaults(t *testing.T, requestKey string) {
	t.Helper()
	settings := lgtmv1connect.NewSettingsServiceClient(s.HTTPClient, s.URL)
	scope := &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watch, err := settings.WatchModelDefaults(ctx, connect.NewRequest(&v1.WatchModelDefaultsRequest{Scope: scope}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() || len(watch.Msg().GetAll().GetViews()) != 1 {
		t.Fatalf("The initial Models view was not received: %v", watch.Err())
	}
	view := watch.Msg().GetAll().GetViews()[0]
	request := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: scope, BaseRevision: view.GetLocal().GetRevision(),
		PreviewSources: view.GetSources(), InitialFill: true})
	request.Header().Set("Lgtm-Request-Key", requestKey)
	if _, err := settings.SetModelDefaults(t.Context(), request); err != nil {
		t.Fatalf("The initial Models defaults could not be saved: %v", err)
	}
}
