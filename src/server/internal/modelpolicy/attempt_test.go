package modelpolicy

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestDefinitiveRefusalRetriesButUncertainAttemptMustReconcile(t *testing.T) {
	s, db := fixture(t)
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, e := load(ctx, q)
		i.Placements = append(i.Placements, md.Placement{MachineID: "machine", SignInID: "studio-claude", CredentialRevision: 1, Harness: "claude", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-sonnet-5-5", Canonical: "claude-sonnet-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}})
		return i, e
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, e := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "first"})
		if e != nil {
			return e
		}
		if e = s.DispatchAttempt(ctx, tx, r.Id); e != nil {
			return e
		}
		if _, e = s.RetryAttempt(ctx, tx, r.Id); e == nil {
			t.Fatal("uncertain attempt advanced")
		}
		if e = s.RefuseAttempt(ctx, tx, r.Id, "quota_exhausted"); e != nil {
			return e
		}
		next, e := s.RetryAttempt(ctx, tx, r.Id)
		if e != nil {
			return e
		}
		if next.Selection == nil || next.Selection.CanonicalModel == r.Selection.CanonicalModel || next.Id == r.Id || next.AttemptId == r.AttemptId {
			t.Fatalf("retry changed or duplicated the old attempt: %v", next)
		}
		replay, e := s.RetryAttempt(ctx, tx, r.Id)
		if e != nil {
			return e
		}
		if replay.Id != next.Id {
			t.Fatal("refusal replay created another attempt")
		}
		if e = s.DispatchAttempt(ctx, tx, next.Id); e != nil {
			return e
		}
		if e = s.RefuseAttempt(ctx, tx, next.Id, "account_blocked"); e != nil {
			return e
		}
		exhausted, e := s.RetryAttempt(ctx, tx, next.Id)
		if e != nil {
			return e
		}
		if exhausted.Selection != nil {
			t.Fatal("reused exhausted binding")
		}
		var n int
		if e = tx.QueryRow(ctx, `SELECT count(*) FROM model_policy_resolutions WHERE launch_id='launch'`).Scan(&n); e != nil {
			return e
		}
		if n != 3 {
			t.Fatalf("%d attempts, want three", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUncertainAttemptSurvivesServiceRestartAndNumberedCleanupReconciles(t *testing.T) {
	s, db := fixture(t)
	var resolution string
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "uncertain", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		resolution = r.Id
		return s.DispatchAttempt(ctx, tx, r.Id)
	}); err != nil {
		t.Fatal(err)
	}
	restarted := New(s.options)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := restarted.RetryAttempt(ctx, tx, resolution); err == nil {
			t.Fatal("restart forgot the unresolved attempt")
		}
		_, err := restarted.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "uncertain", AttemptID: "bypass", AssignmentID: "another"})
		if err == nil {
			t.Fatal("another resolution bypassed uncertainty")
		}
		return restarted.EndAttempt(ctx, tx, resolution)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var state string
		err := tx.QueryRow(ctx, `SELECT state FROM model_policy_attempts WHERE resolution_id=$1`, resolution).Scan(&state)
		if state != "ended" {
			t.Fatalf("cleanup left state %s", state)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
