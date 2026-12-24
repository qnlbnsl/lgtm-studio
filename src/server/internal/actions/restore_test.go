package actions

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Capture the database while one delivery is pending and another has
// already become a run. The original database must still work on restart.
func restoreFixture(t *testing.T, db *store.Store) *fixture {
	t.Helper()
	f := &fixture{t: t, db: db, link: &fakeLink{}}
	f.part = New(Options{Store: db, Commands: f.link})
	f.part.SetMachines(&studioMachines{})
	f.step(db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), Migrations()))
	f.step(f.part.ReconcileDatabase(t.Context()))
	return f
}

func (f *fixture) seedBackup() {
	f.t.Helper()
	f.deliveryExec(`CREATE TABLE repositories(id text,main_branch text,name text,remote text);
 CREATE TABLE projects(id text,repository_id text,folder_id text,lead_agent_id text);
 CREATE TABLE repository_folders(id text,repository_id text,machine_id text,resolved_path text,root_commits text,first_commit text);
 CREATE TABLE agents(id text,branch text,machine_id text,worktree_path text);
 INSERT INTO repositories VALUES('r1','main','shop','');
 INSERT INTO projects VALUES('p1','r1',NULL,'lead');
 INSERT INTO agents VALUES('lead','feature','builder','/work/lead')`)
	f.deliveryExec("INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES('f1','r1',$1,'/work/main')", laptop)
	f.deliveryExec("INSERT INTO action_approvals VALUES('r1',$1,$2)", checkYml, fixtureDigest)
	f.subscribe(studioevents.MergeFinished)
	f.deliverMerge(headOne)
	f.step(f.part.fireStudio(f.t.Context()))
	f.deliverMerge(merged)
	// An ordinary run may already have a RunAction in the outbox.
	for _, sent := range []bool{true, false} {
		id, err := store.NewID()
		f.step(err)
		f.deliveryExec(`INSERT INTO action_runs(id,repository_id,path,name,commit,branch,machine_id,checkout_path,starter,sent,workflow_sha256)
 VALUES($1,'r1',$2,'check',$3,'main',$4,'/work/main','owner',$5,$6)`, id, checkYml, headOne, desk, sent, fixtureDigest)
	}
	f.requireWaiting()
}

func (f *fixture) requireWaiting() {
	f.t.Helper()
	if f.deliveryCount(pendingCount) != 1 || f.deliveryCount("SELECT count(*) FROM action_runs WHERE state=1") != 3 {
		f.t.Fatal("the restart lost work")
	}
}

func (f *fixture) runOriginal() {
	f.t.Helper()
	f.requireWaiting()
	for _, want := range []string{headOne, merged} {
		f.step(f.part.fireStudio(f.t.Context()))
		sent := runActions(f.link.sent())
		if len(sent) == 0 || sent[len(sent)-1].Commit != want {
			f.t.Fatal("original delivery did not dispatch", want)
		}
		f.deliveryExec("UPDATE action_runs SET state=3, ended_at=clock_timestamp() WHERE id=$1", sent[len(sent)-1].RunId)
	}
}

func (f *fixture) requireRestored() {
	f.t.Helper()
	f.deliverMerge(merged)
	f.step(f.part.fireStudio(f.t.Context()))
	f.step(f.part.dispatch(f.t.Context()))
	if f.deliveryCount(pendingCount) != 0 || f.deliveryCount("SELECT count(*) FROM action_runs WHERE state<=2") != 0 || f.deliveryCount("SELECT count(*) FROM action_runs WHERE state=5 AND reason<>''") != 3 {
		f.t.Fatal("work from before the restore survived")
	}
	sent := f.link.sent()
	if len(sent) != 1 || sent[0].machineID != desk || sent[0].command.GetCancelActionRun() == nil || f.deliveryCount("SELECT count(*) FROM action_runs WHERE cancel_sent AND state=5") != 1 {
		f.t.Fatal("expected only a cancellation of the previously sent run", sent)
	}
	if f.deliveryCount("SELECT count(*) FROM action_runs WHERE state=7 AND reason='The server database was restored.' AND commit='"+merged+"'") != 1 {
		f.t.Fatal("discarded pending delivery is missing its restore reason")
	}
	f.deliverMerge(headTwo)
	f.step(f.part.fireStudio(f.t.Context()))
	if f.deliveryCount(studioCount+" AND state=1") != 1 {
		f.t.Fatal("fresh event lost after restore")
	}
}

func TestStudioSQLiteRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "studio.sqlite")
	open := func(path string) *fixture {
		db, err := store.OpenSQLite(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return restoreFixture(t, db)
	}
	f := open(path)
	f.seedBackup()
	f.db.Close()
	backup, err := os.ReadFile(path)
	f.step(err)
	copyPath := path + ".copy"
	f.step(os.WriteFile(copyPath, backup, 0600))
	f = open(path)
	f.runOriginal()
	f.db.Close()
	restored := open(copyPath)
	defer restored.db.Close()
	restored.requireRestored()
}

