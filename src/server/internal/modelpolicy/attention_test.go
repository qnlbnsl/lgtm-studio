package modelpolicy

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func resolve(t *testing.T, s *Service, launch, attempt string) *v1.ModelResolution {
	t.Helper()
	var out *v1.ModelResolution
	err := s.options.Store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		out, err = s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: launch, AttemptID: attempt, Request: md.Request{Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, ProjectID: "project", RunMode: "acp"}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func summary(t *testing.T, s *Service, id string) AttentionSummary {
	t.Helper()
	var out AttentionSummary
	err := s.options.Store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var e error
		out, e = s.Attention(ctx, tx, id)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestAttentionCoalescingAttemptsConfirmationAndRemoval(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	save(t, s, "empty", projectScope(), emptyLead())
	first := resolve(t, s, "one", "first")
	id := first.ScopeFallbacks[0].AttentionItemId
	again := resolve(t, s, "one", "first")
	if again.Id != first.Id {
		t.Fatal("Replay made another resolution")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, e := s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: fmt.Sprint("parallel-", i), AttemptID: "attempt", Request: md.Request{Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, ProjectID: "project", RunMode: "acp"}})
				return e
			})
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if got := summary(t, s, id); got.LaunchCount != 101 || got.State != "open" {
		t.Fatalf("Wrong coalescing: %+v", got)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return s.RefuseAttempt(ctx, tx, first.Id, "quota_exhausted")
	}); err != nil {
		t.Fatal(err)
	}
	retry := resolve(t, s, "one", "second")
	confirmed := resolve(t, s, "parallel-0", "attempt")
	if retry.Id == first.Id || summary(t, s, id).LaunchCount != 101 {
		t.Fatal("Attempt retry lost history or counted another launch")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return s.ConfirmAttempt(ctx, tx, confirmed.Id, confirmed.AttemptId)
	}); err != nil {
		t.Fatal(err)
	}
	err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		history, e := s.History(ctx, tx, id, 0, 100)
		if e != nil {
			return e
		}
		if len(history) != 100 {
			t.Fatalf("History page has %d entries", len(history))
		}
		older, e := s.History(ctx, tx, id, history[len(history)-1].Sequence, 100)
		if e != nil {
			return e
		}
		if len(older) != 2 {
			t.Fatalf("Lost older history: %d", len(older))
		}
		for _, h := range append(history, older...) {
			if h.Fallback.GetReplacement().GetLaunchConfirmed() != (h.ResolutionID == confirmed.Id) {
				t.Fatal("Confirmation changed another attempt")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	save(t, s, "remove", projectScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_ResetAll{ResetAll: true}})
	if summary(t, s, id).State != "removed" {
		t.Fatal("Removing an override claimed recovery")
	}
}
func TestAttentionRecoveryAndReopening(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	// A saved eligible choice becomes unavailable after the edit.
	v := view(t, s, serviceScope())
	g := v.SuggestedUpdates[0]
	save(t, s, "lead", projectScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: g}})
	inventory := s.options.Inventory
	unavailable := false
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, e := inventory(ctx, q)
		if unavailable {
			inv.Placements[0].QuotaExhausted = true
		}
		return inv, e
	}
	unavailable = true
	r := resolve(t, s, "failure", "attempt")
	id := r.ScopeFallbacks[0].AttentionItemId
	var recovered bool
	recover := func() {
		t.Helper()
		if e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var e error
			recovered, e = s.Recover(ctx, tx, id)
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
	recover()
	if recovered {
		t.Fatal("Quota exhaustion recovered")
	}
	unavailable = false
	recover()
	if !recovered || summary(t, s, id).State != "recovered" {
		t.Fatal("Fresh eligibility did not recover")
	}
	unavailable = true
	r = resolve(t, s, "new-failure", "attempt")
	if r.ScopeFallbacks[0].AttentionItemId != id || summary(t, s, id).Occurrence != 2 {
		t.Fatal("Recovery lost the coalescing identity or occurrence")
	}
	save(t, s, "replacement", projectScope(), emptyLead())
	if summary(t, s, id).State != "superseded" {
		t.Fatal("Replacing an override claimed recovery")
	}
}

