package board

import (
	"context"
	"errors"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSQLiteInterfacePreviewGate(t *testing.T) {
	f := personalWorkflow(t)
	sp := sprintRow{ID: f.plan(lead, "Website").GetSprintId(), ProjectID: "p1"}
	other := f.plan(lead, "Desktop").GetSprintId()
	f.write("managed launch", func(ctx context.Context, tx *store.Tx) error {
		if err := failImportPreview(ctx, tx, sp.ID); err != nil {
			return err
		}
		for _, tc := range []struct {
			goal    string
			blocked bool
		}{
			{"The guide describes this repository.", false},
			{"- [suite:api] Record settings.", false},
			{"- [design:*] Record the design.", false},
			{"- [screen:home] Record the page.", true},
			{"- [screens:2] Both pages.", true},
			{"- [components:standalone] Record the buttons.", true},
			{"- [design:*] Drawing.\n- [screen:home] Check it.", true},
		} {
			goal := tc.goal
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", sp.ID, goal); err != nil {
				return err
			}
			err := checkInterfacePreview(ctx, tx, sp)
			var refusal *Refusal
			if !tc.blocked {
				if err != nil {
					t.Fatal(goal, err)
				}
			} else if !errors.As(err, &refusal) || refusal.PreviewFailure.GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || !strings.Contains(err.Error(), "preview command ended") {
				t.Fatal(goal, err)
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET sprint_id=$1", other); err != nil {
			return err
		}
		if err := checkInterfacePreview(ctx, tx, sp); err != nil {
			t.Fatal("a different sprint blocked this one", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET sprint_id=$1", sp.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		return checkInterfacePreview(ctx, tx, sp)
	})
}

func failImportPreview(ctx context.Context, tx *store.Tx, sprint string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,setup_policy) VALUES ('p1','manual');
  INSERT INTO previews(id,project_id,name,command,port,machine_id,state,error)
  VALUES('01800000-0000-7000-8000-000000000001','p1','Screen','start',3200,'m1','failed','untrusted output');`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,failure_reason,sprint_id)
  SELECT id,'team','/tree','launch',$1,$2 FROM previews`, int32(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED), sprint); err != nil {
		return err
	}

	return nil
}

func TestSQLitePreviewFailsDuringReview(t *testing.T) {
	testImportInventory(t, personalWorkflow(t), "preview-failed")
}
