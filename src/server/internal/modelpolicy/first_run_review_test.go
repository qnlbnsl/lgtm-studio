package modelpolicy

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestReviewFreshFirstRunSettingsWrite(t *testing.T) {
	t.Parallel()
	for _, filled := range []bool{false, true} {
		name := "empty"
		if filled {
			name = "existing-lead-default"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, db := fixture(t)
			if filled {
				save(t, s, "lead", serviceScope(), emptyLead())
			}
			if err := s.MigrateLegacy(t.Context()); err != nil {
				t.Fatal(err)
			}
			before := view(t, s, serviceScope())
			legacy := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
			chosen := &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna"}
			r := connect.NewRequest(&v1.SetServiceSettingsRequest{BaseRevision: before.Local.Revision, Settings: &v1.ServiceSettings{FirstRunDone: true, GitMessages: chosen}})
			r.Header().Set(store.RequestKeyHeader, "first-run")
			result, err := legacy.SetServiceSettings(t.Context(), r)
			if err != nil {
				t.Fatalf("Current first-run website write rejected after migration: %v", err)
			}
			replay, err := legacy.SetServiceSettings(t.Context(), r)
			if err != nil || !proto.Equal(result.Msg, replay.Msg) {
				t.Fatalf("First-run replay changed: %v", err)
			}
			got := result.Msg.Settings
			if !got.FirstRunDone || !proto.Equal(got.GitMessages, chosen) {
				t.Fatalf("First-run save lost completion or changed effort presence: %v", got)
			}
			after := view(t, s, serviceScope())
			if after.Local.Revision != before.Local.Revision+1 {
				t.Fatal("First-run save did not advance the policy revision once")
			}
			var small *v1.ModelGroupSlot
			for _, g := range after.Local.GroupSlots {
				if g.Group == v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_SMALL_JOBS {
					small = g
				}
			}
			if len(small.GetLadder().GetRungs()) != 1 || small.Ladder.Rungs[0].Selection.ModelId != chosen.ModelId || small.Ladder.Rungs[0].Selection.EffortId != "" {
				t.Fatalf("First-run choice did not reach Small jobs: %v", small)
			}
			if filled && !proto.Equal(before.Local.GroupSlots[0], after.Local.GroupSlots[0]) {
				t.Fatal("First-run choice changed a lead default")
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var edits int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM model_policy_edits WHERE scope_kind='service' AND revision=$1`, after.Local.Revision).Scan(&edits); err != nil {
					return err
				}
				if edits != 1 {
					t.Fatalf("First-run choice did not record one policy edit: %d", edits)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			r.Msg.BaseRevision = after.Local.Revision
			r.Msg.Settings.GitMessages.ModelId = "unrelated"
			r.Header().Set(store.RequestKeyHeader, "later-competing-write")
			if _, err := legacy.SetServiceSettings(t.Context(), r); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("Independent writer survived first-run completion: %v", err)
			}
		})
	}
}
