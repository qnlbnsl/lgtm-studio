package modelpolicy

import (
	"context"
	"errors"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestRefusedStartRetainsOnlyItsPolicyHistory(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	save(t, s, "empty-project", projectScope(), emptyLead())
	cause := store.NewDomainError("The public start has no eligible choice.")
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, e := tx.Exec(ctx, `UPDATE projects SET name='Partial launch' WHERE id='project'`); e != nil {
			return e
		}
		return tx.Savepoint(ctx, func(child *store.Tx) error {
			req := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "refused", AssignmentID: "refused"}
			s.options.Inventory = func(context.Context, Querier) (Inventory, error) { return Inventory{}, nil }
			r, e := s.ResolveInTx(ctx, child, req)
			if e != nil {
				return e
			}
			if r.Selection != nil {
				t.Fatal("expected refusal")
			}
			return s.RefusedStart(ctx, child, r, cause)
		})
	})
	if !errors.Is(err, cause) {
		t.Fatalf("lost public refusal: %v", err)
	}
	if e := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var name string
		var n int
		if e := tx.QueryRow(ctx, `SELECT name FROM projects WHERE id='project'`).Scan(&name); e != nil {
			return e
		}
		if name != "Project" {
			t.Fatal("partial launch committed")
		}
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM model_policy_resolutions WHERE launch_id='refused'`).Scan(&n); e != nil {
			return e
		}
		if n != 1 {
			t.Fatalf("saved %d refusals", n)
		}
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM model_policy_attention_history WHERE launch_id='refused'`).Scan(&n); e != nil {
			return e
		}
		if n != 1 {
			t.Fatalf("saved %d fallback histories", n)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