func TestStudioPostgresRestore(t *testing.T) {
	config := storetest.NewDatabase(t, "public")
	open := func(c *pgxpool.Config) *fixture {
		db, err := store.Open(t.Context(), c, store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		return restoreFixture(t, db)
	}
	command := func(cfg *pgxpool.Config, tool string, args ...string) *exec.Cmd {
		c := cfg.ConnConfig
		cmd := exec.CommandContext(t.Context(), tool, args...)
		cmd.Env = append(os.Environ(), "PGHOST="+c.Host, "PGPORT="+strconv.Itoa(int(c.Port)), "PGUSER="+c.User, "PGPASSWORD="+c.Password, "PGDATABASE="+c.Database, "PGSSLMODE=disable")
		return cmd
	}
	f := open(config)
	f.seedBackup()
	f.db.Close()
	dump, err := command(config, "pg_dump", "--no-owner", "--no-acl").Output()
	f.step(err)
	f = open(config)
	f.runOriginal()
	f.db.Close()
	target := storetest.NewDatabase(t, "public")
	restore := command(target, "psql", "-X", "-v", "ON_ERROR_STOP=1")
	// Newer clients emit a setting that older test servers do not have.
	restore.Stdin = bytes.NewReader(bytes.ReplaceAll(dump, []byte("SET transaction_timeout = 0;"), nil))
	f.step(restore.Run())
	restored := open(target)
	defer restored.db.Close()
	restored.requireRestored()
}

func TestStudioInPlaceRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	db, err := store.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	f := restoreFixture(t, db)
	f.seedBackup()
	registry := machines.NewRegistry()
	var machine string
	f.step(db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		m, err := registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "machine", TokenID: "token"})
		if err != nil {
			return err
		}
		machine = m.ID
		return registry.SetApproved(ctx, tx, machine, "builder")
	}))
	state := link.NewState(db, registry, link.NewHub())
	f.step(f.part.Register(state))
	// A real admission should also clear any delay already stored
	// for this machine before the connection went away.
	f.deliveryExec("UPDATE repository_folders SET machine_id=$1", machine)
	f.deliveryExec("UPDATE studio_deliveries SET attempts=9,retry_at=$1", f.part.limits.Now().Add(triggerHorizon).UnixMilli())
	announce := link.RunAnnouncement{ID: desk, FirstEventNumber: 1}
	_, err = state.BecomeCurrent(t.Context(), machine, "before", "", announce)
	f.step(err)
	f.requireWaiting()
	if f.deliveryCount(pendingCount+" WHERE retry_at=0 AND attempts=0") != 1 {
		t.Fatal("admission did not wake the pending delivery")
	}
	db.Close()
	backup, err := os.ReadFile(path)
	f.step(err)
	db, err = store.OpenSQLite(t.Context(), path)
	f.step(err)
	f = restoreFixture(t, db)
	f.runOriginal()
	f.deliveryExec("UPDATE link_machines SET event_mark=2 WHERE machine_id=$1", machine)
	db.Close()
	// Restore in place, preserving the file identifier. Only the runner
	// knows that the database has fallen behind.
	f.step(os.WriteFile(path, backup, 0600))
	db, err = store.OpenSQLite(t.Context(), path)
	f.step(err)
	defer db.Close()
	f = restoreFixture(t, db)
	f.requireWaiting()
	state = link.NewState(db, registry, link.NewHub())
	f.step(f.part.Register(state))
	announce.LastEventNumber, announce.AcknowledgedEventNumber = 2, 2
	_, err = state.BecomeCurrent(t.Context(), machine, "after", "", announce)
	f.step(err)
	f.requireRestored()
}

func TestStudioSQLiteRemount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remount.sqlite")
	open := func() *fixture {
		db, err := store.OpenSQLite(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return restoreFixture(t, db)
	}
	f := open()
	f.seedBackup()
	// Simulate the legacy key from a previous mount with a different device number.
	var id string
	f.step(f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT identity_key FROM action_database").Scan(&id)
	}))
	inode := id[strings.LastIndex(id, ":")+1:]
	f.deliveryExec("UPDATE action_database SET identity_key=$1", "999999999:"+inode)
	f.db.Close()
	f = open()
	defer f.db.Close()
	f.requireWaiting()
	if f.deliveryCount("SELECT count(*) FROM action_database WHERE identity_key LIKE '%:%'") != 0 || len(f.link.sent()) != 0 {
		t.Fatal("restart kept the mount number or sent a cancellation")
	}
	f.runOriginal()
}

func TestStudioRestoreCancelsRunningAction(t *testing.T) {
	f := newFixture(t)
	f.step(f.part.ReconcileDatabase(t.Context()))
	f.list(place{projectID: "p1"})
	old := f.run("p1", checkYml).GetId()
	f.step(f.part.dispatch(t.Context()))
	f.deliveryExec("UPDATE action_runs SET state=2 WHERE id=$1", old)
	f.deliveryExec("UPDATE action_database SET identity_key='other'")
	f.step(f.part.ReconcileDatabase(t.Context()))
	next := f.run("p1", fullPath).GetId()
	f.step(f.part.dispatch(t.Context()))
	sent := f.link.sent()
	if len(sent) != 3 || sent[1].machineID != desk || sent[1].command.GetCancelActionRun().GetRunId() != old || sent[2].command.GetRunAction().GetRunId() != next {
		t.Fatalf("expected the old run, its cancellation and the new run in order, got %v", sent)
	}
}
