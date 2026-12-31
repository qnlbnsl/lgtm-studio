package modelpolicy

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func fixture(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	db := migrated.NewStore(t, "model_policy", projects.Migrations(), settings.Migrations(), Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote,remote_omitted) VALUES('repo','Repo','main',NULL,true),('other','Other','main',NULL,true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES('project','repo','folder','machine','lead','Project','Goal')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{ProcessBinding: func(context.Context, Querier, string, string, *v1.ModelResolution) error { return nil }, Store: db, ServiceID: "service", Authorize: func(context.Context, Querier, *v1.ModelDefaultsScope, bool) (string, error) { return "owner", nil }, Inventory: func(context.Context, Querier) (Inventory, error) {
		return Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: "machine", SignInID: "local", CredentialRevision: 1, Harness: "codex", RunMode: "acp", InventoryRevision: "snapshot", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}})
	return s, db
}
func serviceScope() *v1.ModelDefaultsScope {
	return &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
}
func projectScope() *v1.ModelDefaultsScope {
	return &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_ProjectId{ProjectId: "project"}}
}
func repoScope() *v1.ModelDefaultsScope {
	return &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_RepositoryId{RepositoryId: "repo"}}
}
func view(t *testing.T, s *Service, scope *v1.ModelDefaultsScope) *v1.ResolvedModelDefaults {
	t.Helper()
	var got *v1.ResolvedModelDefaults
	err := s.options.Store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		got, err = s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: scope})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func save(t *testing.T, s *Service, key string, scope *v1.ModelDefaultsScope, edits ...*v1.ModelDefaultsEdit) *v1.ResolvedModelDefaults {
	t.Helper()
	v := view(t, s, scope)
	r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: scope, BaseRevision: v.Local.Revision, PreviewSources: v.Sources, Edits: edits})
	r.Header().Set(store.RequestKeyHeader, key)
	got, err := s.SetModelDefaults(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return got.Msg.View
}
func emptyLead() *v1.ModelDefaultsEdit {
	return &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_LEADS, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_ANY, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: &v1.ModelLadder{}}}}
}
func TestInitialFillAndScopeIsolation(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	before := view(t, s, serviceScope())
	if len(before.SuggestedUpdates) != 35 || len(before.SignedInHarnesses) != 1 {
		t.Fatalf("Missing inventory-backed suggestions: %v", before)
	}
	r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: before.Local.Revision, PreviewSources: before.Sources, InitialFill: true})
	r.Header().Set(store.RequestKeyHeader, "fill")
	filled, err := s.SetModelDefaults(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(filled.Msg.View.Local.GroupSlots) != 35 || filled.Msg.View.Local.GroupSlots[0].Ladder.SignInSnapshotId != "snapshot" {
		t.Fatal("Initial fill lost its slots or provenance")
	}
	save(t, s, "repo", repoScope(), emptyLead())
	save(t, s, "project", projectScope(), emptyLead())
	var result *v1.ModelResolution
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var e error
		result, e = s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, ProjectID: "project", RunMode: "acp"}})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ScopeFallbacks) != 2 || result.WinningSource.Scope.GetServiceId() != "service" || result.Selection.Harness != "codex" {
		t.Fatalf("Wrong fallback: %v", result)
	}
	save(t, s, "reset", projectScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_ResetAll{ResetAll: true}})
	if len(view(t, s, repoScope()).Local.GroupSlots) != 1 {
		t.Fatal("Project reset changed repository policy")
	}
}
func TestRevisionReplayAndAuthority(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	v := view(t, s, repoScope())
	r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: repoScope(), BaseRevision: 0, PreviewSources: v.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead()}})
	r.Header().Set(store.RequestKeyHeader, "edit")
	first, err := s.SetModelDefaults(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SetModelDefaults(t.Context(), r)
	if err != nil || !proto.Equal(first.Msg, again.Msg) {
		t.Fatalf("Replay changed: %v", err)
	}
	r.Header().Set(store.RequestKeyHeader, "stale")
	if _, err = s.SetModelDefaults(t.Context(), r); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("Stale write: %v", err)
	}
	s.options.Authorize = func(context.Context, Querier, *v1.ModelDefaultsScope, bool) (string, error) { return "", denied }
	if _, err = s.SetModelDefaults(t.Context(), r); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Unauthorized replay/write: %v", err)
	}
}

func TestPickerAliasBoundToPlacement(t *testing.T) {
	t.Parallel()
	placement := func(machine, account, model string) md.Placement {
		return md.Placement{MachineID: machine, SignInID: account, Harness: "agent", EligibleMachine: true, SignedIn: true, Authorized: true,
			Models: []md.AdvertisedModel{{AdvertisedAlias: "latest", ModelID: model}}}
	}
	inventory := []md.Placement{placement("one", "a", "first"), placement("two", "a", "second"), placement("two", "b", "third")}
	for _, tc := range []struct{ machine, account, id, want string }{
		{"one", "", "latest", "first"},
		{"two", "a", "latest", "second"},
		{"two", "b", "latest", "third"},
		{"two", "", "latest", ""},
		{"one", "b", "latest", "latest"},
		{"two", "b", "third", "third"},
	} {
		if got := pickerModelID(inventory, tc.machine, tc.account, "agent", tc.id); got != tc.want {
			t.Errorf("machine %q account %q ID %q: got %q, want %q", tc.machine, tc.account, tc.id, got, tc.want)
		}
	}
}

