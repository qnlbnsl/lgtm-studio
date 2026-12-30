package board

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Install the real previous board and test schema before recording old tasks.
// A missing row alone cannot distinguish a legacy exemption from lost proof.
func TestSQLiteLegacyTaskAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before                            string
		advanceTests, exemptReview, exemptBuild bool
	}{
		{"before admissions", "", false, true, true},
		{"before indexed checks", "0006", false, true, false},
		{"already enforcing reviews", "0010", false, false, false},
		{"tests upgraded after completion but before board", "", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "evidence.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			parts := []store.Migrations{migrationsBefore(t, Migrations(), "0017")}
			if tc.before != "" {
				parts = append(parts, migrationsBefore(t, testruns.Migrations(), tc.before))
			}
			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			write := func(fn func(context.Context, *store.Tx) error) {
				t.Helper()
				if err := db.Write(ctx, fn); err != nil {
					t.Fatal(err)
				}
			}
			write(func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `CREATE TABLE projects (id text primary key,repository_id text,import_request_id text,archived boolean default false,deleted boolean default false);
CREATE TABLE agents (id text primary key,role text,state text);
CREATE TABLE repositories (id text primary key,main_branch text);
CREATE TABLE machines (id text primary key,approval text);
CREATE TABLE project_merges (project_id text,target text,merge_commit text,merged_at text,state text);
INSERT INTO projects (id,repository_id) VALUES ('p','repo');
INSERT INTO repositories VALUES ('repo','main');`)
				return err
			})
			if err := db.Migrate(ctx, parts...); err != nil {
				t.Fatal(err)
			}
			write(func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `
INSERT INTO sprints (id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
VALUES ('s','p','repo',1,'Old','Goal',1,'build',1,1,'[]','',zeroblob(32));
INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,files_changed)
VALUES ('review','p','s',1,'Review','Check',3,'[]','[]','',1,'done',false,'["a.go"]'),
       ('build','p','s',2,'Build','Build',1,'[]','[]','',1,'done',false,'["b.go"]'),
       ('later','p','s',3,'Review','Check',3,'[]','[]','',1,'queued',false,'["c.go"]')`)
				return err
			})
			// The store keeps one version per part and no upgrade times. If
			// testruns advanced independently, task history is ambiguous.
			if tc.advanceTests {
				if err := db.Migrate(ctx, parts[0], testruns.Migrations()); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Migrate(ctx, Migrations(), testruns.Migrations()); err != nil {
				t.Fatal(err)
			}
			write(func(ctx context.Context, tx *store.Tx) error {
				check := func(want string) error {
					t.Helper()
					reason, err := testEvidence(ctx, tx, workflow.Shipped().Workflow, "s")
					if err == nil && (want == "" && reason != "" || !strings.Contains(reason, want)) {
						t.Fatalf("want hold %q, got %q", want, reason)
					}
					return err
				}
				for _, task := range []struct {
					id, hold string
					exempt   bool
				}{{"review", "Task 1", tc.exemptReview}, {"build", "Task 2", tc.exemptBuild}, {"later", "Task 3", false}} {
					if _, err := tx.Exec(ctx, "UPDATE tasks SET state=CASE WHEN id=$1 THEN 'done' ELSE 'dropped' END", task.id); err != nil {
						return err
					}
					if task.exempt {
						task.hold = ""
					}
					if err := check(task.hold); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `UPDATE tasks SET state=CASE WHEN id='review' THEN 'done' ELSE 'dropped' END;
INSERT INTO test_task_runs(task_id,run_id,test_ms,wall_ms) VALUES ('review','missing',1,1)`); err != nil {
					return err
				}
				return check("Task 1")
			})
		})
	}
}

// Exercise both SQLite translations with real file names as object keys.
// These stand-ins contain only the columns read by the two property checks.
func TestSQLitePropertyDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := migrated.OpenSQLite(t)
	err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE test_statement_properties (project_id text, sprint_id text, statement_number int, source_path text, source_sha256 text, admitted_at text, run_id text);
