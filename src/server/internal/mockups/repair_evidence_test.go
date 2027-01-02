package mockups

import (
	"context"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestImportRepairEvidenceIsPrivate(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations())
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
  INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
  VALUES('p','repo','folder','runner','lead','Import','Goal','import','lead','main','request','source');
  INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest,problem) VALUES('p','tip','input','scope','frozen','finding');
  INSERT INTO import_repair_workers(project_id,manifest,assignment_id,area,worker_id) VALUES('p','frozen','one','sources','first'),('p','frozen','two','tests','second');`); err != nil {
			return err
		}
		data, err := proto.Marshal(&link.ImportReviewProgress{Manifest: "frozen", Repairs: []*link.ImportRepairAssignment{{Id: "one", Evidence: []byte(strings.Repeat("é", recordPageBytes))}, {Id: "two", Evidence: []byte("other")}}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET pending=$1,review=$1", data); err != nil {
			return err
		}
		req := &link.ReadDesignRecordRequest{Kind: "review_evidence"}
		page, err := assignmentEvidencePage(ctx, tx, "p", "first", req)
		if err != nil || page.NextCursor == nil {
			t.Fatal("missing assigned work", err)
		}
		req.Cursor = page.NextCursor
		if _, err := assignmentEvidencePage(ctx, tx, "p", "second", req); err == nil {
			t.Fatal("cross-assignment cursor")
		}
		if _, err := tx.Exec(ctx, "UPDATE import_repair_workers SET answer='done'"); err != nil {
			return err
		}
		if _, err := assignmentEvidencePage(ctx, tx, "p", "first", req); err == nil {
			t.Fatal("read after completion")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
