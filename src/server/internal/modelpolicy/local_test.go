package modelpolicy

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

// The owner prefers OpenCode for builders. The other machine has only
// Codex, which is also eligible after a quota refusal on the first machine.
func TestOpenCodeReassignmentAndRetry(t *testing.T) {
	s, db := fixture(t)
	load := s.options.Inventory
	const id = "local-0011223344556677/qwen"

	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, err := load(ctx, q)
		second := inv.Placements[0]
		second.MachineID = "second"
		inv.Placements = append(inv.Placements, second)
		machine := "machine"
		p := inv.Placements[0]
		p.MachineID, p.SignInID, p.Harness = machine, "local:"+machine+":opencode", "opencode"
		p.Models = []md.AdvertisedModel{{ModelID: id, Canonical: id, Provider: "local", AdapterVersion: "1.19.6", Label: "qwen", FixedSemantics: "low", Efforts: []string{"fixed"}, Tiers: []string{"standard"}}}
		inv.Placements = append(inv.Placements, p)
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
	key := md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}
	local := md.Rung{ID: "choice", Harness: "opencode", ModelID: id, Canonical: p.CanonicalModel, Effort: "fixed", Tier: "standard", Origin: "user_edit"}
	ladder := ladderPB(md.Ladder{Rungs: []md.Rung{local}})
	ladder.Rungs[0].Selection.Vendor = "local"
	save(t, s, "order", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{Key: keyPB(key), Ladder: ladder}}})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text); INSERT INTO tasks VALUES('work','project')`); err != nil {
			return err
		}
		r := ResolveRequest{TaskID: "work", LaunchID: "launch", AssignmentID: "first", Request: md.Request{Key: key, ProjectID: "project", RunMode: "acp", TargetMachine: "machine"}}
		original, e := s.ResolveInTx(ctx, tx, r)
		if e != nil {
			return e
		}
		if original.Selection.GetModelId() != id {
			t.Fatalf("did not use the first choice: %v", original)
		}
		if e = s.BindAssignment(ctx, tx, "worker", "start", original); e != nil {
			return e
		}
		if e = s.RefuseAttempt(ctx, tx, original.Id, "quota_exhausted"); e != nil {
			return e
		}
		retry, e := s.RetryAttempt(ctx, tx, original.Id)
		if e != nil {
			return e
		}
		if retry.Selection.GetHarness() != "codex" || retry.Placement.GetMachineId() != "machine" {
			t.Fatalf("wrong retry: %v", retry)
		}
		if e = s.BindAssignment(ctx, tx, "worker", "retry", retry); e != nil {
			return e
		}
		r.Request.TargetMachine = "second"
		r.LaunchID, r.AssignmentID = "move", "replacement"
		next, e := s.ResolveInTx(ctx, tx, r)
		if e != nil {
			return e
		}
		if next.Selection.GetHarness() != "codex" || next.Placement.GetMachineId() != "second" {
			t.Fatalf("wrong replacement: %v", next)
		}
		return s.BindAssignment(ctx, tx, "replacement", "start2", next)
	})
	if err != nil {
		t.Fatal(err)
	}
}
