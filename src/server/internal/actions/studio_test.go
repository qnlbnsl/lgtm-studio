package actions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestStudioDispatchTypes(t *testing.T) {
	tr := parseTriggers([]string{"pull_request:", "repository_dispatch:", "  types: ['studio:task_completed', 'other']"})
	if !tr.repositoryDispatch || tr.pullRequest == nil || !slices.Equal(tr.repositoryTypes, []string{studioevents.TaskCompleted, "other"}) {
		t.Fatal(tr)
	}
}

func TestSQLiteStudioEvents(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "studio.sqlite")
	open := func() *store.Store {
		db, err := store.OpenSQLite(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Migrate(ctx, Migrations()); err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	defer func() { db.Close() }()
	write := func(do func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(ctx, do); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
	}
	exec(`CREATE TABLE repositories(id text,main_branch text);
 CREATE TABLE projects(id text,repository_id text);
 CREATE TABLE repository_folders(id text,repository_id text,machine_id text,resolved_path text);
 CREATE TABLE tasks(id text,project_id text,last_event_number int);
 INSERT INTO repositories VALUES('repo','main');
 INSERT INTO projects VALUES('project','repo');
 INSERT INTO repository_folders VALUES('folder','repo','machine','checkout');
 INSERT INTO tasks VALUES('task','project',1)`)
	p := New(Options{Store: db})
	task := func(ctx context.Context, tx *store.Tx) error { return p.TaskCompleted(ctx, tx, "task", headOne) }
	review := func(ctx context.Context, tx *store.Tx) error {
		return p.ReviewFinished(ctx, tx, "project", "series", 1)
	}
	merge := func(ctx context.Context, tx *store.Tx) error { return p.MergeFinished(ctx, tx, "project", headOne) }
	write(task)
	exec("INSERT INTO action_approvals VALUES('repo',$1,$2)", checkYml, fixtureDigest)
	for _, event := range []string{studioevents.TaskCompleted, studioevents.MergeFinished, studioevents.ReviewFinished} {
		exec(`INSERT INTO studio_action_triggers VALUES($1,'repo','folder','main',$2,'setup',$1,$3,$4)`, event, headOne, checkYml, fixtureDigest)
	}
	write(task) // No replay after approval.
	exec("UPDATE tasks SET last_event_number=2")
	write(task)
	write(review)
	write(merge)
	db.Close()
	db = open()
	p = New(Options{Store: db})
	write(task)
	write(review)
	write(merge)
	exec("DELETE FROM studio_action_triggers")
	exec("UPDATE tasks SET last_event_number=3")
	write(task)
	seen := map[string]int{}
	if err := db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, "SELECT event_name,event_payload FROM action_runs")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var raw []byte
			if err := rows.Scan(&name, &raw); err != nil {
				return err
			}
			var payload map[string]string
			if name != "repository_dispatch" || json.Unmarshal(raw, &payload) != nil || !studioevents.Known(payload["action"]) {
				t.Fatal(name, string(raw))
			}
			seen[payload["action"]]++
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if seen[studioevents.TaskCompleted] != 1 || seen[studioevents.ReviewFinished] != 1 || seen[studioevents.MergeFinished] != 1 {
		t.Fatal(seen)
	}
}
