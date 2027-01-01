package checkouts

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestImportReplacementBranch(t *testing.T) {
	t.Parallel()
	for _, tip := range []string{strings.Repeat("a", 40), strings.Repeat("b", 40)} {
		db := migrated.OpenSQLite(t)
		f := &fixture{t: t, db: db, files: &fileService{Service: New(db, nil, nil, nil)}}
		f.exec(`CREATE TABLE projects (id text, repository_id text,kind text,archived boolean,deleted boolean DEFAULT false,import_status integer DEFAULT 1,branch text,folder_id text,import_start_commit text,import_extras_inventory text,lead_agent_id text,import_request_id text);
CREATE TABLE machines (id text); CREATE TABLE repositories (id text); CREATE TABLE agents (id text,machine_id text);
CREATE TABLE repository_imports (repository_id text PRIMARY KEY, folder_id text, state text, commit_id text DEFAULT '', setup_object text NOT NULL DEFAULT '')`)
		head := strings.Repeat("a", 40)
		inv := &web.RepositoryInventory{Head: head, Branch: "main", IsolatedSetup: true, ImportTip: tip, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		f.files.SetStartImport(func(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, point string, _ *web.ImportLeadChoice, _ []string, replacement bool, _ *web.ImportDiscovery) (string, error) {
			if !replacement || point != head || branch != "main" {
				t.Fatalf("wrong replacement %t %s %s", replacement, branch, point)
			}
			_, err := tx.Exec(ctx, "INSERT INTO projects(id,repository_id,kind,archived,folder_id,import_start_commit) VALUES('replacement',$1,'import',false,$2,$3)", repo, folder, point)
			return "replacement", err
		}, func(context.Context, *store.Tx, string, *string, []string, []string, string) error { return nil })
		msg := &web.RepositorySetupRequest{Checkout: folderRef("f1"), Head: head, ExpectedBranch: proto.String("main"), Action: "start_import"}
		var state, source, delivered string
		start := func() (*connect.Response[web.RepositorySetupResponse], error) {
			return f.files.directSetup(t.Context(), "r1", source, "request", msg, &web.RepositorySetupResponse{DirectImport: true, MainCheckout: true, Inventory: inv, State: state, Commit: delivered}, nil)
		}
		if _, err := start(); connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Fatalf("Unexpected result for an unrelated branch: %v", err)
		}
		status := web.ImportStatus_IMPORT_STATUS_COMPLETE
		if tip == head {
			status = web.ImportStatus_IMPORT_STATUS_IN_PROGRESS
		} else {
			source, state = "f1", "ready"
			delivered = tip
			f.exec("INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES('r1','f1','ready',$1)", tip)
			inv.Changed = true
			if _, err := start(); err == nil {
				t.Fatal("dirty checkout allowed a reset")
			}
			inv.Changed = false
		}
		f.exec("INSERT INTO projects(repository_id,kind,archived,branch,import_status) VALUES('r1','import',$1,'lgtm-studio-import',$2)", tip == head, int32(status))
		result, err := start()
		if err != nil || result.Msg.ActiveImportProjectId != "replacement" {
			t.Fatal(result, err)
		}
	}
}

