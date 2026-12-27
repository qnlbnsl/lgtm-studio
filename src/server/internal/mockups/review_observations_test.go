package mockups

import (
	"context"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestObservedOutcome(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw    string
		clicks int
		want   string
	}{
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":""},"changes":[true]}`, 1, "failed"},
		{`{"before":{"elements":1,"frames":{"visible":1,"populated":1}}}`, 0, "viewed"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":2,"populated":1}}}`, 0, "failed"},
		{`{"before":{"elements":1,"frames":{"visible":1,"populated":0,"blocked":[2]}}}`, 0, "blocked:2:viewed"},
		{`{"before":{"elements":2,"controls":["button Save"],"frames":{"visible":1,"populated":0,"blocked":[2]}}}`, 0, "blocked:2:interactive"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":2,"populated":0,"blocked":[2]}}}`, 0, "failed"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":2,"populated":0,"blocked":[2,2]}}}`, 0, "failed"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":1,"populated":0,"blocked":[2]}},"runtimeFailure":true}`, 0, "runtime-failure"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":1,"populated":0,"blocked":[2]}},"errors":["broken"]}`, 0, "failed"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"visible":1,"populated":0,"blocked":[2]}}}`, 1, "failed"},
		{`{"before":{"elements":2,"text":"Plan","frames":{"incomplete":true}}}`, 0, "failed"},
		{`{"before":{"elements":0}}`, 0, "failed"},
		{`{"before":{"elements":2,"text":"Heading"}}`, 0, "viewed"},
		{`{"before":{"elements":2,"controls":["button Save"]}}`, 0, "interactive"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Save"},"changes":[false]}`, 1, "unchanged"},
		{`{"before":{"elements":2,"text":"Save"},"completed":2,"after":{"elements":2,"text":"Open"},"changes":[false,true]}`, 2, "unchanged"},
		{`{"before":{"elements":1,"controls":["button Preview"]},"completed":2,"after":{"elements":1,"controls":["button Preview"]},"changes":[true,true],"frames":{"blocked":[2]}}`, 2, "blocked:2:changed"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true],"errors":["broken"]}`, 1, "failed"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`, 1, "changed"},
	} {
		if got := previewOutcome([]byte(tc.raw), tc.clicks, "", false); got != tc.want {
			t.Errorf("%s got %s want %s", tc.raw, got, tc.want)
		}
	}
}

func TestReviewObservations(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"postgres", "sqlite"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var db *store.Store
			var err error
			if mode == "sqlite" {
				db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "reviews.sqlite"))
			} else {
				db, err = store.Open(ctx, storetest.NewDatabase(t, "reviewproof"), store.ConnectionPolicy{})
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			if err := db.Migrate(ctx, projects.Migrations()); err != nil {
				t.Fatal(err)
			}
			// Worker history reads this table while migrating the board.
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `CREATE TABLE agents(id text PRIMARY KEY,project_id text,role text,active_turn bigint,state text)`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx, projects.Migrations(), board.Migrations(), Migrations()); err != nil {
				t.Fatal(err)
			}
			err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				for i, stmt := range []string{
					`INSERT INTO agents VALUES ('review','p','reviewer',2,'working')`,
					`INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('s','p','r',1,'Views','Without console errors. In a saved preview, the autofocus message is not counted when the direct preview works.',1,'verify',1,1,$1,'',$2)`,
					`INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('s',3,'collect','Ready',false)`,
					`INSERT INTO import_reviews(sprint_id,worker_id,submission,scope_sha256) VALUES ('s','review',3,$1)`,
					`INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES ('project:p',2,'lead','machine','folder',$1)`,
				} {
					args := map[int][]any{1: {[]string{}, make([]byte, 32)}, 3: {[]byte("scope")}, 4: {[]byte("mock")}}
					if _, err := tx.Exec(ctx, stmt, args[i]...); err != nil {
						t.Log("fixture step", i)
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			s := New(Options{Store: db})
			req := &linkv1.ReadDesignRecordRequest{ScreenId: new("home"), Clicks: []string{"button"}}
			for _, key := range []previewAttempt{{"review", 1, 2}, {"review", 2, 1}, {"lead", 2, 2}, {"review", 2, 2}, {"review", 2, 2}} {
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, []byte(`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`), false); err != nil {
					t.Fatal(err)
				}
			}
			var count int
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE outcome='changed' AND submission=3").Scan(&count)
			})
			if err != nil || count != 1 {
				t.Fatal(count, err)
			}
			req.Clicks = []string{"#add"}
			report := []byte(`{"before":{"elements":1,"text":"Add"},"completed":1,"after":{"elements":3,"text":"Account"},"changes":[true],"consoleError":true,"diagnostics":["Blocked autofocusing on a <input> element in a cross-origin subframe."],"errors":[]}`)
			for _, viewport := range []string{"desktop", "phone"} {
				req.Viewport = &viewport
				got, err := s.savePreviewObservation(ctx, previewAttempt{"review", 2, 2}, target{projectID: "p"}, req, report, false)
				if err != nil || got != "diagnostic:changed" {
					t.Fatalf("%s saved preview: %s, %v", viewport, got, err)
				}
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(DISTINCT viewport) FROM import_preview_observations WHERE outcome='diagnostic:changed' AND submission=3").Scan(&count)
			})
			if err != nil || count != 2 {
				t.Fatal(count, err)
			}
		})
	}
}

