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
	f.write("managed launch", func(ctx context.Context, tx *store.Tx) error {
		if err := failImportPreview(ctx, tx); err != nil {
			return err
		}
		for _, goal := range []string{"The guide describes this repository.", "- [suite:api] Record settings.", "- [screen:home] Record the page.", "- [screens:2] Both pages.", "- [components:standalone] Record the buttons.", "- [design:*] Record the design."} {
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", sp.ID, goal); err != nil {
				return err
			}
			err := checkInterfacePreview(ctx, tx, sp)
			var refusal *Refusal
			if strings.Contains(goal, "Record settings") || strings.HasPrefix(goal, "The guide") {
				if err != nil {
					t.Fatal(goal, err)
				}
			} else if !errors.As(err, &refusal) || refusal.PreviewFailure.GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || !strings.Contains(err.Error(), "preview command ended") {
				t.Fatal(goal, err)
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		return checkInterfacePreview(ctx, tx, sp)
	})
}

func failImportPreview(ctx context.Context, tx *store.Tx) error {
	if _, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,setup_policy) VALUES ('p1','manual');
  INSERT INTO previews(id,project_id,name,command,port,machine_id,state,error)
  VALUES('01800000-0000-7000-8000-000000000001','p1','Screen','start',3200,'m1','failed','untrusted output');`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,failure_reason)
  SELECT id,'team','/tree','launch',$1 FROM previews`, int32(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED)); err != nil {
		return err
	}

	return nil
}

func TestSQLitePreviewFailsDuringReview(t *testing.T) {
	testImportInventory(t, personalWorkflow(t), "preview-failed")
}
