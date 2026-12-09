package app

import (
	"io"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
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

func TestRefusedPublicProjectStartKeepsFailureHistoryWithoutPartialWork(t *testing.T) {
	f := startProjectApp(t)
	machine, _, request := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_WORK)
	request.Goal = "Keep the refused launch history."
	request.ModelOverrides = &webv1.ScopedModelOverrides{GroupSlots: []*webv1.ModelGroupSlot{{Group: webv1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_LEADS, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_ANY, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: &webv1.ModelLadder{}}}}
	// The admitted machine stays online, but its last usable inventory has disappeared.
	storetest.Exec(t, f.obs, "DELETE FROM harness_choices WHERE machine_id=$1", machine.ID)
	beforeProjects := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM projects")
	beforeAgents := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM agents")
	beforeStarts := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM link_commands WHERE action='start_agent'")
	_, err := f.web.CreateProject(t.Context(), projectRequest(request, "refused-model-start"))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("public refusal: %v", err)
	}
	if storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM projects") != beforeProjects || storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM agents") != beforeAgents || storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM link_commands WHERE action='start_agent'") != beforeStarts {
		t.Fatal("refused start committed partial launch work")
	}
	if _, err = f.web.CreateProject(t.Context(), projectRequest(proto.CloneOf(request), "refused-model-start")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("refusal replay: %v", err)
	}
	if n := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM model_policy_resolutions"); n != 1 {
		t.Fatalf("retained %d failure resolutions", n)
	}
	if n := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM model_policy_attention_history"); n != 1 {
		t.Fatalf("retained %d fallback histories", n)
	}
	if n := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM model_default_scopes WHERE project_id IS NOT NULL"); n != 0 {
		t.Fatal("refused start committed its project defaults")
	}
}
