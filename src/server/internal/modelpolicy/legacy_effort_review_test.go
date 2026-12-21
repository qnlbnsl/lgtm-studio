package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestReviewLegacyGitMessageEffortPresence(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	original := &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna"}
	data, _ := proto.Marshal(&v1.ServiceSettings{GitMessages: original})
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE service_settings SET settings=$1 WHERE id=1`, data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateLegacy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		record, err := readService(ctx, tx)
		if err != nil {
			return err
		}
		if !proto.Equal(original, record.GitMessages) {
			t.Errorf("migration changed old Git-message launch setting: before=%v after=%v", original, record.GitMessages)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGitCompatibilityEffortPresence(t *testing.T) {
	t.Parallel()
	for _, effort := range []string{"", "high"} {
		chosen := &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna"}
		if effort != "" {
			chosen.EffortId = proto.String(effort)
		}
		got := gitCompatibility(&v1.ModelDefaults{WorkOverrides: []*v1.ModelWorkOverride{{Key: &v1.ModelWorkKey{WorkKind: v1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES}, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{Selection: &v1.ModelSelection{Harness: chosen.Harness, ModelId: chosen.ModelId, EffortId: effort}}}}}}})
		if !proto.Equal(got, chosen) {
			t.Errorf("Compatibility changed effort presence: got %v, want %v", got, chosen)
		}
	}
}
