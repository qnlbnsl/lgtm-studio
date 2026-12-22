package checkouts

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestImportReplacementBranch(t *testing.T) {
	t.Parallel()
	for _, tip := range []string{strings.Repeat("a", 40), strings.Repeat("b", 40)} {
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "replacement.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		f := &fixture{t: t, db: db, files: &fileService{Service: New(db, nil, nil, nil)}}
		f.exec(`CREATE TABLE projects (id text, repository_id text,kind text,archived boolean,branch text,folder_id text,import_start_commit text,import_extras_inventory text);
CREATE TABLE repository_imports (repository_id text PRIMARY KEY, folder_id text, state text, commit_id text DEFAULT '')`)
		head := strings.Repeat("a", 40)
		inv := &web.RepositoryInventory{Head: head, Branch: "main", IsolatedSetup: true, ImportTip: tip, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		f.files.SetStartImport(func(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, point string, _ *web.ImportLeadChoice, _ []string, replacement bool) (string, error) {
			if !replacement || point != head || branch != "main" {
				t.Fatalf("wrong replacement %t %s %s", replacement, branch, point)
			}
			_, err := tx.Exec(ctx, "INSERT INTO projects(id,repository_id,kind,archived,folder_id,import_start_commit) VALUES('replacement',$1,'import',false,$2,$3)", repo, folder, point)
			return "replacement", err
		}, func(context.Context, *store.Tx, string, *string, []string, []string, string) error { return nil })
		msg := &web.RepositorySetupRequest{Checkout: folderRef("f1"), Head: head, ExpectedBranch: proto.String("main"), Action: "start_import"}
		start := func() (*connect.Response[web.RepositorySetupResponse], error) {
			return f.files.directSetup(t.Context(), "r1", "", "request", msg, &web.RepositorySetupResponse{DirectImport: true, Inventory: inv}, nil)
		}
		if _, err := start(); connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Fatalf("Unexpected result for an unrelated branch: %v", err)
		}
		f.exec("INSERT INTO projects(repository_id,kind,archived,branch) VALUES('r1','import',true,'lgtm-studio-import')")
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
			f.exec(`ALTER TABLE repositories ADD COLUMN remote text DEFAULT 'https://github.com/team/shop.git';
ALTER TABLE projects ADD COLUMN import_request_id text, ADD COLUMN import_start_commit text, ADD COLUMN import_extras_inventory text;
CREATE TABLE repository_imports (repository_id text PRIMARY KEY, folder_id text, state text, commit_id text DEFAULT '');
CREATE TABLE import_github_delivery (project_id text,repository text,base_commit text,base_branch text,previous_basic text);
CREATE TABLE project_stages (project_id text,phase_id text);
CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY,body text);
INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES ('r1','f1','importing','old')`)
			f.exec(`INSERT INTO repository_folders VALUES ('f2','r1',$1,'/other/shop')`, other)
			f.machines.online[other] = true
			ctx := t.Context()
			head, source := strings.Repeat("a", 40), strings.Repeat("b", 40)
			inv := &web.RepositoryInventory{Head: head, Source: source, Branch: "main", TargetedImport: true, IsolatedSetup: true, Summary: "Current setup", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, ImportGithubRepository: "team/shop", Design: "design/app.fig"}
			f.machines.answer = reply(&link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}})
			var starts, restores int
			f.files.SetStartImport(func(ctx context.Context, tx *store.Tx, repo, folder, machine, request, branch, point string, _ *web.ImportLeadChoice, parts []string, replacement bool) (string, error) {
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
			})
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
			f.exec("INSERT INTO project_stages VALUES('p1','import')")
			run(connect.CodeFailedPrecondition)
			f.exec("UPDATE project_stages SET phase_id='handover'")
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
