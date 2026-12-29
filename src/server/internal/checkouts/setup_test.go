package checkouts

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

const (
	setupHead   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	setupLater  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	setupFile   = "1111111111111111111111111111111111111111"
	setupEdited = "2222222222222222222222222222222222222222"
)

// setupFixture is a repository whose folder f, on machine m, holds a committed setup.
type setupFixture struct {
	*fixture
	mu       sync.Mutex
	folders  map[string]*web.RepositoryInventory
	contains []string
	applied  []string
	fail     error
	// full, when present, hears of each full scan before its answer.
	full func()
}

// eachStore runs a test on both databases.
func eachStore(t *testing.T, test func(*testing.T, *setupFixture)) {
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newSetupFixture(t, migrated.NewStore(t, "setups", actions.Migrations())))
	})
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newSetupFixture(t, migrated.OpenSQLite(t, actions.Migrations())))
	})
}

func newSetupFixture(t *testing.T, db *store.Store) *setupFixture {
	machines := &fakeMachines{online: map[string]bool{"m": true, "m2": true}}
	f := &setupFixture{
		fixture: &fixture{t: t, db: db, machines: machines, files: &fileService{Service: New(db, machines, machinecalls.NewReceipts(db), nil)}},
		folders: map[string]*web.RepositoryInventory{"/shop": {
			Head: setupHead, Branch: "main", Summary: "The shop.", SetupObject: setupFile, Design: "design/app.fig",
			SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID,
		}},
	}
	for _, sql := range []string{
		`CREATE TABLE repositories(id text PRIMARY KEY,name text,main_branch text,remote text,scratch boolean DEFAULT false,removed boolean DEFAULT false)`,
		`CREATE TABLE repository_folders(id text PRIMARY KEY,repository_id text,machine_id text,resolved_path text)`,
		`CREATE TABLE projects(id text PRIMARY KEY,kind text,repository_id text,folder_id text,machine_id text,merge_target text,lead_agent_id text,
 import_status int,import_request_id text,archived boolean DEFAULT false,deleted boolean DEFAULT false)`,
		`CREATE TABLE project_merges(project_id text PRIMARY KEY,state text)`,
		`CREATE TABLE repository_imports(repository_id text PRIMARY KEY,state text,folder_id text,commit_id text NOT NULL DEFAULT '',setup_object text NOT NULL DEFAULT '')`,
		`CREATE TABLE agents(id text PRIMARY KEY,state text)`,
		`CREATE TABLE chat_read_ups(repository_id text PRIMARY KEY,body text)`,
		`INSERT INTO repositories(id,name,main_branch,remote) VALUES('r','Shop','main','')`,
		`INSERT INTO repository_folders VALUES('f','r','m','/shop')`,
	} {
		f.exec(sql)
	}
	machines.answer = func(call machineCall) (machinecalls.Result, error) {
		scan := call.req.Call.GetRepositoryScan()
		if scan == nil {
			t.Errorf("a command ran for the setup: %v", call.req.Call)
			return machinecalls.Result{}, connect.NewError(connect.CodeInternal, nil)
		}
		if !scan.SetupOnly && f.full != nil {
			f.full()
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if base := scan.ContainsCommit; base != "" && !slices.Contains(f.contains, base) {
			return refusal(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The base is missing.")(call)
		}
		inv := proto.CloneOf(f.folders[call.req.Call.CheckoutPath])
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
	}
	f.files.SetImportAssets(func(_ context.Context, _ *store.Tx, _, _, path, head, _ string, _ []string, _ []byte) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail != nil {
			return f.fail
		}
		f.applied = append(f.applied, path+" "+head[:1])
		return nil
	})
	return f
}

// finished puts the repository into the state after an import that stayed on its branch: the import
// project is complete, and the repository is ready without a commit.
func (f *setupFixture) finished() {
	f.exec(`INSERT INTO projects(id,kind,repository_id,folder_id,machine_id,merge_target,lead_agent_id,import_status,import_request_id)
 VALUES('import','import','r','f','m','main','lead',$1,'request')`, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
	f.exec("INSERT INTO repository_imports(repository_id,state,folder_id) VALUES('r','ready','f')")
}

func (f *setupFixture) read(folder string) *web.RepositorySetupResponse {
	f.t.Helper()
	got, err := f.files.RepositorySetup(f.t.Context(), connect.NewRequest(&web.RepositorySetupRequest{Checkout: folderRef(folder), SetupOnly: true}))
	if err != nil {
		f.t.Fatal(err)
	}
	return got.Msg
}

func (f *setupFixture) wantApplied(want ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.applied, want) {
		f.t.Fatalf("applied %q, want %q", f.applied, want)
	}
}

func (f *setupFixture) edit(change func(*web.RepositoryInventory)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.folders["/shop"])
}

