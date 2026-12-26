package app

import (
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"google.golang.org/protobuf/proto"
)

func TestModelsSettingsMountedAndAuthenticated(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestGovernedPublicStartUsesConfiguredNativeMode(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	machine, peer, request := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_WORK)
	request.Goal = "Start the governed native lead."
	request.Harness = ""
	inventory, err := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "claude", Version: proto.String("1.0.0"), Interactive: true}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.obs, "UPDATE machines SET harnesses=$2 WHERE id=$1", machine.ID, inventory)
	settings, err := proto.Marshal(&webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.obs, "UPDATE harness_settings SET settings=$1 WHERE id=1", settings)
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.obs, "INSERT INTO sign_ins(id,harness,name,position,has_token,revision,added_at,secret_changed_at) VALUES($1,'claude','Native fixture',0,true,1,transaction_timestamp(),transaction_timestamp())", id)
	choice, err := proto.Marshal(&webv1.HarnessChoice{Id: id, RunnerId: machine.ID, Harness: "claude", SignInId: &id, Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{AdapterVersion: "fixture", SignedIn: true, Modes: []*webv1.HarnessOption{{Id: "auto", Label: "Automatic review"}}, Models: []*webv1.HarnessModel{{Id: "claude-opus-5-5", CanonicalModel: proto.String("claude-opus-5-5"), Efforts: []*webv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}}, LaunchTiers: []webv1.ModelLaunchTier{webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.obs, "INSERT INTO harness_choices(id,machine_id,harness,present,describe_command_id,result) VALUES($1,$2,'claude',true,$1,$3)", id, machine.ID, choice)
	response, err := f.web.CreateProject(t.Context(), projectRequest(request, "governed-native-start"))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.ModelResolution.Placement.RunMode != "interactive" {
		t.Fatal("configured native mode was not resolved")
	}
	command := peer.receive(t).GetCommand()
	start := command.GetStartAgent()
	if start == nil || start.RunMode != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.LaunchPolicy.Placement.RunMode != "interactive" {
		t.Fatal("native placement did not reach the executable command")
	}
}

func TestReviewClaudeAdvertisedAliasesLaunch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, version, model string
		native, ok           bool
	}{
		{"ACP alias", "0.113.0", "opus", false, true},
		{"native alias", "0.113.0", "opus", true, true},
		{"exact identifier", "unknown", "claude-opus-5-5", false, true},
		{"unknown alias version", "unknown", "opus", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := startProjectApp(t)
			machine, peer, request := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_WORK)
			request.Goal = "Start the Claude-only lead without saved model defaults."
			request.Harness = ""
			inventory, err := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "claude", Version: proto.String("1.0.0"), Interactive: true}}})
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, "UPDATE machines SET harnesses=$2 WHERE id=$1", machine.ID, inventory)
			settings, err := proto.Marshal(&webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{Harness: "claude", RunMode: func() webv1.RunMode {
				if tc.native {
					return webv1.RunMode_RUN_MODE_INTERACTIVE
				}
				return webv1.RunMode_RUN_MODE_ACP
			}()}}})
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, "UPDATE harness_settings SET settings=$1 WHERE id=1", settings)
			id, err := store.NewID()
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, "INSERT INTO sign_ins(id,harness,name,position,has_token,revision,added_at,secret_changed_at) VALUES($1,'claude','Native fixture',0,true,1,transaction_timestamp(),transaction_timestamp())", id)
			choice, err := proto.Marshal(&webv1.HarnessChoice{Id: id, RunnerId: machine.ID, Harness: "claude", SignInId: &id, Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{AdapterVersion: tc.version, SignedIn: true, Modes: []*webv1.HarnessOption{{Id: "auto", Label: "Automatic review"}}, Models: []*webv1.HarnessModel{{Id: tc.model, Efforts: []*webv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}}, LaunchTiers: []webv1.ModelLaunchTier{webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}}})
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, "INSERT INTO harness_choices(id,machine_id,harness,present,describe_command_id,result) VALUES($1,$2,'claude',true,$1,$3)", id, machine.ID, choice)
			storetest.Exec(t, f.obs, "DELETE FROM harness_choices WHERE harness<>'claude'")
			if n := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM model_default_scopes"); n != 0 {
				t.Fatal("The fixture must have no saved model defaults.")
			}
			request.ModelOverrides = &webv1.ScopedModelOverrides{ContextPolicy: &webv1.ContextPolicy{Models: []*webv1.ModelContextOverride{{Harness: "claude", ModelId: "claude-opus-5-5", Tokens: 230000}}}}
			response, err := f.web.CreateProject(t.Context(), projectRequest(request, "claude-alias-start"))
			if !tc.ok {
				if connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("An unknown alias version was accepted: %v", err)
				}
				raw := storetest.Scalar[[]byte](t, f.obs, "SELECT resolution FROM model_policy_resolutions ORDER BY recorded_at DESC LIMIT 1")
				refused := &webv1.ModelResolution{}
				if err := proto.Unmarshal(raw, refused); err != nil {
					t.Fatal(err)
				}
				explained := false
				for _, rejection := range append(refused.Rejections, refused.UnavailableShippedSuggestions...) {
					if rejection.Code == webv1.ModelRejectionCode_MODEL_REJECTION_CODE_UNKNOWN_IDENTITY && strings.Contains(rejection.Detail, "adapter version") {
						explained = true
					}
				}
				if !explained {
					t.Fatalf("The refused alias has no clear identity reason: %v", refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.Msg.ModelResolution.Selection.CanonicalModel != "claude-opus-5-5" {
				t.Fatal("The alias lost its verified canonical identity.")
			}
			expectedMode := "acp"
			if tc.native {
				expectedMode = "interactive"
			}
			if response.Msg.ModelResolution.Placement.RunMode != expectedMode {
				t.Fatal("configured native mode was not resolved")
			}
			command := peer.receive(t).GetCommand()
			start := command.GetStartAgent()
			if start == nil || (start.RunMode == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE) != tc.native || start.LaunchPolicy.Placement.RunMode != expectedMode {
				t.Fatal("native placement did not reach the executable command")
			}
			raw := storetest.Scalar[[]byte](t, f.obs, "SELECT context_target FROM agent_start_setups WHERE agent_id=$1", start.AgentId)
			var target webv1.ContextTarget
			if err := proto.Unmarshal(raw, &target); err != nil || target.Tokens != 230000 || target.Source != "project" || !target.ModelOverride {
				t.Fatalf("context override missing at launch: %v %v", &target, err)
			}

		})
	}
}

