package modelpolicy

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestLegacyMigrationPreservesOrderAuditAndSettings(t *testing.T) {
	t.Parallel()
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
		if e := s.MigrateLegacy(t.Context()); e != nil {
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

func TestMigratedHarnessDefaultsCannotCompeteWithModels(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "model_harness_migration", machines.Migrations(), link.Migrations(), projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), Migrations())
	s := New(Options{Store: db})
	hs := harnesssettings.New(harnesssettings.Options{Store: db})
	request := func(key, model string) *connect.Request[v1.SetHarnessSettingsRequest] {
		r := connect.NewRequest(&v1.SetHarnessSettingsRequest{Settings: &v1.HarnessSettings{LeadHarness: proto.String("codex"), LeadModelId: proto.String(model), LeadEffortId: proto.String("medium")}})
		r.Header().Set(store.RequestKeyHeader, key)
		return r
	}
	if _, e := hs.SetHarnessSettings(t.Context(), request("original", "gpt-6.1-sol")); e != nil {
		t.Fatal(e)
	}
	if e := s.MigrateLegacy(t.Context()); e != nil {
		t.Fatal(e)
	}
	if _, e := hs.SetHarnessSettings(t.Context(), request("competing", "unrelated-model")); connect.CodeOf(e) != connect.CodeInvalidArgument {
		t.Fatalf("A migrated harness default remained an independent preference writer: %v", e)
	}
	empty := connect.NewRequest(&v1.SetHarnessSettingsRequest{Settings: &v1.HarnessSettings{}})
	empty.Header().Set(store.RequestKeyHeader, "preserve")
	saved, e := hs.SetHarnessSettings(t.Context(), empty)
	if e != nil {
		t.Fatal(e)
	}
	if saved.Msg.Settings.GetLeadModelId() != "gpt-6.1-sol" {
		t.Fatal("A run-mode edit discarded migrated model history")
	}
}

func TestApprovedProjectMigrationStaysLocalAndRunsOnce(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	if err := db.Migrate(t.Context(), projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	old := &v1.ModelTable{Overrides: []*v1.ModelRow{
		{Harness: "codex", Role: "builder", Complexity: "medium", Choices: []*v1.ModelChoice{{ModelId: "gpt-6.1-sol", EffortId: "high"}}},
		{Harness: "claude", Role: "reviewer", Complexity: "high", Proposed: true, Choices: []*v1.ModelChoice{{ModelId: "claude-opus-5-5", EffortId: "high"}}},
	}}
	data, err := proto.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO harness_model_scopes(scope,revision,rows) VALUES('project',7,$1)`, data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = s.MigrateLegacy(t.Context()); err != nil {
			t.Fatal(err)
		}
		local := view(t, s, projectScope()).Local
		if local.Revision != 1 || len(local.WorkOverrides) != 9 {
			t.Fatalf("Project migration lost approved work or imported a proposal: %v", local)
		}
		if len(view(t, s, repoScope()).Local.WorkOverrides) != 0 || len(view(t, s, serviceScope()).Local.WorkOverrides) != 0 {
			t.Fatal("Project migration changed a broader scope")
		}
	}
}
