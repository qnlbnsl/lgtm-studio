package modelpolicy

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"google.golang.org/protobuf/proto"
)

func TestEditsPreserveOverridesAndLegacySettings(t *testing.T) {
	s, db := fixture(t)
	v := view(t, s, serviceScope())
	lead := proto.CloneOf(v.SuggestedUpdates[0])
	key := &v1.ModelWorkKey{WorkKind: v1.ModelWorkKind_MODEL_WORK_KIND_PROJECT_LEAD, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_NONE, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE}
	save(t, s, "work", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{Key: key, Ladder: lead.Ladder}}})
	save(t, s, "group", serviceScope(), emptyLead())
	v = view(t, s, serviceScope())
	if len(v.Local.WorkOverrides) != 1 || len(v.Local.WorkOverrides[0].Ladder.Rungs) != 1 {
		t.Fatal("A group edit overwrote explicit work")
	}
	legacy := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
	r := connect.NewRequest(&v1.SetServiceSettingsRequest{BaseRevision: v.Sources.ServiceRevision, Settings: &v1.ServiceSettings{FirstRunDone: true}})
	r.Header().Set(store.RequestKeyHeader, "old-client")
	if _, e := legacy.SetServiceSettings(t.Context(), r); e != nil {
		t.Fatal(e)
	}
	if len(view(t, s, serviceScope()).Local.WorkOverrides) != 1 {
		t.Fatal("An old client cleared defaults")
	}
	r.Msg.BaseRevision++
	r.Msg.Settings.GitMessages = &v1.GitMessagesModel{Harness: "codex", ModelId: "unrelated"}
	r.Header().Set(store.RequestKeyHeader, "conflict")
	if _, e := legacy.SetServiceSettings(t.Context(), r); connect.CodeOf(e) != connect.CodeInvalidArgument {
		t.Fatalf("Independent Git-message writer survived migration: %v", e)
	}
	before := view(t, s, projectScope())
	r2 := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: projectScope(), BaseRevision: before.Local.Revision, PreviewSources: before.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead(), {Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{Key: key, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{RungId: "invalid"}}}}}}}})
	r2.Header().Set(store.RequestKeyHeader, "atomic")
	if _, e := s.SetModelDefaults(t.Context(), r2); connect.CodeOf(e) != connect.CodeInvalidArgument {
		t.Fatalf("Bad ladder: %v", e)
	}
	if len(view(t, s, projectScope()).Local.GroupSlots) != 0 {
		t.Fatal("Invalid batch partially saved")
	}
}
func TestPreviewEvidenceChangesAndFillRace(t *testing.T) {
	s, _ := fixture(t)
	v := view(t, s, serviceScope())
	inventory := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, e := inventory(ctx, q)
		inv.Revision = "new-snapshot"
		return inv, e
	}
	r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, InitialFill: true})
	r.Header().Set(store.RequestKeyHeader, "stale-inventory")
	if _, e := s.SetModelDefaults(t.Context(), r); connect.CodeOf(e) != connect.CodeFailedPrecondition {
		t.Fatalf("Changed inventory accepted: %v", e)
	}
	v = view(t, s, serviceScope())
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"fill-one", "fill-two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, InitialFill: true})
			r.Header().Set(store.RequestKeyHeader, key)
			_, e := s.SetModelDefaults(t.Context(), r)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success, aborted := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if connect.CodeOf(e) == connect.CodeAborted {
			aborted++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || aborted != 1 {
		t.Fatalf("Concurrent fills: %d successes, %d conflicts", success, aborted)
	}
	s.options.Inventory = inventory
}
func TestDependentWatchUpdatesAfterRepositoryEdit(t *testing.T) {
	s, db := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f, e := store.StartFollower(ctx, db, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	frames := make(chan *v1.ResolvedModelDefaults, 10)
	done := make(chan error, 1)
	go func() {
		done <- watch.Serve(ctx, db, f, s.Source(&v1.WatchModelDefaultsRequest{Scope: projectScope()}), func(ctx context.Context, m watch.Message[*v1.ResolvedModelDefaults]) error {
			var v *v1.ResolvedModelDefaults
			if m.Snapshot != nil {
				v = m.Snapshot.Records[0]
			} else if m.Saved != nil {
				v = *m.Saved
			}
			select {
			case frames <- v:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-frames:
	case <-ctx.Done():
		t.Fatal("No snapshot")
	}
	save(t, s, "repo", repoScope(), emptyLead())
	select {
	case v := <-frames:
		if v.Sources.RepositoryRevision != 1 || v.Local.Revision != 0 {
			t.Fatal("Dependent watch lost local or inherited revisions")
		}
	case <-ctx.Done():
		t.Fatal("Repository edit did not update the project watch")
	}
	cancel()
	<-done
}
func TestRepositoryPreviewRejectsUnrelatedProject(t *testing.T) {
	s, db := fixture(t)
	err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		_, e := s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: scopePB("repository", "other"), PreviewProjectId: proto.String("project")})
		return e
	})
	if err != invalid {
		t.Fatalf("Unrelated preview: %v", err)
	}
}

func TestCompatibilityWritesNewScopeAndPreservesReplay(t *testing.T) {
	s, _ := fixture(t)
	r := connect.NewRequest(&v1.SaveModelRowRequest{ProjectId: proto.String("project"), BaseRevision: 0, Row: &v1.ModelRow{Harness: "codex", Role: "builder", Complexity: "medium", Choices: []*v1.ModelChoice{{ModelId: "gpt-6.1-sol", EffortId: "high"}}}})
	r.Header().Set(store.RequestKeyHeader, "compat")
	if _, e := s.SaveModelRow(t.Context(), r); e != nil {
		t.Fatal(e)
	}
	v := view(t, s, projectScope())
	if len(v.Local.WorkOverrides) != 9 || v.Local.Revision != 1 {
		t.Fatal("Compatibility write did not expand into the new project scope")
	}
	if _, e := s.SaveModelRow(t.Context(), r); e != nil || view(t, s, projectScope()).Local.Revision != 1 {
		t.Fatalf("Compatibility replay performed another edit: %v", e)
	}
}
func TestChangedInheritedListAndProfileEvidence(t *testing.T) {
	for _, which := range []string{"inherited", "list", "profile"} {
		t.Run(which, func(t *testing.T) {
			s, _ := fixture(t)
			v := view(t, s, projectScope())
			r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: projectScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead()}})
			r.Header().Set(store.RequestKeyHeader, "stale")
			switch which {
			case "inherited":
				save(t, s, "parent", repoScope(), emptyLead())
			case "list":
				s.list.ListVersion = "next-list"
			case "profile":
				base := s.options.Inventory
				s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
					inv, e := base(ctx, q)
					inv.ProfileRevisions = []string{"approved-profile:2"}
					return inv, e
				}
			}
			if _, e := s.SetModelDefaults(t.Context(), r); connect.CodeOf(e) != connect.CodeFailedPrecondition {
				t.Fatalf("Changed %s evidence: %v", which, e)
			}
		})
	}
}
func TestDirectCallsRequireUserAuthority(t *testing.T) {
	s, _ := fixture(t)
	v := view(t, s, serviceScope())
	s.options.Authorize = nil
	r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead()}})
	r.Header().Set(store.RequestKeyHeader, "no-agent-write")
	if _, e := s.SetModelDefaults(t.Context(), r); connect.CodeOf(e) != connect.CodeUnauthenticated {
		t.Fatalf("An agent or client without a user session wrote policy: %v", e)
	}
}
