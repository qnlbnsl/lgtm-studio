package actions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestStudioDispatchTypes(t *testing.T) {
	tr := parseTriggers([]string{"pull_request:", "repository_dispatch:", "  types: ['studio:task_completed', 'other']"})
	if !tr.repositoryDispatch || tr.pullRequest == nil {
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
 CREATE TABLE projects(id text,repository_id text,folder_id text,lead_agent_id text);
 CREATE TABLE repository_folders(id text,repository_id text,machine_id text,resolved_path text);
 CREATE TABLE tasks(id text,project_id text,last_event_number int,series_id text,round int,commit text,number int,state text);
 CREATE TABLE agents(id text,branch text,machine_id text,worktree_path text);
 INSERT INTO agents VALUES('lead','project-branch','builder',NULL);
 INSERT INTO repositories VALUES('repo','main');
 INSERT INTO projects VALUES('project','repo','work','lead');
 INSERT INTO repository_folders VALUES('work','repo','builder','worktree');
 INSERT INTO repository_folders VALUES('folder','repo','machine','checkout');
 INSERT INTO tasks VALUES('task','project',1,'series',1,'2222222222222222222222222222222222222222',1,'done')`)
	p := New(Options{Store: db})
	task := func(ctx context.Context, tx *store.Tx) error { return p.TaskCompleted(ctx, tx, "task", headOne) }
	review := func(ctx context.Context, tx *store.Tx) error {
		return p.ReviewFinished(ctx, tx, "project", "series", 1)
	}
	merge := func(ctx context.Context, tx *store.Tx) error { return p.MergeFinished(ctx, tx, "project", headOne) }
	write(task)
	exec("INSERT INTO action_approvals VALUES('repo',$1,$2)", checkYml, fixtureDigest)
	for _, event := range []string{studioevents.TaskCompleted, studioevents.MergeFinished, studioevents.ReviewFinished} {
		exec(`INSERT INTO studio_action_triggers VALUES($1,'repo','folder','main',$2,$2,$1,$3,$4)`, event, headOne, checkYml, fixtureDigest)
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
	probe := &studioMachines{}
	p.SetMachines(probe)
	deliver := func() {
		t.Helper()
		if err := p.studioPass().deliverPending(ctx); err != nil {
			t.Fatal(err)
		}
	}
	deliver()
	deliver()
	exec("UPDATE tasks SET last_event_number=3")
	write(func(ctx context.Context, tx *store.Tx) error { return p.TaskCompleted(ctx, tx, "task", "") })
	checkOfflineTask(&fixture{t: t, db: db, part: p, now: time.Now().Add(time.Minute)}, "builder")
	p.SetMachines(probe)
	probe.removed = true
	exec("UPDATE tasks SET last_event_number=4")
	write(task)
	deliver()
	write(func(ctx context.Context, tx *store.Tx) error {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM studio_action_triggers WHERE event=$1", studioevents.TaskCompleted).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			t.Fatal("stale approval retained")
		}
		return nil
	})
	exec("DELETE FROM studio_action_triggers")
	exec("UPDATE tasks SET last_event_number=5")
	write(task)
	deliver()
	seen := map[string]int{}
	if err := db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, "SELECT event_name,event_payload,machine_id,checkout_path,commit FROM action_runs")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name, machine, path, commit string
			var raw []byte
			if err := rows.Scan(&name, &raw, &machine, &path, &commit); err != nil {
				return err
			}
			var payload map[string]string
			if name != "repository_dispatch" || json.Unmarshal(raw, &payload) != nil || !studioevents.Known(payload["action"]) {
				t.Fatal(name, string(raw))
			}
			if machine != "builder" || path != "worktree" {
				t.Errorf("selected %s %s instead of project folder", machine, path)
			}
			if payload["action"] == studioevents.TaskCompleted && commit == headTwo {
				seen["branch"]++
			}
			if payload["action"] == studioevents.ReviewFinished && commit != headTwo {
				t.Errorf("review used %s", commit)
			}
			seen[payload["action"]]++
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if seen["branch"] != 1 || seen[studioevents.TaskCompleted] != 2 || seen[studioevents.ReviewFinished] != 1 || seen[studioevents.MergeFinished] != 1 {
		t.Fatal(seen)
	}
	// SQLite must also accept visible expiry when no commit was ever found.
	exec(`INSERT INTO studio_action_triggers VALUES($1,'repo','folder','main',$2,$2,$1,$3,$4)`, studioevents.TaskCompleted, headOne, checkYml, fixtureDigest)
	exec("UPDATE tasks SET last_event_number=6")
	write(func(ctx context.Context, tx *store.Tx) error { return p.TaskCompleted(ctx, tx, "task", "") })
	exec("UPDATE action_triggers SET handled_at=$1", p.limits.Now().Add(-triggerHorizon))
	if err := p.expireStudio(ctx); err != nil {
		t.Fatal(err)
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		var reason string
		if err := tx.QueryRow(ctx, "SELECT reason FROM action_runs WHERE state=7 AND commit=''").Scan(&reason); err != nil {
			return err
		}
		if reason != studioLifetime {
			t.Fatal(reason)
		}
		return nil
	})
}

// The approval folder has the authoritative main ref. Only the project's
// runner has the reviewed work. The paired tests exercise actual Git reads.
type studioMachines struct{ removed bool }

func (*studioMachines) Online(string) bool { return true }
func (m *studioMachines) Call(_ context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	scan := req.Call.GetRepositoryScan()
	inv := &web.RepositoryInventory{Branch: scan.TriggerBranch}
	if machine == "builder" || machine == desk {
		inv.Head = scan.TriggerCommit
		if scan.TriggerBranch == "project-branch" {
			inv.Head = headTwo
		}
	} else if scan.TriggerBranch == "main" && m.removed {
		inv.Head, inv.SetupRead = headOne, web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
	} else if scan.TriggerBranch == "main" {
		inv.SetupRead = web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		inv.Head, inv.SetupObject = headOne, headOne
		inv.StudioWorkflows = []*web.StudioWorkflow{{Path: checkYml, WorkflowSha256: fixtureDigest}}
		for _, e := range []string{studioevents.TaskCompleted, studioevents.ReviewFinished, studioevents.MergeFinished} {
			inv.ActionTriggers = append(inv.ActionTriggers, &web.StudioActionTrigger{Event: e, Workflow: checkYml})
		}
	}
	return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
}

func TestStudioSelectsProjectWorktree(t *testing.T) {
	for _, removed := range []bool{false, true} {
		f := newFixture(t)
		ctx := t.Context()
		machines := &studioMachines{}
		f.part.SetMachines(machines)
		f.step(f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO studio_action_triggers VALUES('merge','r1','f1','main',$1,$1,$2,$3,$4)`, headOne, studioevents.MergeFinished, checkYml, fixtureDigest)
			if err != nil {
				return err
			}
			return f.part.MergeFinished(ctx, tx, "p1", merged)
		}))
		f.step(f.part.fireStudio(ctx))
		machines.removed = removed
		f.step(f.part.studioPass().dispatchStudio(ctx))
		sent := f.link.sent()
		if removed {
			if len(sent) != 0 {
				t.Fatal("a queued run reached another clone after removal")
			}
			continue
		}
		if len(sent) != 1 || sent[0].machineID != desk {
			t.Fatalf("wanted one command on the project machine, got %v", sent)
		}
		run := sent[0].command.GetRunAction()
		if run.GetCommit() != merged || run.GetCheckoutPath() != "/work/trees/lead" || !run.GetStudioSetupElsewhere() {
			t.Fatal(run)
		}
	}
}