func (f *setupFixture) text(sql string) string {
	f.t.Helper()
	var got string
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, q *store.ReadTx) error {
		return q.QueryRow(ctx, sql).Scan(&got)
	}); err != nil {
		f.t.Fatal(err)
	}
	return got
}

func TestSetupIsAppliedAfterAFinishedImport(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("INSERT INTO action_approvals VALUES('r','.github/workflows/ci.yml',$1)", strings.Repeat("a", 64))
		f.exec("INSERT INTO studio_action_triggers VALUES('id','r','f','main','old','earlier','studio:task_completed','.github/workflows/ci.yml',$1)", strings.Repeat("a", 64))
		f.edit(func(inv *web.RepositoryInventory) {
			inv.ActionTriggers = []*web.StudioActionTrigger{{Event: "studio:task_completed", Workflow: ".github/workflows/ci.yml"}}
		})
		got := f.read("f")
		if got.State != "ready" || got.Commit != setupHead || got.Summary != "The shop." || got.SetupProblem != "" {
			t.Fatal(got)
		}
		f.wantApplied("/shop a")
		if body := f.text("SELECT body FROM chat_read_ups"); body != "The shop." {
			t.Fatal(body)
		}
		// The approval of an earlier file does not cover the new one, and the new one has none.
		if len(got.ApprovedTriggers) != 1 || !got.ApprovedTriggers[0].SetupChanged {
			t.Fatal(got.ApprovedTriggers)
		}

		// Neither a second read nor a commit beside the setup applies it again or writes anything.
		feed := f.text("SELECT CAST(count(*) AS text) FROM feed")
		f.read("f")
		f.edit(func(inv *web.RepositoryInventory) { inv.Head = setupLater })
		if got := f.read("f"); got.State != "ready" || got.Commit != setupHead {
			t.Fatal(got)
		}
		f.wantApplied("/shop a")
		if now := f.text("SELECT CAST(count(*) AS text) FROM feed"); now != feed {
			t.Fatal("an unchanged setup wrote to the database", feed, now)
		}

		f.edit(func(inv *web.RepositoryInventory) { inv.SetupObject, inv.Summary = setupEdited, "The new shop." })
		if got := f.read("f"); got.Commit != setupLater || got.Summary != "The new shop." {
			t.Fatal(got)
		}
		f.wantApplied("/shop a", "/shop b")

		// A partial import that ended without a delivery leaves the applied setup in use.
		f.exec("UPDATE repository_imports SET commit_id=''")
		if got := f.read("f"); got.State != "ready" || got.Commit == "" {
			t.Fatal(got)
		}
		f.wantApplied("/shop a", "/shop b")
	})
}

func TestSetupIsAppliedWithoutAnImport(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		if got := f.read("f"); got.State != "ready" || got.Commit != setupHead {
			t.Fatal(got)
		}
		f.wantApplied("/shop a")
	})
}

func TestSetupWaitsForTheImportAndTheAgent(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("INSERT INTO projects(id,kind,repository_id,folder_id,machine_id,lead_agent_id) VALUES('own','repository','r','f','m','agent')")
		f.exec("INSERT INTO agents VALUES('agent','idle')")
		for _, wait := range []struct{ name, begin, end string }{
			{"an active import", "UPDATE projects SET import_status=1 WHERE id='import'", "UPDATE projects SET import_status=2 WHERE id='import'"},
			{"a partial import", "UPDATE projects SET import_status=3 WHERE id='import'", "UPDATE projects SET import_status=2 WHERE id='import'"},
			{"an import without a project", "UPDATE repository_imports SET state='importing'", "UPDATE repository_imports SET state='ready'"},
			{"a reviewed commit", "UPDATE repository_imports SET state='committed'", "UPDATE repository_imports SET state='ready'"},
			{"a working agent", "UPDATE agents SET state='working'", "UPDATE agents SET state='idle'"},
		} {
			f.exec(wait.begin)
			if got := f.read("f"); got.Commit != "" || got.SetupProblem != "" {
				t.Fatal(wait.name, got)
			}
			f.wantApplied()
			f.exec(wait.end)
		}
		f.read("f")
		f.wantApplied("/shop a")
	})
}