func TestAdvertisedNamesFollowMachineAndAccount(t *testing.T) {
	t.Parallel()
	placement := func(machine, account, label string) md.Placement {
		return md.Placement{MachineID: machine, SignInID: account, Harness: "agent", Authorized: true, SignedIn: true,
			Models: []md.AdvertisedModel{{ModelID: "series-v1", AdvertisedAlias: "series", Label: label}}}
	}
	req := md.Request{Inventory: []md.Placement{placement("one", "a", "First"), placement("two", "b", "Next")}}
	if len(advertisedNames(req)) != 0 {
		t.Fatal("different machine labels leaked into the shared view")
	}
	req.TargetMachine = "two"
	labels := advertisedNames(req)
	if len(labels) != 1 || labels[0].Label != "Next" || labels[0].ModelId != "series-v1" {
		t.Fatalf("labels %v", labels)
	}
	req.TargetSignIn = "a"
	if len(advertisedNames(req)) != 0 {
		t.Fatal("wrong account label")
	}
}

func TestTeamModelApproval(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	base := s.options.Inventory
	const id = "provider/next"
	var provider string
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, e := base(ctx, q)
		inv.Placements[0].Models = append(inv.Placements[0].Models, md.AdvertisedModel{ModelID: id, Canonical: id, Provider: provider, AdapterVersion: "future", Label: "A new model", Efforts: []string{"high"}, Tiers: []string{"standard"}})
		return inv, e
	}
	update := func(key string, v *v1.ResolvedModelDefaults, p *v1.TeamModelProfile) error {
		r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: v.Scope, BaseRevision: v.Local.Revision, PreviewSources: v.Sources, TeamModel: p})
		r.Header().Set(store.RequestKeyHeader, key)
		_, err := s.SetModelDefaults(t.Context(), r)
		return err
	}
	before := view(t, s, serviceScope())
	if len(before.TeamModels) != 1 || before.TeamModels[0].ModelId != id {
		t.Fatal("discovery failed")
	}
	p := proto.CloneOf(before.TeamModels[0])
	p.Vendor = "example"
	p.Capabilities = []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_TESTS}
	p.ImageInput = true
	if err := update("images-without-review", before, p); err == nil {
		t.Fatal("a writer was approved for screenshot reviews")
	}
	p.Capabilities = append(p.Capabilities, v1.ModelCapability_MODEL_CAPABILITY_REVIEWS)
	bogus := proto.CloneOf(p)
	bogus.ModelId = "invented"
	if err := update("bogus", before, bogus); err == nil {
		t.Fatal("unreported model was approved")
	}
	if err := update("wrong-scope", view(t, s, repoScope()), p); err == nil {
		t.Fatal("repository acquired global authority")
	}
	if err := update("approve", before, p); err != nil {
		t.Fatal(err)
	}
	if err := update("stale", before, p); err == nil {
		t.Fatal("stale update accepted")
	}
	s = New(s.options)
	if err := s.LoadTeamModels(t.Context()); err != nil {
		t.Fatal(err)
	}
	after := view(t, s, serviceScope())
	var allowed, denied bool
	var approved *v1.ModelSelection
	var key *v1.ModelWorkKey
	for _, preview := range after.Previews {
		for _, option := range preview.EditorChoices {
			if option.Selection.ModelId != id {
				continue
			}
			switch workKey(preview.Key).Kind {
			case md.TestWriter:
				allowed = allowed || option.Allowed
				if option.Allowed {
					approved = option.Selection
					key = preview.Key
				}
			case md.Builder:
				if option.Allowed {
					t.Fatal("granted unapproved writes")
				}
				denied = true
			}
		}
	}
	if !allowed || !denied || len(after.TeamModels) != 1 {
		t.Fatal("permissions did not survive restart")
	}
	imageApproved := false
	for _, h := range s.catalog().HarnessModels {
		if h.ModelID == id && h.Harness == p.Harness {
			imageApproved = h.ImageInput
		}
	}
	if !after.TeamModels[0].ImageInput || !imageApproved {
		t.Fatal("the owner's screenshot review approval did not survive restart")
	}
	save(t, s, "assign", projectScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{
		Key: key, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{RungId: "owner-selection", Selection: approved}}},
	}}})
	var resolution *v1.ModelResolution
	err := s.options.Store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var e error
		resolution, e = s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{Key: workKey(key), ProjectID: "project", RunMode: "acp", BuilderModel: "gpt-6.1-sol"}})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	launch, err := s.LaunchPolicy(resolution)
	if err != nil || launch.GetApprovedModel().GetModel().GetModelId() != id || launch.GetApprovedModel().GetProfileRevision() == 0 {
		t.Fatalf("assignment lost approved model: %v %v", err, resolution)
	}
	provider = "different"
	drift := view(t, s, serviceScope())
	if drift.TeamModels[0].Available {
		t.Fatal("a different provider inherited this approval")
	}
	for _, preview := range drift.Previews {
		for _, option := range preview.EditorChoices {
			if option.Selection.ModelId == id && option.Allowed {
				t.Fatal("a different provider can receive this assignment")
			}
		}
	}
	provider = ""
	q := proto.CloneOf(after.TeamModels[0])
	q.Capabilities = nil
	if err := update("revoke", after, q); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.catalog().AdvertisedIdentity("codex", "future", id); ok {
		t.Fatal("revoked profile still enabled")
	}
	if _, err := s.LaunchPolicy(resolution); err == nil {
		t.Fatal("a revoked model authorized a queued launch")
	}
	if _, ok := s.catalog().AdvertisedIdentity("codex", "", "gpt-6.1-sol"); !ok {
		t.Fatal("lost a shipped model")
	}
	s = New(s.options)
	if err := s.LoadTeamModels(t.Context()); err != nil {
		t.Fatal(err)
	}
	view(t, s, projectScope())
	if _, err := s.LaunchPolicy(resolution); err == nil {
		t.Fatal("restarting restored a revoked permission")
	}
}
