package mockups

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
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
			err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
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
			proof := []byte(`{"site/login.html":"02c0ca780f590ac72f287561087a9b05913d1093"}`)
			for _, key := range []previewAttempt{{"review", 1, 2}, {"review", 2, 1}, {"lead", 2, 2}, {"review", 2, 2}, {"review", 2, 2}} {
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, []byte(`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`), false, proof); err != nil {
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

			key := previewAttempt{"review", 2, 2}
			reportOk := []byte(`{"before":{"elements":2,"text":"Save"},"completed":1,"after":{"elements":2,"text":"Saved"},"changes":[true]}`)
			for _, styled := range []bool{false, true, false} {
				req.ColorScheme = nil
				if styled {
					req.ColorScheme = new("dark")
				}
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, reportOk, false, proof); err != nil {
					t.Fatal(err)
				}
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(DISTINCT styled) FROM import_preview_observations WHERE outcome='changed' AND input_files=$1", proof).Scan(&count)
			})
			if err != nil || count != 2 {
				t.Fatal("theme check erased standard inputs", count, err)
			}
			// A different trace of the same action must keep exact matching.
			for _, index := range []string{"0", "1"} {
				traced := []byte(`{"Files":{"a.messages.mjs":"02c0ca780f590ac72f287561087a9b05913d1093"},"Catalogs":{"a.messages.mjs":{"Indices":[` + index + `],"Digest":"` + strings.Repeat("a", 64) + `"}}}`)
				other := &linkv1.ReadDesignRecordRequest{ScreenId: new("other"), Clicks: []string{"button"}}
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, other, reportOk, false, traced); err != nil {
					t.Fatal(err)
				}
			}
			err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				var got []byte
				if err := tx.QueryRow(ctx, "SELECT input_files FROM import_preview_observations WHERE target='screen:other'").Scan(&got); err != nil {
					return err
				}
				if string(got) != `{"a.messages.mjs":"02c0ca780f590ac72f287561087a9b05913d1093"}` {
					t.Fatalf("lost exact fallback %s", got)
				}
				_, err := tx.Exec(ctx, "DELETE FROM import_preview_observations WHERE target='screen:other'")
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			// Do not let the last of two successful observations of the same
			// action erase an earlier dependency.
			for _, inputs := range [][]byte{[]byte(`{"other.js":"02c0ca780f590ac72f287561087a9b05913d1093"}`), proof} {
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, reportOk, false, inputs); err != nil {
					t.Fatal(err)
				}
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE styled=0 AND input_files IS NULL").Scan(&count)
			})
			if err != nil || count != 1 {
				t.Fatal("conflicting repeated observations", count, err)
			}
			transient := []byte(`{"loadFailure":{"type":"script","status":502},"runtimeFailure":true}`)
			for _, raw := range [][]byte{transient, reportOk} {
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, raw, false, proof); err != nil {
					t.Fatal(err)
				}
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE outcome='changed'").Scan(&count)
			})
			if err != nil || count != 2 {
				t.Errorf("a transient load failure became permanent: %d %v", count, err)
			}
			for _, tc := range []struct {
				key    previewAttempt
				report []byte
				keep   int
			}{
				{previewAttempt{"review", 1, 2}, transient, 1},
				{previewAttempt{"review", 2, 1}, reportOk, 1},
				{previewAttempt{"review", 2, 1}, transient, 0},
				{key, []byte(`{"before":{"elements":1,"text":"Save"},"completed":1,"after":{"elements":1,"text":"Save"},"changes":[false],"consoleError":true,"frames":{"blocked":[3]}}`), 0},
			} {
				if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, "INSERT INTO import_preview_passes(sprint_id,evidence) VALUES ('s',$1) ON CONFLICT(sprint_id) DO UPDATE SET evidence=excluded.evidence", proof)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := s.savePreviewObservation(ctx, tc.key, target{projectID: "p"}, req, tc.report, false, nil); err != nil {
					t.Fatal(err)
				}
				err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
					return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_passes").Scan(&count)
				})
				if err != nil || count != tc.keep {
					t.Errorf("baseline retained for wrong turn or revision: key %v, rows %d, expected %d, err %v", tc.key, count, tc.keep, err)
				}
			}
			if t.Failed() {
				return
			}
			listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
			defer listener.Close()
			browser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"loadFailure":{"type":"script","status":502}}`))
			}))
			defer browser.Close()
			inspection := New(Options{Store: db, Display: listener, ReviewBrowserURL: browser.URL})
			saved := mockRevision{reviewing: true, number: 2, record: &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40)}}
			for _, styled := range []bool{true, false} {
				req.ColorScheme = nil
				if styled {
					req.ColorScheme = new("dark")
				}
				if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, "INSERT INTO import_preview_passes(sprint_id,evidence) VALUES ('s',$1)", proof)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				response, err := inspection.inspectSavedPreview(ctx, key, target{projectID: "p"}, req, "site/login.html", saved)
				if err != nil || !strings.Contains(response.GetRefusal().GetSentence(), "502") {
					t.Fatal(response, err)
				}
				err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
					return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE outcome='failed' AND revision=2 AND input_files IS NULL AND submission=3 AND NOT EXISTS(SELECT 1 FROM import_preview_passes)").Scan(&count)
				})
				if err != nil || styled && count != 1 || !styled && count != 2 {
					t.Fatal("a previous success masked a failed load", count, err)
				}
			}
			// A late error remains bound to the original revision. It must
			// still be visible if a peer changed only unrelated screens.
			if _, err := s.savePreviewObservation(ctx, previewAttempt{"review", 2, 1}, target{projectID: "p"}, req, []byte(`{"runtimeFailure":true}`), false, nil); err != nil {
				t.Fatal(err)
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE revision=1 AND outcome='runtime-failure' AND input_files IS NULL").Scan(&count)
			})
			if err != nil || count != 1 {
				t.Fatal("late failure was lost", count, err)
			}
			req.Clicks = []string{"#missing"}
			for _, raw := range [][]byte{[]byte(`{"loadFailure":{"type":"script","status":404},"runtimeFailure":true}`), reportOk} {
				if _, err := s.savePreviewObservation(ctx, key, target{projectID: "p"}, req, raw, false, proof); err != nil {
					t.Fatal(err)
				}
			}
			err = db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_preview_observations WHERE revision=2 AND outcome='runtime-failure' AND input_files IS NULL").Scan(&count)
			})
			if err != nil || count != 1 {
				t.Fatal("a later success erased a runtime error", count, err)
			}
			req.Clicks = []string{"#add"}
			report := []byte(`{"before":{"elements":1,"text":"Add"},"completed":1,"after":{"elements":3,"text":"Account"},"changes":[true],"consoleError":true,"diagnostics":["Blocked autofocusing on a <input> element in a cross-origin subframe."],"errors":[]}`)
			for _, viewport := range []string{"desktop", "phone"} {
				req.Viewport = &viewport
				got, err := s.savePreviewObservation(ctx, previewAttempt{"review", 2, 2}, target{projectID: "p"}, req, report, false, nil)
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
			sweep := &linkv1.ReadDesignRecordRequest{Kind: "preview_review", ScreenId: new("sweep"), Screenshot: true}
			tgt := target{projectID: "p"}
			if _, err := s.savePreviewObservation(ctx, key, tgt, sweep, nil, false, nil); err != nil {
				t.Fatal(err)
			}
			const partial = `{"picture":{"height":1800,"viewport":950,"scale":1,"next":855},"before":{"elements":3,"text":"Menu"}}`
			if got, err := s.savePreviewObservation(ctx, key, tgt, sweep, []byte(partial), true, proof); err != nil || got != "viewed" {
				t.Fatal(got, err)
			}
			checkSweep := func(want int) {
				t.Helper()
				var n, blocked int
				err := db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
					return q.QueryRow(ctx, "SELECT (SELECT count(*) FROM import_preview_observations WHERE action_sha256=$1),browser_blocked FROM import_reviews WHERE worker_id='review'", board.SweepAction()).Scan(&n, &blocked)
				})
				if err != nil || n != want || blocked != 0 {
					t.Fatal("unexpected completed sweeps or browser hold", n, want, blocked, err)
				}
			}
			checkSweep(0)
			sweep.Cursor = new(`{"Scroll":855}`)
			const last = `{"picture":{"height":1800,"viewport":950,"scale":1,"scroll":850},"before":{"elements":3,"text":"Menu"},"audit":{"total":1,"checked":1,"changed":true,"controls":["Save"]}}`
			if got, err := s.savePreviewObservation(ctx, previewAttempt{"review", 2, 1}, tgt, sweep, []byte(last), true, proof); err != nil || got != "" {
				t.Fatal("late sweep appeared to be recorded", got, err)
			}
			checkSweep(0)
			if got, err := s.savePreviewObservation(ctx, key, tgt, sweep, []byte(last), true, proof); err != nil || got != "interactive" {
				t.Fatal(got, err)
			}
			checkSweep(1)
			if _, err := s.savePreviewObservation(ctx, key, tgt, req, nil, false, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := s.savePreviewObservation(ctx, key, tgt, req, reportOk, false, proof); err != nil {
				t.Fatal(err)
			}
			checkSweep(1)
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
