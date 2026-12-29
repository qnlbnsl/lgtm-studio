package mockups

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestPortableInteractiveImport(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("d", 40)
	original := &link.RecordMocksRequest{Commit: head, Note: "private", Screens: []*link.MockScreenRecord{{Id: "one", Name: "Phone", Kind: link.ScreenKind_SCREEN_KIND_PHONE, Path: "design/main.html", States: []*link.MockStateRecord{{Name: "Open", Path: "design/open.html"}}}}, Components: []*link.MockComponentRecord{{Id: "button", Name: "Button", Real: true, DemoPath: "design/button.html", SourcePath: "src/button.tsx", ScreenIds: []string{"one"}}}}
	data, err := portableIndex(nil, original)
	if err != nil || strings.Contains(string(data), "private") || original.Note != "private" {
		t.Fatal("notes lost or included", err)
	}
	saved, err := readPortable(data, head, "", []string{"design/main.html"})
	if err != nil || saved.Mockups.Components[0].SourcePath != "src/button.tsx" || saved.Mockups.Screens[0].Kind != link.ScreenKind_SCREEN_KIND_PHONE || len(saved.Mockups.Screens[0].States) != 1 {
		t.Fatal(err)
	}
	if _, err = readPortable(data, head, "", []string{"other.html"}); err == nil {
		t.Fatal("accepted mismatched inventory")
	}
}

type portableMachine struct{ designMachineFunc }

func (portableMachine) Online(string) bool { return true }