func TestAttentionRecoveryRequiresEveryAffectedMachine(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	base := s.options.Inventory
	enabled := map[string]bool{"machine-a": true, "machine-b": true}
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, e := base(ctx, q)
		p := inv.Placements[0]
		inv.Placements = nil
		for _, m := range []string{"machine-a", "machine-b"} {
			v := p
			v.MachineID = m
			v.QuotaExhausted = !enabled[m]
			inv.Placements = append(inv.Placements, v)
		}
		return inv, e
	}
	g := view(t, s, serviceScope()).SuggestedUpdates[0]
	save(t, s, "saved-group", projectScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: g}})
	enabled["machine-a"] = false
	enabled["machine-b"] = false
	var id string
	for _, m := range []string{"machine-a", "machine-b"} {
		e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			r, e := s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: m, AttemptID: "attempt", Request: md.Request{ProjectID: "project", TargetMachine: m, RunMode: "acp", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}}})
			if e == nil {
				id = r.ScopeFallbacks[0].AttentionItemId
			}
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	enabled["machine-a"] = true
	for _, want := range []bool{false, true} {
		var recovered bool
		e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var e error
			recovered, e = s.Recover(ctx, tx, id)
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
		if recovered != want {
			t.Fatalf("Recovery covered only some contexts: %v", recovered)
		}
		enabled["machine-b"] = true
	}
}
func TestSmallJobFallbacksShareRepositoryItemAcrossProjects(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES('second','repo','folder','machine','second-lead','Second','Goal')`)
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	save(t, s, "small-jobs", repoScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_SMALL_JOBS, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_NONE, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: &v1.ModelLadder{}}}})
	var id string
	for i := 0; i < 100; i++ {
		e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			project := "project"
			if i%2 == 1 {
				project = "second"
			}
			r, e := s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: fmt.Sprint("git-", i), AttemptID: "attempt", Request: md.Request{ProjectID: project, RunMode: "acp", Key: md.Key{Kind: md.GitMessages, Area: md.None, Complexity: md.ComplexityNone}}})
			if e == nil {
				if r.Selection != nil {
					t.Fatal("A non-message model became a message writer")
				}
				if id != "" && r.ScopeFallbacks[0].AttentionItemId != id {
					t.Fatal("Projects split the repository item")
				}
				id = r.ScopeFallbacks[0].AttentionItemId
			}
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	if got := summary(t, s, id); got.LaunchCount != 100 || got.Latest.Replacement != nil {
		t.Fatalf("Refusals lost their launch history: %+v", got)
	}
}
func TestResolutionAndAttentionRollbackTogether(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	save(t, s, "empty", projectScope(), emptyLead())
	e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, e := s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: "rolled-back", AttemptID: "attempt", Request: md.Request{ProjectID: "project", RunMode: "acp", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}}})
		if e != nil {
			return e
		}
		return invalid
	})
	if e != invalid {
		t.Fatal(e)
	}
	e = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var resolutions, items int
		e := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM model_policy_resolutions),(SELECT count(*) FROM model_policy_attention)`).Scan(&resolutions, &items)
		if resolutions != 0 || items != 0 {
			t.Fatal("A failed command transaction left resolution or attention state")
		}
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestFallbackResolutionRacesBothSkippedAndReplacementEdits(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	lead := proto.CloneOf(view(t, s, serviceScope()).SuggestedUpdates[0])
	save(t, s, "service", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: lead}})
	save(t, s, "project", projectScope(), emptyLead())
	save(t, s, "repository", repoScope(), emptyLead())
	start := make(chan struct{})
	errs := make(chan error, 3)
	results := make(chan *v1.ModelResolution, 20)
	go func() {
		<-start
		for i := 0; i < 20; i++ {
			err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				r, err := s.ResolveInTx(ctx, tx, ResolveRequest{LaunchID: fmt.Sprintf("racing-%d", i), AttemptID: "first", Request: md.Request{ProjectID: "project", RunMode: "acp", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}}})
				if err == nil {
					results <- r
				}
				return err
			})
			if err != nil {
				errs <- err
				return
			}
		}
		errs <- nil
	}()
	for _, target := range []*v1.ModelDefaultsScope{projectScope(), serviceScope()} {
		go func() {
			<-start
			for i := 0; i < 10; {
				var current *v1.ResolvedModelDefaults
				err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					var err error
					current, err = s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: target})
					return err
				})
				if err != nil {
					errs <- err
					return
				}
				edit := emptyLead()
				if target.GetServiceId() != "" {
					edit = &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: proto.CloneOf(lead)}}
				}
				r := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: target, BaseRevision: current.Local.Revision, PreviewSources: current.Sources, Edits: []*v1.ModelDefaultsEdit{edit}})
				r.Header().Set(store.RequestKeyHeader, fmt.Sprintf("racing-edit-%s-%d", target.GetServiceId(), i))
				_, err = s.SetModelDefaults(t.Context(), r)
				if connect.CodeOf(err) == connect.CodeFailedPrecondition || connect.CodeOf(err) == connect.CodeAborted {
					continue
				}
				if err != nil {
					errs <- err
					return
				}
				i++
			}
			errs <- nil
		}()
	}
	close(start)
	for i := 0; i < 3; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	close(results)
	for r := range results {
		if len(r.ScopeFallbacks) != 2 || r.WinningSource.ScopeRevision != r.Sources.ServiceRevision {
			t.Fatalf("Resolution mixed scope revisions: %v", r)
		}
		for _, f := range r.ScopeFallbacks {
			want := r.Sources.RepositoryRevision
			if f.Source.Scope.GetProjectId() != "" {
				want = r.Sources.ProjectRevision
			}
			if f.Source.ScopeRevision != want || f.Replacement.Source.ScopeRevision != r.Sources.ServiceRevision {
				t.Fatalf("Fallback mixed skipped and replacement revisions: %v", f)
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var data []byte
				if err := tx.QueryRow(ctx, `SELECT fallback FROM model_policy_attention_history WHERE id=$1`, f.HistoryEntryId).Scan(&data); err != nil {
					return err
				}
				stored := &v1.ModelScopeFallback{}
				if err := proto.Unmarshal(data, stored); err != nil {
					return err
				}
				if !proto.Equal(stored, f) {
					t.Fatal("Attention history changed the resolved revisions")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
}
