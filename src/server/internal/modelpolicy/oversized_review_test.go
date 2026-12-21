package modelpolicy

import (
	"context"
	"fmt"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestReviewOversizedLegacyLadderRemainsEditable(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	if err := db.Migrate(t.Context(), projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	table := &v1.ModelTable{}
	for _, h := range []string{"codex", "claude"} {
		row := &v1.ModelRow{Harness: h, Role: "builder", Complexity: "medium"}
		for i := 0; i < 17; i++ {
			row.Choices = append(row.Choices, &v1.ModelChoice{ModelId: fmt.Sprintf("old-model-%d", i), EffortId: "medium"})
		}
		table.Overrides = append(table.Overrides, row)
	}
	table.Overrides[0].Choices[0].ModelId = "gpt-6.1-sol"
	data, _ := proto.Marshal(table)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE harness_model_scopes SET rows=$1 WHERE scope=''`, data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateLegacy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		_, err := s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: serviceScope()})
		return err
	}); err != nil {
		t.Errorf("valid legacy per-harness rows made Models settings unreadable: %v", err)
	}
	before := view(t, s, serviceScope())
	if len(before.Local.WorkOverrides) != 9 || len(before.Local.WorkOverrides[0].Ladder.Rungs) != 34 {
		t.Fatal("Migration discarded legacy choices")
	}
	// Repair one work key while other oversized ladders remain untouched.
	repaired := proto.CloneOf(before.Local.WorkOverrides[0])
	repaired.Ladder.Rungs = repaired.Ladder.Rungs[:1]
	save(t, s, "repair-one", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: repaired}})
	after := view(t, s, serviceScope())
	invalid := 0
	for _, w := range after.Local.WorkOverrides {
		if len(w.Ladder.Rungs) == 34 {
			invalid++
		}
	}
	if invalid != 8 {
		t.Fatalf("Repair changed unrelated invalid ladders: %d", invalid)
	}
	var visible bool
	for _, preview := range after.Previews {
		for _, fallback := range preview.Resolution.ScopeFallbacks {
			for _, rejection := range fallback.Rejections {
				if rejection.Code == v1.ModelRejectionCode_MODEL_REJECTION_CODE_UNAPPROVED_POLICY {
					visible = true
				}
			}
		}
	}
	if !visible {
		t.Fatal("Invalid imported ladders have no visible policy rejection")
	}
	reset := save(t, s, "reset-broken", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_ResetAll{ResetAll: true}})
	if len(reset.Local.WorkOverrides) != 0 {
		t.Fatal("Reset retained malformed imports")
	}
}
