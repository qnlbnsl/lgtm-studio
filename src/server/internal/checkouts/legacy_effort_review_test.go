package checkouts

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestReviewMigratedEmptyEffortAvailability(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "migrated_git_availability", projects.Migrations(), settings.Migrations(), modelpolicy.Migrations())
	description := &v1.HarnessDescription{Models: []*v1.HarnessModel{{Id: "gpt-6-luna", Efforts: []*v1.HarnessOption{{Id: "medium"}, {Id: "high"}}}}}
	for _, effort := range []*string{nil, proto.String("high")} {
		original := &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna", EffortId: effort}
		if !offersModel(description, original) {
			t.Fatal("Pre-migration writer is unavailable")
		}
		data, err := proto.Marshal(&v1.ServiceSettings{GitMessages: original})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `DELETE FROM model_policy_migration; DELETE FROM model_policy_edits`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE service_settings SET revision=1,settings=$1 WHERE id=1`, data)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := modelpolicy.New(modelpolicy.Options{Store: db}).MigrateLegacy(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			got, err := settings.GitMessages(ctx, tx)
			if err != nil {
				return err
			}
			if !proto.Equal(original, got) || !offersModel(description, got) {
				t.Fatalf("Migration changed the existing writer's availability: %v", got)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