func TestExplicitRegistryChatChecksNamedAccountOnTarget(t *testing.T) {
	t.Parallel()
	for _, kind := range []webv1.ProjectKind{webv1.ProjectKind_PROJECT_KIND_WORK, webv1.ProjectKind_PROJECT_KIND_REPOSITORY} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()
			f := startProjectApp(t)
			machine, peer, req := prepareAppLead(t, f, kind)
			id, err := store.NewID()
			if err != nil {
				t.Fatal(err)
			}
			level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
			req.Harness, req.SignInId, req.OwnerHarnessDefault, req.RunMode, req.PermissionLevel = "cursor", &id, true, webv1.RunMode_RUN_MODE_ACP.Enum(), &level
			req.Goal = "Use the selected account."
			desc, err := proto.Marshal(&webv1.HarnessDescription{SignedIn: true, AdapterVersion: "fixture", Modes: []*webv1.HarnessOption{{Id: "agent"}}, Levels: []webv1.PermissionLevel{level}})
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, `INSERT INTO sign_ins(id,harness,name,position,enabled,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at) VALUES ($1,'cursor','Selected',1,true,'cursor','subscription',true,true,2,now(),now())`, id)
			// The retry of the next century keeps the server from asking the machine for the list itself.
			storetest.Exec(t, f.obs, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description,retry_revision,retry_after) VALUES($1,'cursor',$2,'works',2,2,$3,2,'2099-01-01 00:00:00+00')`, id, machine.ID, desc)
			wide := proto.CloneOf(req)
			wide.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS.Enum()
			if _, err = f.web.CreateProject(t.Context(), projectRequest(wide, "unsupported-level")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("unsupported permission: %v", err)
			}
			// A list of an earlier secret chooses nothing. The start waits for the list of this one.
			storetest.Exec(t, f.obs, "UPDATE sign_in_machines SET description_revision=1 WHERE sign_in_id=$1", id)
			created, err := f.web.CreateProject(t.Context(), projectRequest(req, "explicit-choice"))
			if err != nil {
				t.Fatal(err)
			}
			if state := storetest.Scalar[string](t, f.obs, "SELECT q.state || ' ' || a.state || ' ' || coalesce(a.start_id,'no start') FROM workflow_queued_starts q JOIN agents a ON a.id=q.lead_agent_id WHERE a.id=$1", created.Msg.LeadAgentId); state != "waiting starting no start" {
				t.Fatalf("The start with a stale list: %s", state)
			}
			storetest.Exec(t, f.obs, "UPDATE sign_in_machines SET description_revision=2 WHERE sign_in_id=$1", id)
			frame := peer.receive(t)
			start := frame.GetCommand().GetStartAgent()
			if start.GetHarness() != "cursor" || start.GetSignInId() != id || start.GetOwnerAccountRevision() != 2 || start.LaunchPolicy != nil || start.ModelId != nil {
				t.Fatalf("queued frame %T, command %T, harness %q, named %t, revision %d, policy %t, model %q", frame.Kind, frame.GetCommand().GetAction(), start.GetHarness(), start.GetSignInId() == id, start.GetOwnerAccountRevision(), start.GetLaunchPolicy() != nil, start.GetModelId())
			}
		})
	}
}

func TestRepositoryAgentExplicitAdvertisedModel(t *testing.T) {
	t.Parallel()
	t.Run("governed", func(t *testing.T) {
		t.Parallel()
		testAdvertisedModel(t, false)
	})
	t.Run("new adapter and model", func(t *testing.T) {
		t.Parallel()
		testAdvertisedModel(t, true)
	})
}

func testAdvertisedModel(t *testing.T, dynamic bool) {
	f := startProjectApp(t)
	machine, peer, req := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_REPOSITORY)
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	req.Goal = "Read the repository."
	req.Harness, req.SignInId, req.RunMode = "claude", &id, webv1.RunMode_RUN_MODE_ACP.Enum()
	req.ModelId, req.EffortId = proto.String("opus"), proto.String("high")
	desc := &webv1.HarnessDescription{
		SignedIn: true, AdapterVersion: "0.113.0",
		Modes:  []*webv1.HarnessOption{{Id: "auto", Label: "Automatic review"}},
		Models: []*webv1.HarnessModel{{Id: "opus", Label: "Opus 5.5", Efforts: []*webv1.HarnessOption{{Id: "medium"}, {Id: "high"}}}},
	}
	if dynamic {
		desc.AdapterVersion = "future"
		desc.Models[0].Id = "provider/preview-v9"
		desc.Models[0].Label = "Human readable name"
		req.ModelId = proto.String(desc.Models[0].Id)
	}
	marshal := func(m proto.Message) []byte {
		t.Helper()
		b, err := proto.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	choice := &webv1.HarnessChoice{Id: id, RunnerId: machine.ID, Harness: "claude", SignInId: &id, Result: &webv1.HarnessChoice_Description{Description: desc}}
	storetest.Exec(t, f.obs, "INSERT INTO harness_choices(id,machine_id,harness,present,describe_command_id,result) VALUES($1,$2,'claude',true,$1,$3)", id, machine.ID, marshal(choice))
	storetest.Exec(t, f.obs, `INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at) VALUES ($1,'claude','Selected',1,'claude','subscription',true,true,1,now(),now())`, id)
	// The machine-wide picker cannot supply an alias missing from the selected account.
	unknown := proto.CloneOf(desc)
	unknown.AdapterVersion = "unverified"
	storetest.Exec(t, f.obs, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description) VALUES($1,'claude',$2,'works',1,1,$3)`, id, machine.ID, marshal(unknown))
	if _, err = f.web.CreateProject(t.Context(), projectRequest(req, "unknown-alias")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unverified adapter: %v", err)
	}
	storetest.Exec(t, f.obs, "UPDATE link_connections SET start_agent_policy_version=3 WHERE machine_id=$1", machine.ID)
	storetest.Exec(t, f.obs, "UPDATE sign_in_machines SET harness_description=$2 WHERE sign_in_id=$1", id, marshal(desc))
	renamed := proto.CloneOf(req)
	renamed.ModelId = proto.String(desc.Models[0].Label)
	if _, err = f.web.CreateProject(t.Context(), projectRequest(renamed, "display-name")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("display name accepted as identifier: %v", err)
	}
	unsupported := proto.CloneOf(req)
	unsupported.EffortId = proto.String("max")
	if _, err = f.web.CreateProject(t.Context(), projectRequest(unsupported, "unsupported-effort")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unadvertised effort: %v", err)
	}
	if _, err = f.web.CreateProject(t.Context(), projectRequest(req, "verified-alias")); err != nil {
		t.Fatal(err)
	}
	start := peer.receive(t).GetCommand().GetStartAgent()
	want := "claude-opus-5-5"
	if dynamic {
		want = req.GetModelId()
		if start.GetOwnerAccountRevision() != 1 || storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM model_default_scopes") != 0 {
			t.Fatal("manual option lost its revision or changed role defaults")
		}
	}
	if start.GetModelId() != want || start.GetEffortId() != "high" || start.GetSignInId() != id || (start.GetLaunchPolicy() == nil) != dynamic {
		t.Fatalf("worker received model %q effort %q, selected account %t, policy %t", start.GetModelId(), start.GetEffortId(), start.GetSignInId() == id, start.GetLaunchPolicy() != nil)
	}
}
