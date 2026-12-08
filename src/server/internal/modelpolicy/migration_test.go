package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestLegacyMigrationPreservesOrderAuditAndSettings(t *testing.T) {
	db := migrated.NewStore(t, "model_migration", projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), Migrations())
	s := New(Options{Store: db})
	old := &v1.ModelTable{Overrides: []*v1.ModelRow{{Harness: "codex", Role: "builder", Complexity: "medium", Choices: []*v1.ModelChoice{{ModelId: "gpt-6.1-sol", EffortId: "high"}, {ModelId: "old-model", EffortId: "xhigh"}}}, {Harness: "codex", Role: "lead", Complexity: "medium", Choices: []*v1.ModelChoice{{ModelId: "gpt-6.1-sol", EffortId: "medium"}}}, {Harness: "claude", Role: "lead", Complexity: "high", Proposed: true, Choices: []*v1.ModelChoice{{ModelId: "claude-opus-5-5", EffortId: "high"}}}}}
	b, _ := proto.Marshal(old)
	record, _ := proto.Marshal(&v1.ServiceSettings{FirstRunDone: true, WorkspaceFolder: "/workspace", GitMessages: &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna", EffortId: proto.String("high")}})
	if e := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, e := tx.Exec(ctx, `UPDATE harness_model_scopes SET rows=$1 WHERE scope=''`, b); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE service_settings SET settings=$1 WHERE id=1`, record)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e := db.Write(t.Context(), s.MigrateLegacy); e != nil {
			t.Fatal(e)
		}
	}
	if e := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		record, e := readService(ctx, tx)
		if e != nil {
			return e
		}
		if !record.FirstRunDone || record.WorkspaceFolder != "/workspace" {
			t.Fatal("Migration cleared unrelated settings")
		}
		if len(record.ModelDefaults.WorkOverrides) != 13 {
			t.Fatalf("Migration produced %d work overrides", len(record.ModelDefaults.WorkOverrides))
		}
		var bad, good int
		for _, w := range record.ModelDefaults.WorkOverrides {
			if w.Key.WorkKind == v1.ModelWorkKind_MODEL_WORK_KIND_BUILDER {
				if len(w.Ladder.Rungs) != 2 || w.Ladder.Rungs[0].Selection.ModelId != "gpt-6.1-sol" || w.Ladder.Rungs[1].Selection.EffortId != "xhigh" {
					t.Fatal("Migration changed saved choice order")
				}
			}
		}
		if e = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE needs_valid_choice),count(*) FILTER(WHERE NOT needs_valid_choice) FROM model_policy_migration_audit`).Scan(&bad, &good); e != nil {
			return e
		}
		if bad == 0 || good == 0 {
			t.Fatal("Migration lost validity audit")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
