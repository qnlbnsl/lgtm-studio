package projects

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func importLeaseStore(t *testing.T) (*store.Store, ImportInput) {
	t.Helper()
	db := migrated.OpenSQLite(t, Migrations())
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE agents(id TEXT PRIMARY KEY,project_id TEXT,machine_id TEXT,state TEXT,permission_level INT,worktree_path TEXT,start_id TEXT,writer_fence INT,writer_closed INT);
  CREATE TABLE ui_items(pending_save TEXT,inventory_project TEXT DEFAULT 'p',repository_id TEXT DEFAULT 'repo');
  INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
  INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
  VALUES('p','repo','folder','runner','lead','Import','Goal','import','lead','main','request','source');
  INSERT INTO agents VALUES('lead','p','runner','working',3,'worktree','started',1,false);`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("inventory"))
	return db, ImportInput{Project: "p", Runner: "runner", Checkout: "worktree", Operation: "plan", Size: 9, Digest: sum[:]}
}

func TestPlannedImportLeaseReplay(t *testing.T) {
	db, input := importLeaseStore(t)
	ctx := t.Context()
	grants := make([]*link.ImportOperation, 2)
	var wg sync.WaitGroup
	for i := range grants {
		wg.Go(func() {
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				op, err := AuthorizeImport(ctx, tx, input)
				grants[i] = op
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	first := grants[0]
	if first == nil || !proto.Equal(first, grants[1]) || first.ExpiresUnixMs <= time.Now().UnixMilli() {
		t.Fatalf("two owners: %v", grants)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, change := range []func(*ImportInput){
			func(i *ImportInput) { i.Digest = make([]byte, 32) },
			func(i *ImportInput) { i.Runner = "other" },
			func(i *ImportInput) { i.Checkout = "other" },
			func(i *ImportInput) { i.Scope = "other" },
			func(i *ImportInput) { i.Prerequisites = [][]byte{make([]byte, 32)} },
		} {
			altered := input
			change(&altered)
			if _, err := AuthorizeImport(ctx, tx, altered); !errors.Is(err, ErrImportAuthority) {
				t.Fatalf("wrong grant accepted: %v", err)
			}
		}
		if ok, err := ImportOperationPending(ctx, tx, "p"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_assignments SET expires_ms=0 WHERE project_id='p'"); err != nil {
			return err
		}
		second, err := AuthorizeImport(ctx, tx, input)
		if err != nil {
			return err
		}
		if first.OperationId != second.OperationId || second.LeaseGeneration <= first.LeaseGeneration || first.AttemptId == second.AttemptId {
			t.Fatal("missing lease fence")
		}
		sum := sha256.Sum256([]byte("plan"))
		receipt := &link.ImportReceipt{Operation: first, PlanSize: 4, PlanSha256: sum[:]}
		complete := func() error { return CompleteImportOperation(ctx, tx, input.Runner, input.Checkout, receipt) }
		if !errors.Is(complete(), ErrImportAuthority) {
			t.Fatal("revoked writer committed")
		}
		receipt.Operation = second
		for range 2 {
			if err := complete(); err != nil {
				return err
			}
		}
		if pending, err := ImportOperationPending(ctx, tx, "p"); err != nil || pending {
			t.Fatal(pending, err)
		}
		receipt.PlanSize++
		if !errors.Is(complete(), ErrImportAuthority) {
			t.Fatal("result changed on replay")
		}
		follow := input
		follow.Operation = "capture"
		follow.Prerequisites = [][]byte{sum[:]}
		if _, err := AuthorizeImport(ctx, tx, follow); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE agents SET writer_fence=writer_fence+1`); err != nil {
			return err
		}
		if _, err := importGuard(ctx, tx, input.Runner, input.Checkout, second); !errors.Is(err, ErrImportAuthority) {
			t.Fatal("old checkout not fenced", err)
		}
		third, err := AuthorizeImport(ctx, tx, input)
		if err != nil {
			return err
		}
		if third.CheckoutGeneration <= second.CheckoutGeneration {
			t.Fatal("checkout generation did not advance")
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_status=3"); err != nil {
			return err
		}
		if _, err := importGuard(ctx, tx, input.Runner, input.Checkout, third); !errors.Is(err, ErrImportAuthority) {
			t.Fatal("inactive import retained ownership", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPlannedImportCutover(t *testing.T) {
	db, input := importLeaseStore(t)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE import_admission SET draining=true WHERE id=1"); err != nil {
			t.Fatalf("%#v", err)
		}
		if _, err := admitImport(ctx, tx); !errors.Is(err, ErrImportsDraining) {
			t.Fatal("drain admitted new work", err)
		}
		op, err := AuthorizeImport(ctx, tx, input)
		if err != nil {
			t.Fatalf("%#v", err)
		}
		blocked := func() {
			var busy bool
			if err := tx.QueryRow(ctx, outstandingImports).Scan(&busy); err != nil {
				t.Fatal(err)
			}
			pending, err := ImportOperationPending(ctx, tx, input.Project)
			if err != nil {
				t.Fatal(err)
			}
			if !busy && !pending {
				t.Fatal("switched with pending work", err)
			}
		}
		blocked()
		for _, sql := range []string{
			"UPDATE agents SET state='stopped';UPDATE projects SET import_status=3",
			"UPDATE projects SET import_status=2",
			"UPDATE import_assignments SET expires_ms=0;INSERT INTO ui_items(pending_save) VALUES ('pending')",
			"DELETE FROM ui_items; INSERT INTO project_merges(project_id,state,target,requested_at) VALUES ('p','waiting','main',transaction_timestamp())",
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				t.Fatalf("%s: %#v", sql, err)
			}
			blocked()
		}
		if _, err := tx.Exec(ctx, "UPDATE project_merges SET state='declined'"); err != nil {
			t.Fatalf("%#v", err)
		}
		var busy bool
		if err := tx.QueryRow(ctx, outstandingImports).Scan(&busy); err != nil || busy {
			t.Fatal("still busy", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_admission SET epoch=epoch+1,draining=false WHERE id=1"); err != nil {
			t.Fatalf("%#v", err)
		}
		if epoch, err := admitImport(ctx, tx); err != nil || epoch != 2 {
			t.Fatal(epoch, err)
		}
		if _, err := importGuard(ctx, tx, input.Runner, input.Checkout, op); !errors.Is(err, ErrImportAuthority) {
			t.Fatal("old assignment survived switch", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDrawingLeaseRenewalAndFailure(t *testing.T) {
	db, in := importLeaseStore(t)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		first, err := AuthorizeImport(ctx, tx, in)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_assignments SET expires_ms=$1", time.Now().Add(5*time.Minute).UnixMilli()); err != nil {
			return err
		}
		in.Operation = "review"
		in.Review = true
		review, err := AuthorizeImport(ctx, tx, in)
		if err != nil || review.ExpiresUnixMs < time.Now().Add(310*time.Second).UnixMilli() {
			t.Fatal("short review grant", err)
		}
		in.Review = false
		in.Operation = "draw"
		in.Drawing = true
		in.Apply = true
		draw, err := AuthorizeImport(ctx, tx, in)
		if err != nil {
			return err
		}
		if !draw.Drawing || !draw.Apply || draw.ExpiresUnixMs < time.Now().Add(310*time.Second).UnixMilli() || draw.AssignmentId != first.AssignmentId {
			t.Fatal("drawing needs a full budget without releasing ongoing work")
		}
		if _, err := importGuard(ctx, tx, in.Runner, in.Checkout, first); err != nil {
			return err
		}
		if err := RevokeImportOperation(ctx, tx, in.Runner, in.Checkout, draw); err != nil {
			return err
		}
		if _, err := importGuard(ctx, tx, in.Runner, in.Checkout, draw); !errors.Is(err, ErrImportAuthority) {
			t.Fatal("operation still active", err)
		}
		again, err := AuthorizeImport(ctx, tx, in)
		if err != nil {
			return err
		}
		if draw.AttemptId == again.AttemptId {
			t.Fatal("failed attempt reused")
		}
		_, guardErr := importGuard(ctx, tx, in.Runner, in.Checkout, first)
		return guardErr
	}); err != nil {
		t.Fatal(err)
	}
}

func TestImportUpgradeBeforeMigration(t *testing.T) {
	db, _ := importLeaseStore(t)
	ctx := t.Context()
	check := func(want error) {
		t.Helper()
		if err := CheckImportUpgrade(ctx, db); !errors.Is(err, want) {
			t.Fatalf("got %v, expected %v", err, want)
		}
	}
	exec := func(sql string) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql); return err }); err != nil {
			t.Fatal(err)
		}
	}
	check(nil)
	exec("UPDATE schema_migrations SET version=51 WHERE part='projects'")
	check(ErrImportsDraining)
	exec("UPDATE agents SET state='stopped'")
	check(ErrImportsDraining)
	exec("UPDATE projects SET import_status=3")
	check(nil)
	exec("UPDATE projects SET import_status=4")
	check(nil)
	exec("UPDATE projects SET import_status=2; INSERT INTO ui_items(pending_save) VALUES ('pending')")
	check(ErrImportsDraining)
	exec("UPDATE projects SET deleted=true,archived=true")
	check(nil)
	exec("UPDATE projects SET archived=false,deleted=false; UPDATE ui_items SET inventory_project='old'")
	check(nil)
	exec("DELETE FROM ui_items")
	check(nil)
}

