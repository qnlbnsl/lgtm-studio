package mockups

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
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
		{`{"loadFailure":{"type":"script","status":502},"runtimeFailure":true}`, 0, "failed"},
		{`{"loadFailure":{"type":"script","status":404},"runtimeFailure":true}`, 0, "runtime-failure"},
		{`{"loadFailure":{"type":"document","status":0},"runtimeFailure":true,"blockedRequest":true}`, 0, "runtime-failure"},
		{`{"loadFailure":{"type":"script","status":0},"runtimeFailure":true}`, 0, "failed"},
		{`{"before":{"elements":0}}`, 0, "failed"},
		{`{"before":{"elements":2,"text":"Heading"}}`, 0, "viewed"},
		{`{"before":{"elements":2,"controls":["button Save"]}}`, 0, "interactive"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Save"},"changes":[false]}`, 1, "unchanged"},
		{`{"before":{"elements":2,"text":"Save"},"completed":2,"after":{"elements":2,"text":"Open"},"changes":[false,true]}`, 2, "unchanged"},
		{`{"before":{"elements":1,"controls":["button Preview"]},"completed":2,"after":{"elements":1,"controls":["button Preview"]},"changes":[true,true],"frames":{"blocked":[2]}}`, 2, "blocked:2:changed"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true],"errors":["broken"]}`, 1, "failed"},
		{`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`, 1, "changed"},
	} {
		if got := previewOutcome([]byte(tc.raw), tc.clicks, false); got != tc.want {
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
			if mode == "sqlite" {
				db = migrated.OpenSQLite(t, projects.Migrations())
			} else {
				db = migrated.NewStore(t, "reviewproof", projects.Migrations())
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
			write := func(sql string, args ...any) {
				t.Helper()
				if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, sql, args...)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			write(`INSERT INTO agents VALUES ('review','p','reviewer',2,'working');
 INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
 VALUES('p','repo','folder','runner','lead','Import','Goal','import','lead','main','request','source');
 INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest) VALUES('p','tip','input','scope','frozen');
 INSERT INTO import_review_workers(project_id,assignment_id,manifest,area,worker_id) VALUES('p','pages','frozen','interface','review')`)
			write(`INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record)
 VALUES ('project:p',2,'lead','machine','folder',$1)`, []byte("mock"))
			s := New(Options{Store: db})
			req := &linkv1.ReadDesignRecordRequest{ScreenId: new("home"), Clicks: []string{"button"}}
			report := []byte(`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`)
			check := func(key previewAttempt, image bool, want string) {
				t.Helper()
				got, err := s.candidateObservation(ctx, key, target{projectID: "p"}, req, "home.html", report, image)
				if err != nil || got != want {
					t.Fatalf("observation for %v was %q, want %q, error %v", key, got, want, err)
				}
			}
			for _, stale := range []previewAttempt{{"review", 1, 2}, {"review", 2, 1}, {"lead", 2, 2}} {
				check(stale, false, "")
			}
			current := previewAttempt{"review", 2, 2}
			check(current, false, "changed")
			req.Kind, req.Clicks = "preview_review", nil
			report = []byte(`{"before":{"elements":1,"text":"Ready"},"picture":{"height":950,"viewport":950,"scale":1},"audit":{"total":0,"checked":0,"changed":false}}`)
			check(current, false, "failed")
			clean := report
			report = []byte(`{"consoleError":true,"frames":{"blocked":[1]},` + string(clean[1:]))
			check(current, true, "diagnostic:blocked:1:viewed")
			report = clean
			if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var count int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_review_previews WHERE worker_id='review' AND revision=2 AND entry='home.html'").Scan(&count); err != nil {
					return err
				}
				if count != 1 {
					t.Fatalf("got %d preview observations", count)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			write("UPDATE import_review_workers SET area='guide'")
			check(current, true, "")
			write("UPDATE import_review_workers SET area='integration'")
			check(current, true, "viewed")
			write("UPDATE import_candidate_reviews SET manifest='new'")
			check(current, true, "")
			write("UPDATE import_review_workers SET manifest='new',answer='complete'")
			check(current, true, "")
		})
	}
}

func TestPreviewOutcome(t *testing.T) {
	t.Parallel()
	const click = `{"before":{"elements":2,"text":"Open"},"completed":1,"after":{"elements":3,"text":"Dialog"},"consoleError":true,`
	const media = `{"before":{"elements":2,"media":{"kind":"canvas","pixels":"abcdef1234567890"}}}`
	for _, tc := range []struct {
		raw    string
		clicks int
		image  bool
		want   string
	}{
		{click + `"changes":[true]}`, 1, false, "diagnostic:changed"},
		{click + `"changes":[false]}`, 1, false, "diagnostic:unchanged"},
		{click + `"changes":[true],"errors":["failure"]}`, 1, false, "failed"},
		{click + `"changes":[true],"runtimeFailure":true}`, 1, false, "runtime-failure"},
		{click + `"changes":[true],"diagnostics":["not ios"]}`, 1, false, "diagnostic:changed"},
		{click + `"changes":[true],"recoveredAutofocus":true}`, 1, false, "diagnostic:changed"},
		{click + `"changes":[true],"recoveredAutofocus":true,"errors":["blocked request"]}`, 1, false, "failed"},
		{click + `"changes":[true],"recoveredAutofocus":true,"runtimeFailure":true}`, 1, false, "runtime-failure"},
		{click + `"changes":[true],"loadFailure":{"type":"script"}}`, 1, false, "failed"},
		{click + `"changes":[true]}`, 2, false, "failed"},
		{media, 0, false, "needs-image"},
		{media, 0, true, "viewed"},
	} {
		if got := previewOutcome([]byte(tc.raw), tc.clicks, tc.image); got != tc.want {
			t.Errorf("%s got %s want %s", tc.raw, got, tc.want)
		}
	}
}