func TestImportOnSecondCheckout(t *testing.T) {
	t.Parallel()
	const other = "0190a000-0000-7000-8000-0000000000bb"
	for _, action := range []string{"restore", "start_import"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			if err := f.db.Migrate(t.Context(), actions.Migrations()); err != nil {
				t.Fatal(err)
			}
			f.exec(`ALTER TABLE repositories ADD COLUMN remote text DEFAULT 'https://github.com/team/shop.git';
ALTER TABLE projects ADD COLUMN import_request_id text, ADD COLUMN import_status integer DEFAULT 1, ADD COLUMN import_start_commit text, ADD COLUMN import_extras_inventory text;
CREATE TABLE repository_imports (repository_id text PRIMARY KEY, folder_id text, state text, commit_id text DEFAULT '', ` + appliedColumns + `);` + strings.Join(recordTables, ";") + `;
CREATE TABLE import_github_delivery (project_id text,repository text,base_commit text,base_branch text,previous_basic text);
CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY,body text);
INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES ('r1','f1','importing','old')`)
			f.exec(`INSERT INTO repository_folders VALUES ('f2','r1',$1,'/other/shop')`, other)
			f.machines.online[other] = true
			ctx := t.Context()
			head, source := strings.Repeat("a", 40), strings.Repeat("b", 40)
			inv := &web.RepositoryInventory{Head: head, Source: source, Branch: "main", TargetedImport: true, IsolatedSetup: true, Summary: "Current setup", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, ImportGithubRepository: "team/shop", Design: "design/app.fig"}
			f.machines.answer = reply(&link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}})
			var starts, restores int
			f.files.SetStartImport(func(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, point string, _ *web.ImportLeadChoice, parts []string, replacement bool, _ *web.ImportDiscovery) (string, error) {
				starts++
				if repo != "r1" || folder != "f2" || machine != other || branch != "main" || point != head || len(parts) != 1 || parts[0] != "interface" {
					t.Fatal("wrong import target")
				}
				_, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,import_start_commit) VALUES('update',$1,$2,$3,'new-lead','Update',$4)`, repo, folder, machine, point)
				return "update", err
			}, func(_ context.Context, _ *store.Tx, _ string, _ *string, _, _ []string, previous string) error {
				if previous != source {
					t.Fatal("wrong setup source")
				}
				return nil
			})
			f.files.SetImportAssets(func(_ context.Context, _ *store.Tx, repo, machine, path, tip, design string, _ []string, _ []byte) error {
				restores++
				if repo != "r1" || machine != other || path != "/other/shop" || tip != head || design != inv.Design {
					t.Fatal("restored assets from the wrong checkout")
				}
				return nil
			}, nil)
			m := &web.RepositorySetupRequest{Checkout: folderRef("f2"), Head: head, ExpectedBranch: proto.String("main"), Action: action}
			if action == "start_import" {
				m.ImportParts = []string{"interface"}
				m.ExpectedImportRepository = "team/shop"
			}
			run := func(want connect.Code) *web.RepositorySetupResponse {
				t.Helper()
				result, err := f.files.RepositorySetup(ctx, keyed(f, m))
				if err != nil {
					if want == 0 || connect.CodeOf(err) != want {
						t.Fatalf("wanted %v, got %v", want, err)
					}
					return nil
				}
				if want != 0 {
					t.Fatalf("unexpected success: %v", result.Msg)
				}
				return result.Msg
			}
			run(connect.CodeFailedPrecondition)
			f.exec("UPDATE repository_imports SET state='ready'")
			f.exec("UPDATE projects SET import_request_id='active'")
			run(connect.CodeFailedPrecondition)
			f.exec("UPDATE projects SET import_status=$1", int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
			check, err := f.files.RepositorySetup(ctx, connect.NewRequest(&web.RepositorySetupRequest{Checkout: folderRef("f2")}))
			if err != nil || check.Msg.Commit != "" || check.Msg.State != "" || check.Msg.Inventory.Summary != inv.Summary {
				t.Fatal("new checkout did not offer setup", check, err)
			}
			m.Head = source
			run(connect.CodeFailedPrecondition)
			m.Head = head
			if action == "start_import" {
				m.ExpectedImportRepository = "other/shop"
				run(connect.CodeAborted)
				m.ExpectedImportRepository = "team/shop"
			}
			if starts != 0 || restores != 0 {
				t.Fatal("started without valid checks")
			}
			got := run(0)
			if action == "start_import" && (starts != 1 || got.ActiveImportProjectId != "update") || action == "restore" && (restores != 1 || got.Commit != head) {
				t.Fatal(got)
			}
			if action == "start_import" {
				var saved string
				err = f.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, `SELECT import_extras_inventory::json->>'head' FROM projects WHERE id='update' AND folder_id='f2'`).Scan(&saved)
				})
				if err != nil || saved != head {
					t.Fatal("missing starting inventory", saved, err)
				}
			}
			var folder, state string
			err = f.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, "SELECT folder_id,state FROM repository_imports WHERE repository_id='r1'").Scan(&folder, &state)
			})
			if err != nil || folder != "f2" || state != got.State {
				t.Fatal(folder, state, err)
			}
			for _, call := range f.machines.took() {
				if call.machineID != other || call.req.Call.GetCheckoutPath() != "/other/shop" {
					t.Fatal("scanned the wrong checkout")
				}
			}
		})
	}
}

type restartCalls struct {
	*fakeMachines
	restarted int
}

func (r *restartCalls) CallID(context.Context, http.Header, string, proto.Message) (string, error) {
	return "request", nil
}
func (r *restartCalls) ResumeImportLead(_ context.Context, _ *store.Tx, repo, folder, machineID, branch string) (string, error) {
	if repo != "r" || folder != "f" || machineID != "m" || branch != "main" {
		return "", setupChanged()
	}
	r.restarted++
	return "p", nil
}

func TestSQLiteRestartImportFromRepository(t *testing.T) {
	ctx := t.Context()
	db := migrated.OpenSQLite(t, actions.Migrations())
	calls := &restartCalls{fakeMachines: &fakeMachines{}}
	f := &fixture{t: t, db: db, files: &fileService{Service: New(db, calls, calls, calls)}}
	f.exec(`CREATE TABLE repositories(id text,name text,main_branch text,remote text,scratch boolean DEFAULT false);
    CREATE TABLE repository_folders(id text,repository_id text,machine_id text,resolved_path text);
    CREATE TABLE projects(id text,kind text,repository_id text,folder_id text,machine_id text,merge_target text,lead_agent_id text,
        import_status int,import_request_id text,archived boolean,deleted boolean);
    CREATE TABLE repository_imports(repository_id text,state text,folder_id text,commit_id text,` + appliedColumns + `);
    CREATE TABLE agents(id text,state text);
    CREATE TABLE chat_read_ups(repository_id text,body text);
    INSERT INTO repositories VALUES('r','Shop','main','',false);
    INSERT INTO repository_folders VALUES('f','r','m','/shop');
    INSERT INTO projects VALUES('p','import','r','f','m','main','lead',3,'request',false,false);
    INSERT INTO repository_imports(repository_id,state,folder_id,commit_id) VALUES('r','ready','f','')`)
	const file = ".github/workflows/ci.yml"
	pair := &web.StudioActionTrigger{Event: "studio:task_completed", Workflow: file}
	f.exec("INSERT INTO action_approvals VALUES('r',$1,$2)", file, strings.Repeat("a", 64))
	f.exec("INSERT INTO studio_action_triggers VALUES('id','r','f','main','old','setup',$1,$2,$3)", pair.Event, file, strings.Repeat("a", 64))
	withdraw := &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: "withdraw_trigger", ActionTriggers: []*web.StudioActionTrigger{pair}}
	if _, err := f.files.RepositorySetup(ctx, keyed(f, withdraw)); err != nil {
		t.Fatal(err)
	}
	if len(calls.took()) != 0 {
		t.Fatal("withdrawal tried to contact a runner during an import")
	}
	inv := &web.RepositoryInventory{Branch: "main", Head: strings.Repeat("a", 40), SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
	calls.answer = reply(&link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}})
	read := func() *web.RepositorySetupResponse {
		resp, err := f.files.RepositorySetup(ctx, connect.NewRequest(&web.RepositorySetupRequest{Checkout: folderRef("f")}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg
	}
	msg := &web.RepositorySetupRequest{Checkout: folderRef("f"), Action: "start_import", Head: inv.Head, ExpectedBranch: proto.String("main"), ResumeImportProjectId: "p"}
	for _, status := range []web.ImportStatus{web.ImportStatus_IMPORT_STATUS_PARTIAL, web.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH} {
		f.exec("UPDATE projects SET import_status=$1", int32(status))
		if out := read(); len(out.ApprovedTriggers) != 0 || out.ResumableImportProjectId != "p" || out.ActiveImportProjectId != "" {
			t.Fatal(out)
		}
		resp, err := f.files.RepositorySetup(ctx, keyed(f, msg))
		if err != nil || resp.Msg.ActiveImportProjectId != "p" || resp.Msg.ResumableImportProjectId != "" {
			t.Fatal(resp, err)
		}
	}
	inv.Branch = "other"
	if out := read(); out.ActiveImportProjectId != "p" || out.ResumableImportProjectId != "" {
		t.Fatal("a different branch offered a restart", out)
	}
	inv.Branch = "main"
	f.exec("UPDATE projects SET import_status=2")
	if out := read(); out.ResumableImportProjectId != "" || out.ActiveImportProjectId != "" {
		t.Fatal(out)
	}
	if _, err := f.files.RepositorySetup(ctx, keyed(f, msg)); connect.CodeOf(err) != connect.CodeAborted || calls.restarted != 2 {
		t.Fatal("stale restart", calls.restarted, err)
	}
}