func TestSetupIsAppliedOnceByTwoReads(t *testing.T) {
	t.Parallel()
	for _, recorded := range []bool{false, true} {
		eachStore(t, func(t *testing.T, f *setupFixture) {
			if recorded {
				// A local delivery already recorded the commit, so only the setup tells the reads apart.
				f.finished()
				f.exec("UPDATE repository_imports SET commit_id=$1", setupHead)
			}
			var both sync.WaitGroup
			both.Add(2)
			f.full = func() { both.Done(); both.Wait() }
			var reads sync.WaitGroup
			for range 2 {
				reads.Go(func() {
					got, err := f.files.RepositorySetup(t.Context(), connect.NewRequest(&web.RepositorySetupRequest{Checkout: folderRef("f"), SetupOnly: true}))
					if err != nil || got.Msg.State != "ready" || got.Msg.Commit != setupHead || got.Msg.SetupProblem != "" {
						t.Error(got, err)
					}
				})
			}
			reads.Wait()
			f.wantApplied("/shop a")
		})
	}
}

func TestSetupThatFailsIsTriedAgain(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.fail = connect.NewError(connect.CodeFailedPrecondition, store.NewDomainError("The drawing is not readable."))
		if got := f.read("f"); got.State != "ready" || got.Commit != "" || got.SetupProblem != "The drawing is not readable." {
			t.Fatal(got)
		}
		if n := f.text("SELECT CAST(count(*) AS text) FROM chat_read_ups"); n != "0" {
			t.Fatal("a failure kept a part of the setup")
		}
		f.fail = nil
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Invalid, inv.SetupRead, inv.Summary = true, web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID, ""
		})
		if got := f.read("f"); got.Commit != "" || got.Inventory.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID {
			t.Fatal(got)
		}
		f.wantApplied()
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Invalid, inv.SetupRead, inv.Summary = false, web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, "The shop."
		})
		if got := f.read("f"); got.Commit != setupHead || got.SetupProblem != "" {
			t.Fatal(got)
		}
	})
}

// Two folders of a repository can hold different commits. The newer one decides, so opening them in
// turn never replaces the setup back and forth.
func TestSetupOfASecondFolder(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.read("f")
		f.exec("INSERT INTO repository_folders VALUES('f2','r','m2','/clone')")
		second := proto.CloneOf(f.folders["/shop"])
		f.folders["/clone"] = second
		if got := f.read("f2"); got.State != "ready" || got.Commit != setupHead {
			t.Fatal("the same setup was offered again", got)
		}
		second.Head, second.SetupObject = setupLater, setupEdited
		if got := f.read("f2"); got.State != "" || got.SetupProblem != "" {
			t.Fatal("an older clone changed the setup or reported a fault", got)
		}
		f.wantApplied("/shop a")
		f.contains = []string{setupHead}
		if got := f.read("f2"); got.State != "ready" || got.Commit != setupLater {
			t.Fatal(got)
		}
		f.contains = nil
		f.read("f")
		f.wantApplied("/shop a", "/clone b")
	})
}

// The setup arrives while no page is open: with a new folder, with a delivery, and while the machine
// is away or the agent works.
func TestSetupIsAppliedWithoutAPage(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		valid := f.folders["/shop"]
		f.folders["/shop"] = &web.RepositoryInventory{Head: setupLater, Branch: "main", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		f.finished()
		f.exec("INSERT INTO projects(id,kind,repository_id,folder_id,machine_id,lead_agent_id) VALUES('own','repository','r','f','m','agent')")
		f.exec("INSERT INTO agents VALUES('agent','working')")
		ctx, stop := context.WithCancel(t.Context())
		follower, err := store.StartFollower(ctx, f.db, nil)
		if err != nil {
			t.Fatal(err)
		}
		var worker sync.WaitGroup
		worker.Go(func() { f.files.RunSetups(ctx, follower, func(err error) { t.Error(err) }, 10*time.Millisecond) })
		defer func() { stop(); worker.Wait(); follower.Close() }()
		scans := func(n int) {
			t.Helper()
			deadline := time.Now().Add(20 * time.Second)
			for len(f.machines.took()) < n {
				if time.Now().After(deadline) {
					t.Fatalf("saw %d scans, want %d", len(f.machines.took()), n)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		scans(1)
		f.mu.Lock()
		f.folders["/shop"] = valid
		f.mu.Unlock()
		seen := len(f.machines.took())
		if err := f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return tx.Record(store.ChangeRef{Topic: "projects", Key: "import", Change: store.Saved})
		}); err != nil {
			t.Fatal(err)
		}
		scans(seen + 1)
		f.wantApplied()
		f.exec("UPDATE agents SET state='idle'")
		deadline := time.Now().Add(20 * time.Second)
		for f.text("SELECT setup_object FROM repository_imports") != setupFile {
			if time.Now().After(deadline) {
				t.Fatal("the setup was not applied after the agent finished")
			}
			time.Sleep(5 * time.Millisecond)
		}
		f.wantApplied("/shop a")
	})
}