CREATE TABLE end_result_statements (project_id text, number int, removed int, exclusion int);
CREATE TABLE test_task_runs (task_id text, run_id text, admitted_at text);
CREATE TABLE test_runs (id text, class text, state text, accepted_failures text, test_files text, selection text, logic_hashes text);
CREATE TABLE test_property_ledger (parent_id text, source_path text, source_sha256 blob, proof_state text, edit_state text);
CREATE TABLE sprints(id text,project_id text,statements text);
CREATE TABLE tasks(id text,project_id text,state text);
INSERT INTO sprints VALUES ('s','p','[1]');
INSERT INTO tasks VALUES ('task','p','done');
INSERT INTO test_statement_properties VALUES ('p','s',1,'dir/a.go','old','01','original');
INSERT INTO end_result_statements VALUES ('p',1,false,false);
INSERT INTO test_task_runs VALUES ('task','later','02');
INSERT INTO test_runs VALUES ('later','check','passed','[]','{"unit":{}}','{"Logic":["dir/a.go"]}','{}');`); err != nil {
			return err
		}
		for _, tc := range []struct {
			hashes string
			held   bool
		}{
			{`{}`, true}, {`{"dir/a.go":"old"}`, false}, {`{"dir/a.go":"new"}`, true}, {`{"dir/a.go":"deleted"}`, true}, {`{"dir/a.go":"git-deleted"}`, false},
		} {
			if _, err := tx.Exec(ctx, "UPDATE test_runs SET logic_hashes=$1", tc.hashes); err != nil {
				return err
			}
			task := taskRow{ProjectID: "p"}
			admission := checkPropertyAdmission(ctx, tx, task, &taskTestEvidence{RunID: "later"}, nil)
			if admission != nil && !strings.Contains(admission.Error(), "statement 1 is stale") {
				return admission
			}
			hold, err := propertyHold(ctx, tx, "s")
			if err != nil {
				return err
			}
			if (admission != nil) != tc.held || (hold != "") != tc.held {
				t.Fatalf("With %s, admission returned %v and sprint hold was %q", tc.hashes, admission, hold)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Upgrade a pre-index PostgreSQL sprint and exercise the real owner move.
// The old review and an otherwise identical new review have different rules.
func TestLegacyReviewAndOwnerOverride(t *testing.T) {
	t.Parallel()
	// The plans of the fixture use today's code, which writes the columns of migrations 0028 and 0031.
	const agreement, delivery, last = "0028_extras_approval.sql", "0031_delivery_problem.sql", "0016_"
	board := migrationsBefore(t, Migrations(), "0017")
	files := board.Files.(fstest.MapFS)
	var columns []byte
	for _, name := range []string{agreement, delivery} {
		data, err := fs.ReadFile(Migrations().Files, name)
		if err != nil {
			t.Fatal(err)
		}
		columns = append(append(columns, data...), '\n')
	}
	for name, file := range files {
		if strings.HasPrefix(name, last) {
			file.Data = append(append(file.Data, '\n'), columns...)
		}
	}
	f := newFixtureAt(t, workflow.Migrations(), roles.Migrations(), board, migrationsBefore(t, testruns.Migrations(), "0006"))
	old := f.plan("lead-2", "Older review").GetSprintId()
	current := f.plan("lead-2", "Current review").GetSprintId()
	f.write("Create the merge tables needed for the test migration", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE repositories ADD COLUMN main_branch text NOT NULL DEFAULT 'main';
ALTER TABLE projects ADD COLUMN archived boolean NOT NULL DEFAULT false;
CREATE TABLE project_merges(project_id text,target text,merge_commit text,merged_at timestamptz,state text)`)
		return err
	})
	done := func(sprint string) {
		f.write("Record a completed review", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,commit)
VALUES ($1,'p2',$1,1,'Review','Check',3,'{}','{}','',1,'done',false,repeat('c',40))`, sprint)
			return err
		})
	}
	done(old)
	f.write("Remove the columns that the upgrade adds", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "ALTER TABLE project_stages DROP COLUMN agreed_by_extras; ALTER TABLE project_stages DROP COLUMN delivery_problem; ALTER TABLE end_result_statements DROP COLUMN scope")
		return err
	})
	if err := f.migrate(workflow.Migrations(), roles.Migrations(), Migrations(), testruns.Migrations()); err != nil {
		t.Fatal(err)
	}
	done(current)
	move := func(sprint string, override bool) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerMoveSprint(ctx, tx, sprint, "verify", override)
		})
		return err
	}
	if err := move(old, false); err != nil {
		t.Fatal(err)
	}
	for _, override := range []bool{false, true} {
		if err := move(current, override); err == nil || !strings.Contains(err.Error(), "needs a run") {
			t.Fatalf("Owner override %t with missing current proof gave %v", override, err)
		}
	}
}
