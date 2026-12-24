package modelpolicy

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

// The ordinary fixture offers hosted work first. A queued task must keep its
// local boundary when a new worker or a different machine takes it.
func TestOpenCodeReassignmentAndRetry(t *testing.T) {
	s, db := fixture(t)
	load := s.options.Inventory
	const id = "local-0011223344556677/qwen"
	available := true
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, err := load(ctx, q)
		if available {
			for _, machine := range []string{"machine", "second"} {
				p := inv.Placements[0]
				p.MachineID, p.SignInID, p.Harness = machine, "local:"+machine+":opencode", "opencode"
				p.Models = []md.AdvertisedModel{{ModelID: id, Canonical: id, Provider: "local", AdapterVersion: "1.19.6", Label: "qwen", FixedSemantics: "low", Efforts: []string{"fixed"}, Tiers: []string{"standard"}}}
				inv.Placements = append(inv.Placements, p)
			}
		}
		return inv, err
	}
	before := view(t, s, serviceScope())
	p := before.TeamModels[0]
	p.Capabilities = []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: before.Scope, BaseRevision: before.Local.Revision, PreviewSources: before.Sources, TeamModel: p})
	req.Header().Set(store.RequestKeyHeader, "approve")
	if _, err := s.SetModelDefaults(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text); INSERT INTO tasks VALUES('work','project')`); err != nil {
			return err
		}
		r := ResolveRequest{TaskID: "work", LaunchID: "launch", AssignmentID: "first", Request: md.Request{Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, ProjectID: "project", RunMode: "acp", TargetMachine: "machine"}}
		r.Request.ExactChoice = &md.Rung{ID: "choice", Harness: "opencode", ModelID: id, Canonical: p.CanonicalModel, Effort: "fixed", Tier: "standard"}
		r.Request.GrantID = "choice"
		original, e := s.ResolveInTx(ctx, tx, r)
		if e != nil {
			return e
		}
		if !original.LocalOnly {
			t.Fatalf("missing local-only assignment: %v", original.Rejections)
		}
		if e = s.BindAssignment(ctx, tx, "worker", "start", original); e != nil {
			return e
		}
		r.Request.ExactChoice = nil
		r.Request.GrantID = ""
		r.Request.TargetMachine = "second"
		r.LaunchID, r.AssignmentID = "move", "replacement"
		next, e := s.ResolveInTx(ctx, tx, r)
		if e != nil {
			return e
		}
		if !next.LocalOnly || next.Selection.ModelId != id || next.Placement.MachineId != "second" {
			t.Fatal("different assignment after takeover")
		}
		if e = s.BindAssignment(ctx, tx, "replacement", "start2", next); e != nil {
			return e
		}
		if e = s.RefuseAttempt(ctx, tx, next.Id, "quota_exhausted"); e != nil {
			return e
		}
		if _, e = s.RetryAttempt(ctx, tx, next.Id); !errors.Is(e, ErrLocalOnly) {
			t.Fatalf("unexpected retry: %v", e)
		}
		available = false
		r.Request.TargetMachine = "machine"
		r.LaunchID, r.AssignmentID = "again", "again"
		if _, e = s.ResolveInTx(ctx, tx, r); !errors.Is(e, ErrLocalOnly) {
			t.Fatalf("missing local refusal: %v", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
