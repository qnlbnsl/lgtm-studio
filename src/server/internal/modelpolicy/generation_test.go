package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestGenerationRequiresIndependentCapabilityAndMatchingObservation(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, err := load(ctx, q)
		i.Placements[0].Models = append(i.Placements[0].Models, md.AdvertisedModel{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}})
		return i, err
	}

	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer);INSERT INTO link_connections VALUES('machine',1,0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	prepare := func() error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, _, err := s.PrepareGeneration(ctx, tx, "project", "", "machine", "/fixture", "Write the message.")
			return err
		})
	}
	if prepare() == nil {
		t.Fatal("start-only runner accepted generation policy")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE link_connections SET generate_text_policy_version=2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		call, r, err := s.PrepareGeneration(ctx, tx, "project", "", "machine", "/fixture", "Write the message.")
		if err != nil {
			return err
		}
		holds := func(what, machine, signIn string, want bool) {
			t.Helper()
			if got, err := s.GenerationHolds(ctx, tx, machine, signIn); err != nil || got != want {
				t.Errorf("%s: the machine may fetch the sign-in: %t (%v), want %t", what, got, err, want)
			}
		}
		account := call.GetGenerateText().GetSignInId()
		if account == "" {
			t.Fatal("the generation names no Studio account")
		}
		holds("before dispatch", "machine", account, false)
		if err = s.ValidateGeneration(ctx, tx, "machine", call); err != nil {
			return err
		}
		holds("after dispatch", "machine", account, true)
		holds("another machine", "other", account, false)
		holds("another account", "machine", "other", false)
		if _, err = tx.Exec(ctx, "UPDATE model_policy_attempts SET updated_at=clock_timestamp()-interval '91 seconds'"); err != nil {
			return err
		}
		holds("after the time limit", "machine", account, false)
		if _, err = tx.Exec(ctx, "UPDATE model_policy_attempts SET updated_at=clock_timestamp()"); err != nil {
			return err
		}
		changed := proto.CloneOf(call)
		changed.GetGenerateText().ModelId = "gpt-6.1-sol"
		if s.ValidateGeneration(ctx, tx, "machine", changed) == nil {
			t.Error("changed generator passed stored policy")
		}
		ok, err := s.ObserveGeneration(ctx, tx, call.CallId, nil)
		if err != nil {
			return err
		}
		if ok {
			t.Error("unknown generator observation returned text")
		}
		holds("after a blocked reply", "machine", account, false)
		ok, err = s.ObserveGeneration(ctx, tx, call.CallId, &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)})
		if err != nil {
			return err
		}
		if ok {
			t.Error("later matching generation cleared its sticky discrepancy")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGenerationUncertainReplayUsesNonexecutingReconciliation(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, e := load(ctx, q)
		i.Placements[0].Models = append(i.Placements[0].Models, md.AdvertisedModel{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}})
		return i, e
	}

	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, e := tx.Exec(ctx, `CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer);INSERT INTO link_connections VALUES('machine',1,2)`); e != nil {
			return e
		}
		call, r, e := s.PrepareGeneration(ctx, tx, "project", "", "machine", "/fixture", "Write the message.")
		if e != nil {
			return e
		}
		if e = s.ValidateGeneration(ctx, tx, "machine", call); e != nil {
			return e
		}
		query, again, e := s.PrepareGeneration(ctx, tx, "project", "", "machine", "/fixture", "Write the message.")
		if e != nil {
			return e
		}
		if query.GetGenerationOutcome().GetOriginalCallId() != call.CallId || again.Id != r.Id {
			t.Fatalf("uncertain generation was executed again: %v", query)
		}
		if e = s.ValidateGeneration(ctx, tx, "machine", query); e != nil {
			return e
		}
		changed := proto.CloneOf(query)
		changed.GetGenerationOutcome().OriginalRequest.Prompt = "Another prompt"
		if s.ValidateGeneration(ctx, tx, "machine", changed) == nil {
			t.Fatal("reconciliation accepted another request")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
