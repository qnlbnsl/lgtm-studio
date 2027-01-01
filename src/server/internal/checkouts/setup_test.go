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

// The stand-ins of what a setup writes and of the imports that recorded it.
const (
	appliedColumns = `setup_stale_assets text NOT NULL DEFAULT '',setup_object text NOT NULL DEFAULT '',setup_commit text NOT NULL DEFAULT '',setup_design bigint NOT NULL DEFAULT 0,
 setup_mockups bigint NOT NULL DEFAULT 0,setup_guide text NOT NULL DEFAULT ''`
	newDesign  = "INSERT INTO design_file_revisions SELECT 'r',coalesce(max(revision),0)+1 FROM design_file_revisions"
	newMockups = "INSERT INTO mockup_revisions SELECT 'repository:r',coalesce(max(revision),0)+1 FROM mockup_revisions"
)

var recordTables = []string{
	`CREATE TABLE design_file_revisions(repository_id text,revision bigint)`,
	`CREATE TABLE mockup_revisions(scope text,revision bigint)`,
	`CREATE TABLE import_options(project_id text,verified_source text)`,
	`CREATE TABLE import_design_checkouts(project_id text,revision bigint)`,
}

// setupFixture is a repository whose folder f, on machine m, holds a committed setup.
type setupFixture struct {
	*fixture
	mu       sync.Mutex
	folders  map[string]*web.RepositoryInventory
	contains []string
	applied  []string
	// recorded is the commit of the drawing and the mockups that an earlier version applied.
	recorded string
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
 import_status int,import_session bytea,import_request_id text,archived boolean DEFAULT false,deleted boolean DEFAULT false,
 branch text,import_start_commit text,import_extras_inventory text)`,
		`CREATE TABLE project_merges(project_id text PRIMARY KEY,state text)`,
		`CREATE TABLE repository_imports(repository_id text PRIMARY KEY REFERENCES repositories(id),state text,folder_id text,commit_id text NOT NULL DEFAULT '',` + appliedColumns + `)`,
		`CREATE TABLE agents(id text PRIMARY KEY,state text,machine_id text)`,
		`CREATE TABLE machines(id text PRIMARY KEY)`,
		`INSERT INTO machines VALUES('m'),('m2')`,
		`CREATE TABLE chat_read_ups(repository_id text PRIMARY KEY,body text)`,
		recordTables[0], recordTables[1], recordTables[2], recordTables[3],
		`CREATE TABLE verified_import_results(repository_id text PRIMARY KEY,project_id text,commit_id text,applied boolean DEFAULT false)`,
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
		if base := scan.ContainsCommit; base != "" && base != f.folders[call.req.Call.CheckoutPath].Head && !slices.Contains(f.contains, base) {
			return refusal(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The base is missing.")(call)
		}
		inv := proto.CloneOf(f.folders[call.req.Call.CheckoutPath])
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
	}
	f.files.SetImportAssets(func(ctx context.Context, tx *store.Tx, repo, _, path, head, _ string, _ []string, _ []byte) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail != nil {
			return f.fail
		}
		f.applied = append(f.applied, path+" "+head[:1])
		for _, sql := range []string{newDesign, newMockups} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		return nil
	}, func(_ context.Context, _ *store.Tx, _, commit string) (design, mockups int64, err error) {
		if commit == f.recorded {
			return 1, 1, nil
		}
		return 0, 0, nil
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

		f.contains = []string{setupHead}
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
		f.exec("INSERT INTO agents VALUES('agent','idle','m')")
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
		f.exec("INSERT INTO agents VALUES('agent','working','m')")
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

// What changed after the last application is newer than the setup, so the owner decides.
func TestSetupKeepsNewerRecords(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"guide":   "UPDATE chat_read_ups SET body='Written by hand.'",
		"design":  newDesign,
		"mockups": newMockups,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachStore(t, func(t *testing.T, f *setupFixture) {
				f.read("f")
				f.exec(change)
				f.contains = []string{setupHead}
				f.edit(func(inv *web.RepositoryInventory) {
					inv.Head, inv.SetupObject, inv.Summary = setupLater, setupEdited, "The new shop."
				})
				feed, scans := f.text("SELECT CAST(count(*) AS text) FROM feed"), len(f.machines.took())
				if got := f.read("f"); got.State != "ready" || got.Commit != setupHead || got.SetupProblem != "" || !got.SavedSetupDiffers {
					t.Fatal(got)
				}
				f.wantApplied("/shop a")
				if now := f.text("SELECT CAST(count(*) AS text) FROM feed"); now != feed || len(f.machines.took()) != scans+1 {
					t.Fatal("a setup that was left to the owner wrote or scanned the sources")
				}
				if _, err := f.files.RepositorySetup(t.Context(), keyed(f.fixture, &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: "restore", Head: setupLater})); err != nil {
					t.Fatal(err)
				}
				f.wantApplied("/shop a", "/shop b")
				if got := f.read("f"); got.Commit != setupLater || got.SavedSetupDiffers {
					t.Fatal(got)
				}
			})
		})
	}
}

// An import records its drawing and its guide before it delivers the setup that holds both.
func TestSetupOfASecondImportIsApplied(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.read("f")
		f.exec(`INSERT INTO projects(id,kind,repository_id,folder_id,machine_id,merge_target,lead_agent_id,import_status,import_request_id)
 VALUES('import','import','r','f','m','main','lead',$1,'request')`, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
		source := strings.Repeat("9", 40)
		f.exec(newDesign)
		f.exec("INSERT INTO import_design_checkouts VALUES('import',2)")
		f.exec("INSERT INTO import_options VALUES('import',$1)", source)
		f.exec("UPDATE chat_read_ups SET body='The guide.'")
		f.contains = []string{setupHead}
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Head, inv.SetupObject, inv.Source, inv.RepositoryGuide = setupLater, setupEdited, source, "The guide."
		})
		if got := f.read("f"); got.Commit != setupLater || got.SavedSetupDiffers {
			t.Fatal(got)
		}
		f.wantApplied("/shop a", "/shop b")
	})
}

func TestSetupOfAnOlderBranchIsNotApplied(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.SetupObject = setupLater, setupEdited })
		f.read("f")
		// An import that ended without a delivery removes the commit, and the applied setup stays newer.
		for range 2 {
			f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.SetupObject = setupHead, setupFile })
			if got := f.read("f"); got.SetupProblem != "" || !got.SavedSetupDiffers {
				t.Fatal(got)
			}
			f.wantApplied("/shop b")
			f.exec("UPDATE repository_imports SET commit_id=''")
		}
	})
}

// The agent or the import starts between the read of the page and the write.
func TestSetupChecksTheAgentAndTheImportAgain(t *testing.T) {
	t.Parallel()
	for name, sql := range map[string][2]string{
		"agent":  {"UPDATE agents SET state='working' WHERE id='agent'", "UPDATE agents SET state='idle' WHERE id='agent'"},
		"import": {"UPDATE projects SET import_status=1 WHERE id='import'", "UPDATE projects SET import_status=2 WHERE id='import'"},
		"lead":   {"UPDATE agents SET state='starting' WHERE id='lead'", "UPDATE agents SET state='stopped' WHERE id='lead'"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachStore(t, func(t *testing.T, f *setupFixture) {
				f.finished()
				f.exec("INSERT INTO projects(id,kind,repository_id,folder_id,machine_id,lead_agent_id) VALUES('own','repository','r','f','m','agent')")
				f.exec("INSERT INTO agents VALUES('agent','idle','m'),('lead','stopped','m2')")
				var start sync.WaitGroup
				f.full = func() {
					f.full = nil
					locked := make(chan struct{})
					start.Go(func() {
						if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
							machine := "m"
							if name != "agent" {
								machine = "m2"
							}
							if _, err := tx.Exec(ctx, "SELECT id FROM machines WHERE id=$1 FOR NO KEY UPDATE", machine); err != nil {
								return err
							}
							_, err := tx.Exec(ctx, sql[0])
							close(locked)
							time.Sleep(200 * time.Millisecond)
							return err
						}); err != nil {
							t.Error(err)
						}
					})
					<-locked
				}
				if got := f.read("f"); got.Commit != "" || got.SetupProblem != "" {
					t.Error(got)
				}
				start.Wait()
				f.wantApplied()
				if n := f.text("SELECT CAST(count(*) AS text) FROM chat_read_ups"); n != "0" {
					t.Fatal("the refused setup kept a guide")
				}
				f.exec(sql[1])
				f.read("f")
				f.wantApplied("/shop a")
			})
		})
	}
}

// Before migration 48 Studio did not record which setup it applied.
func TestSetupOfAnEarlierVersion(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("UPDATE repository_imports SET commit_id=$1", setupHead)
		f.exec("INSERT INTO chat_read_ups VALUES('r','Written by hand.')")
		f.exec(newDesign)
		f.exec(newMockups)
		f.recorded = setupHead

		f.edit(func(inv *web.RepositoryInventory) { inv.Head = setupLater })
		if got := f.read("f"); !got.SavedSetupDiffers || f.text("SELECT setup_object FROM repository_imports") != "" {
			t.Fatal("a setup of another commit was adopted", got)
		}
		f.edit(func(inv *web.RepositoryInventory) { inv.Head = setupHead })
		if got := f.read("f"); got.State != "ready" || got.Commit != setupHead || got.SavedSetupDiffers || got.SetupProblem != "" {
			t.Fatal(got)
		}
		f.wantApplied()
		if got := f.text("SELECT body FROM chat_read_ups"); got != "Written by hand." {
			t.Fatal(got)
		}
		if got := f.text("SELECT setup_object FROM repository_imports"); got != setupFile {
			t.Fatal(got)
		}

		// The guide that the owner wrote before the update stays newer than every later setup.
		f.contains = []string{setupHead}
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.SetupObject = setupLater, setupEdited })
		if got := f.read("f"); !got.SavedSetupDiffers {
			t.Fatal(got)
		}
		f.wantApplied()
	})
}

// A local delivery records the commit of a setup that was never applied. Records of another origin
// leave it to the owner instead of marking it as applied.
func TestDeliveredSetupIsNotAdopted(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("UPDATE repository_imports SET commit_id=$1", setupHead)
		f.exec("INSERT INTO chat_read_ups VALUES('r','Written by hand.')")
		if got := f.read("f"); !got.SavedSetupDiffers || got.SetupProblem != "" || f.text("SELECT setup_object FROM repository_imports") != "" {
			t.Fatal(got)
		}
		// Nothing is newer than the delivery. A commit that follows it does not hide its screens.
		f.exec("UPDATE chat_read_ups SET body='The shop.'")
		f.edit(func(inv *web.RepositoryInventory) { inv.Head = setupLater })
		if got := f.read("f"); !got.SavedSetupDiffers {
			t.Fatal("a branch without the delivery was applied", got)
		}
		f.contains = []string{setupHead}
		f.read("f")
		f.wantApplied("/shop b")
	})
}

// onPostgres runs a test of two writes at once. SQLite has one writer.
func onPostgres(t *testing.T) *setupFixture {
	return newSetupFixture(t, migrated.NewStore(t, "setups", actions.Migrations()))
}

// The owner saves the guide while the write compares the records of the repository.
func TestSetupKeepsAGuideSavedDuringTheCheck(t *testing.T) {
	t.Parallel()
	for name, saved := range map[string]bool{"first guide": false, "changed guide": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := onPostgres(t)
			f.finished()
			f.exec("INSERT INTO import_options VALUES('import','source')")
			if saved {
				f.exec("INSERT INTO chat_read_ups VALUES('r','The shop.')")
			}
			// The check reads this table, so it takes long enough for a second write.
			f.exec("DROP TABLE import_design_checkouts")
			f.exec("CREATE VIEW import_design_checkouts AS SELECT CAST('import' AS text) AS project_id,CAST(0 AS bigint) AS revision FROM (SELECT pg_sleep(0.5)) slow")
			var owner sync.WaitGroup
			f.full = func() {
				f.full = nil
				owner.Go(func() {
					for f.text(`SELECT CAST(count(*) AS text) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()
 AND state='active' AND query LIKE '%import_design_checkouts%'`) == "0" {
						if t.Context().Err() != nil {
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
					f.exec("INSERT INTO chat_read_ups VALUES('r','Written by hand.') ON CONFLICT(repository_id) DO UPDATE SET body=excluded.body")
				})
			}
			f.read("f")
			owner.Wait()
			if body := f.text("SELECT body FROM chat_read_ups"); body != "Written by hand." {
				t.Fatalf("the guide of the owner is lost: %q", body)
			}
		})
	}
}

// The start of an agent locks its machine and then the repository. A setup and an import that begin at
// the same time wait for it.
func TestSetupAndAgentStartDoNotDeadlock(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"automatic", "restore", "start_import"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := onPostgres(t)
			var agent sync.WaitGroup
			f.full = func() {
				f.full = nil
				locked := make(chan struct{})
				agent.Go(func() {
					if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						_, err := tx.Exec(ctx, "SELECT id FROM machines WHERE id='m' FOR NO KEY UPDATE")
						close(locked)
						if err != nil {
							return err
						}
						// The other write has reached its first lock by then.
						time.Sleep(300 * time.Millisecond)
						_, err = tx.Exec(ctx, "SELECT id FROM repositories WHERE id='r' FOR UPDATE")
						return err
					}); err != nil {
						t.Error("the agent start failed", err)
					}
				})
				<-locked
			}
			switch name {
			case "automatic":
				if got := f.read("f"); got.Commit != setupHead || got.SetupProblem != "" {
					t.Error(got)
				}
			case "restore":
				if _, err := f.files.RepositorySetup(t.Context(), keyed(f.fixture, &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: name, Head: setupHead})); err != nil {
					t.Error(err)
				}
			case "start_import":
				f.edit(func(inv *web.RepositoryInventory) {
					inv.IsolatedSetup, inv.Summary, inv.SetupObject = true, "", ""
					inv.SetupRead = web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
				})
				f.files.SetStartImport(func(ctx context.Context, tx *store.Tx, repo, folder, machine, request, _, point string, _ *web.ImportLeadChoice, _ []string, _ bool, _ *web.ImportDiscovery) (string, error) {
					if _, err := tx.Exec(ctx, "SELECT id FROM machines WHERE id=$1 FOR NO KEY UPDATE", machine); err != nil {
						return "", err
					}
					_, err := tx.Exec(ctx, "INSERT INTO projects(id,repository_id,folder_id,import_start_commit) VALUES('new',$1,$2,$3)", repo, folder, point)
					return "new", err
				}, func(context.Context, *store.Tx, string, *string, []string, []string, string) error { return nil })
				if _, err := f.files.RepositorySetup(t.Context(), keyed(f.fixture, &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: name, Head: setupHead, ExpectedBranch: proto.String("main")})); err != nil {
					t.Error(err)
				}
			}
			agent.Wait()
		})
	}
}

// Two clones hold different commits after the applied one. The scan of the second only proved that it
// contains the applied commit, so it does not replace what the first applied meanwhile.
func TestSetupOfASlowerCloneIsNotApplied(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.read("f")
		f.exec("INSERT INTO repository_folders VALUES('f2','r','m2','/clone')")
		clone := proto.CloneOf(f.folders["/shop"])
		clone.Head, clone.SetupObject = strings.Repeat("c", 40), strings.Repeat("3", 40)
		f.folders["/clone"] = clone
		f.contains = []string{setupHead}
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.SetupObject = setupLater, setupEdited })
		f.full = func() {
			f.full = nil
			f.read("f")
		}
		if got := f.read("f2"); got.SetupProblem != "" {
			t.Error(got)
		}
		f.wantApplied("/shop a", "/shop b")
		if commit := f.text("SELECT setup_commit FROM repository_imports"); commit != setupLater {
			t.Fatal(commit)
		}
	})
}

func TestFinishedImportOnItsOwnBranch(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()

		f.exec("INSERT INTO verified_import_results(repository_id,project_id,commit_id) VALUES ('r','import',$1)", setupLater)
		f.exec("INSERT INTO import_options VALUES ('import',$1)", setupHead)
		f.exec("INSERT INTO chat_read_ups VALUES ('r','The guide.')")
		scan := f.machines.answer
		f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
			if commit := call.req.Call.GetRepositoryScan().GetSetupCommit(); commit != "" {
				if commit != setupLater || call.req.Call.CheckoutPath != "/shop" || call.req.Call.Changes {
					t.Fatalf("wrong call %v", call.req.Call)
				}
				inv := &web.RepositoryInventory{Head: commit, Source: setupHead, Summary: "Shop", RepositoryGuide: "The guide.", SetupObject: setupEdited, Design: "design/shop.fig", Screens: []string{"shop.html"}, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID}
				return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
			}
			return scan(call)
		}
		f.edit(func(inv *web.RepositoryInventory) {
			*inv = web.RepositoryInventory{Head: setupHead, Branch: "main", Changed: true, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		})
		f.exec("UPDATE projects SET import_status=3")
		f.read("f")
		f.wantApplied()
		f.exec("UPDATE projects SET import_status=2")
		for range 2 {
			got := f.read("f")
			if got.Inventory.Head != setupHead || got.Inventory.Branch != "main" || !got.Inventory.Changed || got.Commit != "" || got.SetupProblem != "" {
				t.Fatal(got)
			}
			f.wantApplied("/shop b")
		}
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Head, inv.Summary, inv.SetupObject, inv.Source, inv.RepositoryGuide = setupFile, "Shop", setupEdited, setupHead, "The guide."
			inv.Design = "design/shop.fig"
			inv.SetupRead = web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		})
		f.read("f")
		f.wantApplied("/shop b", "/shop 1")
	})
}

func TestSetupRechecksAssetsWhenTheSetupFileIsUnchanged(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.read("f")
		f.contains = []string{setupHead}
		f.files.SetImportDefinitions(func(context.Context, string, string, string, string) (uint32, []string, error) {
			t.Error("a preview change restaged the repository definitions")
			return 0, nil, nil
		})
		f.files.SetRegisterTests(func(context.Context, *store.Tx, string, string) error {
			t.Error("a preview change registered tests")
			return nil
		})
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Head, inv.StaleAssets = setupLater, setupEdited
			inv.TestDefinition = proto.String("changed")
		})
		f.read("f")
		f.read("f")
		f.wantApplied("/shop a", "/shop b")
		f.contains = append(f.contains, setupLater)
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.StaleAssets = setupFile, "" })
		f.read("f")
		f.wantApplied("/shop a", "/shop b", "/shop 1")
	})
}

func TestSameSetupKeepsTheBranchResult(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.read("f")
		f.exec("UPDATE repository_imports SET commit_id=''")
		f.exec("INSERT INTO verified_import_results VALUES('r','import',$1,false)", setupLater)
		f.exec("INSERT INTO import_options VALUES('import',$1)", setupHead)
		scan := f.machines.answer
		f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
			if call.req.Call.GetRepositoryScan().GetSetupCommit() != "" {
				inv := proto.CloneOf(f.folders["/shop"])
				inv.Head, inv.Source, inv.SetupObject = setupLater, setupHead, setupEdited
				return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
			}
			return scan(call)
		}
		f.read("f")
		f.wantApplied("/shop a", "/shop b")
		f.contains = []string{setupHead}
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.StaleAssets = setupFile, "style" })
		if f.read("f").SavedSetupDiffers {
			t.Error("offered the old setup")
		}
		f.wantApplied("/shop a", "/shop b")
	})
}

func TestSameSetupReturnsFromFeatureBranch(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.read("f")
		f.contains = []string{setupHead}
		f.exec("INSERT INTO repository_folders VALUES('f2','r','m2','/clone')")
		second := proto.CloneOf(f.folders["/shop"])
		second.Head, second.StaleAssets = setupLater, "style"
		f.folders["/clone"] = second
		f.read("f2")
		f.wantApplied("/shop a")
		f.edit(func(inv *web.RepositoryInventory) {
			inv.Head, inv.Branch, inv.StaleAssets = setupLater, "feature", "style"
		})
		if got := f.read("f"); got.Commit != setupHead || got.SavedSetupDiffers || f.text("SELECT setup_commit FROM repository_imports") != setupHead {
			t.Error(got)
		}
		f.wantApplied("/shop a", "/shop b")
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.Branch, inv.StaleAssets = setupHead, "main", "" })
		if f.read("f").SavedSetupDiffers {
			t.Error("offered the same setup")
		}
		f.wantApplied("/shop a", "/shop b", "/shop a")
		f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.SetupObject = setupFile, setupEdited })
		if f.read("f").SavedSetupDiffers {
			t.Error("blocked the next import")
		}
		f.wantApplied("/shop a", "/shop b", "/shop a", "/shop 1")
	})
}

func TestSameSetupKeepsNewWorkAndApprovals(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{"drawing": newDesign, "mockups": newMockups} {
		t.Run(name, func(t *testing.T) {
			eachStore(t, func(t *testing.T, f *setupFixture) {
				f.read("f")
				f.exec(change)
				f.exec("INSERT INTO action_approvals VALUES('r','.github/workflows/ci.yml',$1)", strings.Repeat("a", 64))
				f.exec("INSERT INTO studio_action_triggers VALUES('id','r','f','main','old','earlier','studio:task_completed','.github/workflows/ci.yml',$1)", strings.Repeat("a", 64))
				f.edit(func(inv *web.RepositoryInventory) { inv.Head, inv.StaleAssets = setupLater, "style" })
				if f.read("f").SavedSetupDiffers {
					t.Error("offered the old setup")
				}
				if _, err := f.files.RepositorySetup(t.Context(), keyed(f.fixture, &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: "restore", Head: setupLater})); err != nil {
					t.Fatal(err)
				}
				if f.text("SELECT CAST(count(*) AS text) FROM studio_action_triggers") != "1" {
					t.Error("lost trigger")
				}
				f.wantApplied("/shop a")
			})
		})
	}
}

func TestBranchResultScannedOnce(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"missing", "refused", "newer work", "newer guide", "invalid assets"} {
		t.Run(reason, func(t *testing.T) {
			eachStore(t, func(t *testing.T, f *setupFixture) {
				f.finished()
				f.exec("INSERT INTO verified_import_results VALUES('r','import',$1,false)", setupLater)
				f.exec("INSERT INTO import_options VALUES('import',$1)", setupHead)
				switch reason {
				case "newer work":
					f.exec(newMockups)
				case "newer guide":
					f.exec("INSERT INTO chat_read_ups VALUES('r','An edit.')")
				case "invalid assets":
					f.fail = connect.NewError(connect.CodeInvalidArgument, nil)
				}
				f.edit(func(inv *web.RepositoryInventory) {
					inv.SetupObject, inv.Summary = "", ""
					inv.SetupRead = web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
				})
				scan, count := f.machines.answer, 0
				f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
					if call.req.Call.GetRepositoryScan().GetSetupCommit() == "" {
						return scan(call)
					}
					count++
					if reason == "missing" {
						return refusal(link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "Missing commit.")(call)
					}
					if reason == "refused" {
						return refusal(link.CallErrorKind_CALL_ERROR_KIND_READ_ONLY, "Refused.")(call)
					}
					inv := &web.RepositoryInventory{Head: setupLater, Source: setupHead, SetupObject: setupEdited, Summary: "Shop", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID}
					return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
				}
				f.read("f")
				if got := f.read("f"); got.SetupProblem != "" || count != 1 {
					t.Fatal(count, got)
				}
				f.wantApplied()
			})
		})
	}
}

func TestBranchResultWithOnlyDeliveryLeft(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("INSERT INTO verified_import_results VALUES('r','import',$1,false)", setupLater)
		f.exec("INSERT INTO import_options VALUES('import',$1)", setupHead)
		f.edit(func(inv *web.RepositoryInventory) {
			*inv = web.RepositoryInventory{Head: setupHead, Branch: "main", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		})
		save := func(left *link.ImportRemainder) {
			data, err := proto.Marshal(&link.ImportSession{Archived: true, Remaining: left, Report: "The work was reviewed."})
			if err != nil {
				t.Fatal(err)
			}
			f.exec("UPDATE projects SET import_status=3,import_session=$1 WHERE id='import'", data)
		}
		folders := func() []setupFolder {
			got, err := f.files.setupFolders(t.Context(), store.FeedRow{ChangeRef: store.ChangeRef{Topic: "projects", Key: "import"}})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		scan, count := f.machines.answer, 0
		f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
			if call.req.Call.GetRepositoryScan().GetSetupCommit() == "" {
				return scan(call)
			}
			count++
			inv := &web.RepositoryInventory{Head: setupLater, Source: setupHead, SetupObject: setupEdited, Summary: "Shop", Screens: []string{"shop.html"}, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
		}
		for _, left := range []*link.ImportRemainder{{}, {Delivery: true, Architecture: true}, {Delivery: true, MissingScreenCount: 1}, {Delivery: true, Cells: []*web.ImportExtraChoice{{Component: "web"}}}, {Delivery: true, Revision: setupHead}} {
			save(left)
			f.read("f")
			if count != 0 || len(folders()) != 0 {
				t.Fatal("unfinished work was published", left)
			}
		}
		save(&link.ImportRemainder{Delivery: true})
		got := folders()
		if len(got) != 1 || got[0].id != "f" {
			t.Fatal("no background scan", got)
		}
		f.files.setupMustWait(t.Context(), got[0])
		f.wantApplied("/shop b")
		if out := f.read("f"); out.ResumableImportProjectId != "import" || out.Commit != "" || out.SetupProblem != "" || count != 1 || f.text("SELECT CAST(import_status AS text) FROM projects") != "3" {
			t.Fatal(count, out)
		}
	})
}

func TestUnreadableBranchResultRetries(t *testing.T) {
	t.Parallel()
	eachStore(t, func(t *testing.T, f *setupFixture) {
		f.finished()
		f.exec("INSERT INTO verified_import_results VALUES('r','import',$1,false)", setupLater)
		f.exec("INSERT INTO import_options VALUES('import',$1)", setupHead)
		f.edit(func(inv *web.RepositoryInventory) {
			*inv = web.RepositoryInventory{Head: setupHead, Branch: "main", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		})
		scan, count := f.machines.answer, 0
		f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
			if call.req.Call.GetRepositoryScan().GetSetupCommit() == "" {
				return scan(call)
			}
			count++
			inv := &web.RepositoryInventory{Head: setupLater, Invalid: true, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE}
			if count > 1 {
				inv = &web.RepositoryInventory{Head: setupLater, Source: setupHead, SetupObject: setupEdited, Summary: "Shop", Screens: []string{"shop.html"}, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID}
			}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
		}
		f.read("f")
		f.wantApplied()
		f.read("f")
		f.wantApplied("/shop b")
	})
}