func TestImportGrantSurvivesRollback(t *testing.T) {
	db, input := importLeaseStore(t)
	var prior *link.ImportOperation
	rollback := errors.New("lost response")
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		prior, err = AuthorizeImport(ctx, tx, input)
		if err != nil {
			return err
		}
		return rollback
	})
	if err == nil || prior == nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		next, err := AuthorizeImport(ctx, tx, input)
		if err == nil && next.LeaseGeneration <= prior.LeaseGeneration {
			t.Error("reissued a lease already observed by the runner")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPermissionChangeReissuesIdenticalImportOperation(t *testing.T) {
	db, input := importLeaseStore(t)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		first, err := AuthorizeImport(ctx, tx, input)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=2"); err != nil {
			return err
		}
		next, err := AuthorizeImport(ctx, tx, input)
		if err != nil {
			return err
		}
		if first.OperationId == next.OperationId || first.ScopeRevision == next.ScopeRevision {
			t.Fatal("old authority reused")
		}
		if _, err := importGuard(ctx, tx, input.Runner, input.Checkout, first); !errors.Is(err, ErrImportAuthority) {
			t.Fatal("previous grant survived", err)
		}
		_, guardErr := importGuard(ctx, tx, input.Runner, input.Checkout, next)
		return guardErr
	}); err != nil {
		t.Fatal(err)
	}
}