func TestPreviewOutcome(t *testing.T) {
	t.Parallel()
	const click = `{"before":{"elements":2,"text":"Open"},"completed":1,"after":{"elements":3,"text":"Dialog"},"consoleError":true,`
	const media = `{"before":{"elements":2,"media":{"kind":"canvas","pixels":"abcdef1234567890"}}}`
	const approved = "No console errors. Blocked autofocusing on a <input> element in a cross-origin subframe does not count as a console error."
	for _, tc := range []struct {
		raw    string
		clicks int
		goal   string
		image  bool
		want   string
	}{
		{click + `"changes":[true]}`, 1, "", false, "diagnostic:changed"},
		{click + `"changes":[false]}`, 1, "", false, "diagnostic:unchanged"},
		{click + `"changes":[true],"errors":["failure"]}`, 1, "", false, "failed"},
		{click + `"changes":[true],"runtimeFailure":true}`, 1, "", false, "runtime-failure"},
		{click + `"changes":[true],"diagnostics":["not ios"]}`, 1, "Without console errors", false, "diagnostic:changed"},
		{click + `"changes":[true],"diagnostics":["not ios"]}`, 1, "[console:strict]", false, "strict-console"},
		{click + `"changes":[true],"recoveredAutofocus":true}`, 1, "Without console errors. In a saved preview, blocked autofocus is not counted.", false, "diagnostic:changed"},
		{click + `"changes":[true],"recoveredAutofocus":true,"errors":["blocked request"]}`, 1, approved, false, "failed"},
		{click + `"changes":[true],"recoveredAutofocus":true,"runtimeFailure":true}`, 1, approved, false, "runtime-failure"},
		{click + `"changes":[true],"loadFailure":{"type":"script"}}`, 1, approved, false, "failed"},
		{click + `"changes":[true]}`, 2, approved, false, "failed"},
		{click + `"changes":[false]}`, 1, approved, false, "diagnostic:unchanged"},
		{click + `"changes":[true],"recoveredAutofocus":true}`, 1, approved, false, "diagnostic:changed"},
		{click + `"changes":[true],"recoveredAutofocus":true}`, 1, approved + " [console:strict]", false, "strict-console"},
		{media, 0, "", false, "needs-image"},
		{media, 0, "", true, "viewed"},
	} {
		if got := previewOutcome([]byte(tc.raw), tc.clicks, tc.goal, tc.image); got != tc.want {
			t.Errorf("%s got %s want %s", tc.raw, got, tc.want)
		}
	}
}
