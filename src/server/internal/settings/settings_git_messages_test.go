package settings_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestSavedGitMessageModelReachesGeneration(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "git_message_model_setting", settings.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
	chosen := &webv1.GitMessagesModel{Harness: "claude", ModelId: "opus", EffortId: proto.String("high")}
	if _, err := service.SetServiceSettings(t.Context(), setRequest("git-message-model", 1, &webv1.ServiceSettings{GitMessages: chosen})); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		got, err := settings.GitMessages(ctx, tx)
		if err == nil && !proto.Equal(got, chosen) {
			t.Errorf("The generator reads %v, want the model and effort from settings.", got)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
