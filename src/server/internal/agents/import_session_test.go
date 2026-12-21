package agents

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestSQLiteImportSessionStartsFresh(t *testing.T) {
	f, lead := sqliteImportLead(t)
	const report = "The owner deferred verification of the guide."
	data, err := proto.Marshal(&linkv1.ImportSession{Report: report, Archived: true, Remaining: &linkv1.ImportRemainder{Delivery: true}})
	if err != nil {
		t.Fatal(err)
	}
	err = f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_session=$1,import_status=$2", data, int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped',holds_folder=false,active_turn=NULL WHERE id=$1", lead); err != nil {
			return err
		}
		id, err := f.service.ResumeImportLead(ctx, tx, "repo", "folder", f.machine, "main")
		if err == nil && id == "" {
			t.Fatal("No import project resumed.")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	starts := f.starts(t)
	if len(starts) != 1 {
		t.Fatal(len(starts))
	}
	start := starts[0]
	if start.ResumeSessionId != nil || !strings.Contains(start.Goal, report) || strings.Contains(start.Goal, initialRecordsGoal) {
		t.Fatal(start.Goal, start.GetResumeSessionId())
	}
	if got := scalar[int32](t, f, "SELECT import_status FROM projects"); webv1.ImportStatus(got) != webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS {
		t.Fatal(got)
	}
}
