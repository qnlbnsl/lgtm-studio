package app

import (
	"io"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestModelsSettingsMountedAndAuthenticated(t *testing.T) {
	cfg, _ := appConfig(t)
	started(t, launchApp(t, cfg, testBudgets(), io.Discard))
	client := appClient(t)
	rpc := lgtmv1connect.NewSettingsServiceClient(client, cfg.PublicURL)
	scope := &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
	r := connect.NewRequest(&webv1.SetModelDefaultsRequest{Scope: scope})
	r.Header().Set(store.RequestKeyHeader, "anonymous")
	if _, e := rpc.SetModelDefaults(t.Context(), r); connect.CodeOf(e) != connect.CodeUnauthenticated {
		t.Fatalf("An unsigned-in model write returned %v", e)
	}
	signIn(t, client, cfg)
	stream, e := rpc.WatchModelDefaults(t.Context(), connect.NewRequest(&webv1.WatchModelDefaultsRequest{Scope: scope}))
	if e != nil {
		t.Fatal(e)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatal(stream.Err())
	}
	views := stream.Msg().GetAll().GetViews()
	if len(views) != 1 || len(views[0].SuggestedUpdates) != 35 || len(views[0].SignedInHarnesses) != 0 {
		t.Fatal("The first-run projection is not available through Settings")
	}
	before := views[0]
	r = connect.NewRequest(&webv1.SetModelDefaultsRequest{Scope: scope, BaseRevision: before.Local.Revision, PreviewSources: before.Sources, InitialFill: true})
	r.Header().Set(store.RequestKeyHeader, "first-model-fill")
	saved, e := rpc.SetModelDefaults(t.Context(), r)
	if e != nil {
		t.Fatal(e)
	}
	if len(saved.Msg.View.Local.GroupSlots) != 35 {
		t.Fatal("The first run did not save its fill")
	}
	replay := connect.NewRequest(proto.CloneOf(r.Msg))
	replay.Header().Set(store.RequestKeyHeader, "first-model-fill")
	again, e := rpc.SetModelDefaults(t.Context(), replay)
	if e != nil || again.Msg.View.Local.Revision != saved.Msg.View.Local.Revision {
		t.Fatalf("HTTP replay changed the saved policy: %v", e)
	}
}
