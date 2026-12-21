package modelpolicy

import (
	"context"
	"errors"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestReviewMigrationManyProjects(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	if err := db.Migrate(t.Context(), projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	data, _ := proto.Marshal(&v1.ModelTable{Overrides: []*v1.ModelRow{{Harness: "codex", Role: "builder", Complexity: "medium", Choices: []*v1.ModelChoice{{ModelId: "gpt-6.1-sol", EffortId: "high"}}}}})
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) SELECT 'many-'||i,'repo','folder','machine','lead-'||i,'Project','Goal' FROM generate_series(1,257) AS i`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO harness_model_scopes(scope,revision,rows) SELECT 'many-'||i,1,$1 FROM generate_series(1,257) AS i`, data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	counts := func(want int, complete bool) {
		t.Helper()
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var policies, audits, checkpoints, edits int
			var done bool
			if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM model_default_scopes),
       (SELECT count(*) FROM model_policy_migration_audit WHERE scope_kind='project'),
       (SELECT count(*) FROM model_policy_migration_scopes),
       (SELECT count(*) FROM model_policy_edits WHERE scope_kind='project'),
       EXISTS(SELECT FROM model_policy_migration WHERE id=1)`).Scan(&policies, &audits, &checkpoints, &edits, &done); err != nil {
				return err
			}
			if policies != want || audits != want || checkpoints != want || edits != want || done != complete {
				t.Fatalf("Migration duplicated or lost a scope: policies=%d audits=%d checkpoints=%d edits=%d complete=%v; want %d complete=%v", policies, audits, checkpoints, edits, done, want, complete)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Commit one batch, then simulate a crash before the next batch commits.
	if err := db.Write(t.Context(), s.migrateLegacyBatch); err != nil {
		t.Fatal(err)
	}
	counts(100, false)
	interrupted := store.NewDomainError("The migration was interrupted.")
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := s.migrateLegacyBatch(ctx, tx); err != nil {
			return err
		}
		return interrupted
	}); !errors.Is(err, interrupted) {
		t.Fatalf("Expected the simulated interruption: %v", err)
	}
	counts(100, false)
	// A new service resumes the durable checkpoints, then safely repeats startup.
	restarted := New(s.options)
	for i := 0; i < 2; i++ {
		if err := restarted.MigrateLegacy(t.Context()); err != nil {
			t.Fatalf("Populated database cannot upgrade: %v", err)
		}
		counts(257, true)
	}
}