func TestPortableComponentRestore(t *testing.T) {
	t.Parallel()
	checkPortableComponentRestore(t, migrated.NewStore(t, "portable_components", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLitePortableComponentRestore(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	checkPortableComponentRestore(t, db)
}

func checkPortableComponentRestore(t *testing.T, db *store.Store) {
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY,body text)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"library", "drawing"} {
		t.Run(repo, func(t *testing.T) {
			// Serial. Both repositories use the same restore database.
			ctx := t.Context()
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ($1,$1,'main',true)`, repo); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ($1,$1,'machine',$2)`, repo, "/"+repo)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			head := strings.Repeat("a", 40)
			mock := &link.RecordMocksRequest{Commit: strings.Repeat("b", 40), Components: []*link.MockComponentRecord{
				{Id: "button", Name: "Button", DemoPath: "button.html", SourcePath: "button.tsx"},
				{Id: "input", Name: "Input", DemoPath: "input.html", SourcePath: "input.tsx"},
			}}
			var design *link.RecordDesignRequest
			if repo == "drawing" {
				design = &link.RecordDesignRequest{File: "kit.fig", Commit: mock.Commit}
				mock.DesignFile = design.File
			}
			index, err := portableIndex(design, mock)
			if err != nil {
				t.Fatal(err)
			}
			machine := portableMachine{func(id string, req machinecalls.Request) machinecalls.Result {
				if id != "machine" || req.Call.CheckoutPath != "/"+repo {
					t.Fatal("wrong checkout", id, req.Call)
				}
				if req.Call.GetRepositoryScan() != nil {
					inv := &web.RepositoryInventory{Head: head, Summary: "Saved setup", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, Design: design.GetFile(), AssetIndex: index}
					return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}
				}
				lookup := req.Call.GetResolveObjects()
				if lookup.GetCommit() != head {
					t.Fatal("wrong revision", req.Call)
				}
				objects := &link.ResolvedObjects{}
				for range lookup.Paths {
					objects.Objects = append(objects.Objects, strings.Repeat("c", 40))
				}
				return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: objects}}}
			}}
			service := checkouts.New(db, machine, machinecalls.NewReceipts(db), nil)
			service.SetImportAssets(New(Options{Machines: machine}).ImportAssets)
			ref := &web.CheckoutRef{Place: &web.CheckoutRef_FolderId{FolderId: repo}}
			req := connect.NewRequest(&web.RepositorySetupRequest{Checkout: ref, Head: head, Action: "restore"})
			if design == nil {
				// A refused index must leave the checkout eligible for a corrected restore.
				valid := index
				index = []byte(strings.Replace(string(valid), "button.html", "../outside.html", 1))
				req.Header().Set(store.RequestKeyHeader, "invalid")
				if _, err := service.Files().RepositorySetup(ctx, req); err == nil {
					t.Fatal("restored an invalid standalone demo")
				}
				index = valid
			}
			req.Header().Set(store.RequestKeyHeader, "restore-"+repo)
			if _, err := service.Files().RepositorySetup(ctx, req); err != nil {
				t.Fatal(err)
			}
			if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				saved, err := selectMock(ctx, tx, target{repositoryID: repo}.key(), "", 0)
				mock.Commit = head
				if err != nil || !proto.Equal(saved.record, mock) || saved.checkout != "/"+repo {
					t.Errorf("restored mockups: %v, %v", saved.record, err)
				} else if page := framePage(&web.OpenMockFrameRequest{RepositoryId: repo, ComponentId: "button"}, saved.record); page != "button.html" {
					t.Errorf("restored Button preview resolved to %q", page)
				}
				if design != nil {
					drawing, err := selectStoredDesign(ctx, tx, repo)
					design.Commit = head
					if err != nil || !proto.Equal(drawing.record, design) {
						t.Errorf("restored drawing: %v, %v", drawing.record, err)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAppliedSetupHasApprovedScreens(t *testing.T) {
	t.Parallel()
	checkAppliedSetup(t, migrated.NewStore(t, "applied_setup", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteAppliedSetupHasApprovedScreens(t *testing.T) {
	t.Parallel()
	checkAppliedSetup(t, migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

// The screens of a setup that an earlier version applied stand as drafts. The next read approves them
// once, and later reads leave the revision alone.
func checkAppliedSetup(t *testing.T, db *store.Store) {
	ctx := t.Context()
	head := strings.Repeat("a", 40)
	ref := &web.CheckoutRef{Place: &web.CheckoutRef_FolderId{FolderId: "folder"}}
	mock := &link.RecordMocksRequest{Commit: head, Screens: []*link.MockScreenRecord{
		{Id: "home", Name: "Home", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "home.html"},
		{Id: "cart", Name: "Cart", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "cart.html"},
	}}
	index, err := portableIndex(nil, mock)
	if err != nil {
		t.Fatal(err)
	}
	place := place{machine: "machine", checkout: "/shop"}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, sql := range []string{
			`CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY,body text)`,
			`CREATE TABLE studio_action_triggers (repository_id text,folder_id text,branch text,setup_object text,event text,path text,workflow_sha256 text,revision text)`,
			`INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Shop','main',true)`,
			`INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/shop')`,
			`INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES ('repo','folder','ready','` + head + `')`,
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		_, err := saveMocks(ctx, tx, caller{target: target{repositoryID: "repo"}, place: place}, mock, map[string]string{
			"home.html": strings.Repeat("c", 40), "cart.html": strings.Repeat("c", 40)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	machine := portableMachine{func(_ string, req machinecalls.Request) machinecalls.Result {
		if scan := req.Call.GetRepositoryScan(); scan != nil {
			inv := &web.RepositoryInventory{Head: head, Branch: "main", Summary: "Saved setup", SetupObject: strings.Repeat("e", 40),
				SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, Screens: []string{"home.html", "cart.html"}}
			if !scan.SetupOnly {
				inv.AssetIndex = index
			}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}
		}
		objects := &link.ResolvedObjects{}
		for range req.Call.GetResolveObjects().GetPaths() {
			objects.Objects = append(objects.Objects, strings.Repeat("c", 40))
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: objects}}}
	}}
	service := checkouts.New(db, machine, machinecalls.NewReceipts(db), nil)
	service.SetImportAssets(New(Options{Machines: machine}).ImportAssets)
	for range 3 {
		got, err := service.Files().RepositorySetup(ctx, connect.NewRequest(&web.RepositorySetupRequest{Checkout: ref, SetupOnly: true}))
		if err != nil || got.Msg.SetupProblem != "" {
			t.Fatal(got, err)
		}
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			state, err := readMocks(ctx, tx, target{repositoryID: "repo"})
			if err != nil {
				return err
			}
			if state.Revision != 2 || state.ApprovedAt == nil || len(state.Screens) != 2 {
				t.Fatalf("revision %d, approved at %v, screens %v", state.Revision, state.ApprovedAt, state.Screens)
			}
			for _, screen := range state.Screens {
				if screen.Status != web.MockStatus_MOCK_STATUS_APPROVED || screen.Rev != 1 {
					t.Errorf("screen %v", screen)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
