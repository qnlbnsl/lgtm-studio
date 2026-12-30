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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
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

func TestInvalidPreviewSite(t *testing.T) {
	t.Parallel()
	for _, site := range []*link.MockPreviewSite{
		{Command: "node serve.mjs"}, {Command: "node serve.mjs", Port: 65536}, {Port: 4311},
		{Command: "  ", Port: 4311}, {Command: "node\rsecond", Port: 4311}, {Command: "node\nsecond", Port: 4311},
		{Command: "node\u202eserve", Port: 4311}, {Command: "node\tserve", Port: 4311}, {Command: "node\x1bsecond", Port: 4311}, {Command: "node\x00second", Port: 4311}, {Command: strings.Repeat("é", 513), Port: 4311},
	} {
		mock := partScreens(strings.Repeat("a", 40), 0, 1)
		mock.PreviewSite = site
		if _, err := mockPaths(mock); err == nil {
			t.Errorf("accepted %v", site)
		}
		data, err := portableIndex(nil, mock)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{string(data), strings.Replace(string(data), `"preview_site":`, `"preview_site":"invalid","unused":`, 1)} {
			got, err := readPortable([]byte(raw), mock.Commit, "", []string{mock.Screens[0].Path})
			if err != nil || got.Mockups.GetPreviewSite() != nil || len(got.Mockups.GetScreens()) != 1 || len(got.Mockups.GetComponents()) != 1 {
				t.Fatalf("bad site affected the portable record: %v %v", got, err)
			}
		}
	}
}

type portableMachine struct{ designMachineFunc }

func (portableMachine) Online(string) bool { return true }

func TestPortableComponentRestore(t *testing.T) {
	t.Parallel()
	checkPortableComponentRestore(t, migrated.NewStore(t, "portable_components", machines.Migrations(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLitePortableComponentRestore(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, machines.Migrations(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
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
				if stat := req.Call.GetStatFile(); stat.GetPath() == "kit.fig" && stat.GetCommit() == head {
					return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_StatFile{StatFile: &link.FileInfo{Size: 1, Sha256: make([]byte, 32)}}}}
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
			assets := New(Options{Machines: machine})
			service.SetImportAssets(assets.ImportAssets, assets.AdoptAssets)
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

func TestSetupOfAnEarlierVersionIsAdopted(t *testing.T) {
	t.Parallel()
	checkAppliedSetup(t, migrated.NewStore(t, "applied_setup", machines.Migrations(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteSetupOfAnEarlierVersionIsAdopted(t *testing.T) {
	t.Parallel()
	checkAppliedSetup(t, migrated.OpenSQLite(t, machines.Migrations(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

// The screens of a setup that an earlier version applied stand as drafts. The next read approves that
// revision and records nothing new. A newer revision and an edited guide stay as they are.
func checkAppliedSetup(t *testing.T, db *store.Store) {
	ctx := t.Context()
	head := strings.Repeat("a", 40)
	mock := &link.RecordMocksRequest{Commit: head, Screens: []*link.MockScreenRecord{
		{Id: "home", Name: "Home", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "home.html"},
		{Id: "cart", Name: "Cart", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "cart.html"},
	}}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, sql := range []string{
			`CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY,body text)`,
			`CREATE TABLE studio_action_triggers (repository_id text,folder_id text,branch text,setup_object text,event text,path text,workflow_sha256 text,revision text)`,
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		for _, repo := range []string{"repo", "newer"} {
			for _, sql := range []string{
				`INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ($1,$1,'main',true)`,
				`INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ($1,$1,'machine','/'||$1)`,
				`INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES ($1,$1,'ready','` + head + `')`,
				`INSERT INTO chat_read_ups VALUES ($1,'Written by hand.')`,
			} {
				if _, err := tx.Exec(ctx, sql, repo); err != nil {
					return err
				}
			}
			c := caller{target: target{repositoryID: repo}, place: place{machine: "machine", checkout: "/" + repo}}
			objects := map[string]string{"home.html": strings.Repeat("c", 40), "cart.html": strings.Repeat("c", 40)}
			if _, err := saveMocks(ctx, tx, c, mock, objects); err != nil {
				return err
			}
			if repo == "newer" {
				c.agent = "agent"
				if _, err := saveMocks(ctx, tx, c, mock, objects); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	machine := portableMachine{func(_ string, req machinecalls.Request) machinecalls.Result {
		if scan := req.Call.GetRepositoryScan(); scan == nil || !scan.SetupOnly {
			t.Errorf("read more than the setup: %v", req.Call)
		}
		inv := &web.RepositoryInventory{Head: head, Branch: "main", Summary: "Saved setup", SetupObject: strings.Repeat("e", 40),
			SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, Screens: []string{"home.html", "cart.html"}}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_RepositoryScan{RepositoryScan: inv}}}
	}}
	service := checkouts.New(db, machine, machinecalls.NewReceipts(db), nil)
	assets := New(Options{Machines: machine})
	service.SetImportAssets(assets.ImportAssets, assets.AdoptAssets)
	for _, repo := range []string{"repo", "repo", "newer"} {
		got, err := service.Files().RepositorySetup(ctx, connect.NewRequest(&web.RepositorySetupRequest{
			Checkout: &web.CheckoutRef{Place: &web.CheckoutRef_FolderId{FolderId: repo}}, SetupOnly: true}))
		if err != nil || got.Msg.State != "ready" || got.Msg.Commit != head || got.Msg.SetupProblem != "" || got.Msg.SavedSetupDiffers {
			t.Fatal(got, err)
		}
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			state, err := readMocks(ctx, tx, target{repositoryID: repo})
			if err != nil {
				return err
			}
			revision, status := uint32(1), web.MockStatus_MOCK_STATUS_APPROVED
			if repo == "newer" {
				revision, status = 2, web.MockStatus_MOCK_STATUS_DRAFT
			}
			if state.Revision != revision || (state.ApprovedAt != nil) != (repo == "repo") || len(state.Screens) != 2 {
				t.Errorf("%s: revision %d, approved at %v, screens %v", repo, state.Revision, state.ApprovedAt, state.Screens)
			}
			for _, screen := range state.Screens {
				if screen.Status != status {
					t.Errorf("%s: screen %v", repo, screen)
				}
			}
			var body, object string
			if err := tx.QueryRow(ctx, `SELECT u.body,i.setup_object FROM chat_read_ups u
 JOIN repository_imports i ON i.repository_id=u.repository_id WHERE u.repository_id=$1`, repo).Scan(&body, &object); err != nil {
				return err
			}
			if body != "Written by hand." || object != strings.Repeat("e", 40) {
				t.Errorf("%s: guide %q, setup %q", repo, body, object)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
