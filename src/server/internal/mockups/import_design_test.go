package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestImportedDesignContent(t *testing.T) {
	t.Parallel()
	checkImportedDesign(t, migrated.NewStore(t, "import_design", projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()))
}

func TestSQLiteImportedDesignContent(t *testing.T) {
	t.Parallel()
	checkImportedDesign(t, migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()))
}

func checkImportedDesign(t *testing.T, db *store.Store) {
	ctx := t.Context()
	head := strings.Repeat("a", 40)
	d := &link.RecordDesignRequest{Commit: head, File: "main.fig", SourcePaths: []string{"tokens.css", "notes.md", "type.css"}}
	m := partScreens(head, 0, 86)
	var paths []string
	for i, screen := range m.Screens {
		paths = append(paths, screen.Path)
		for j := i; j < 435; j += 86 {
			page := fmt.Sprintf("mock/%d.html", j)
			if j == i {
				page = screen.Path
			}
			screen.States = append(screen.States, &link.MockStateRecord{Name: fmt.Sprintf("State %d", j), Path: page})
		}
	}
	for i := 1; i < 54; i++ {
		id := fmt.Sprintf("item-%d", i)
		m.Components = append(m.Components, &link.MockComponentRecord{Id: id, Name: id, DemoPath: "mock/" + id + ".html"})
	}
	listener := display.New(display.Options{})
	t.Cleanup(listener.Close)
	server := httptest.NewServer(listener.Pages(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	files := map[string]string{
		"tokens.css": `/* --unused: red; */ :root { --color-bg: #fff; --space-1: 4px; }
            :root[data-theme="dark"] { --color-bg: rgb(8 5 9 / .45) }`,
		"type.css":      `:root {--font-body: "A; B", sans-serif}`,
		"mock/434.html": "<p>State 434</p>",
	}
	drawing := sha256.Sum256([]byte("drawing"))
	s := New(Options{Store: db, Display: listener, Machines: designMachineFunc(func(machine string, r machinecalls.Request) machinecalls.Result {
		if machine != "machine" || r.Call.CheckoutPath != "/main" {
			t.Errorf("wrong checkout %v", r.Call)
		}
		if lookup := r.Call.GetResolveObjects(); lookup != nil {
			objects := &link.ResolvedObjects{}
			for range lookup.Paths {
				objects.Objects = append(objects.Objects, head)
			}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: objects}}}
		}
		if stat := r.Call.GetStatFile(); stat != nil {
			if stat.Path != d.File || stat.GetCommit() != head {
				t.Errorf("unexpected stat %v", r.Call)
			}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_StatFile{StatFile: &link.FileInfo{Size: 7, Sha256: drawing[:]}}}}
		}
		read := r.Call.GetReadFile()
		data, ok := files[read.GetPath()]
		if !ok || read.GetCommit() != head {
			t.Errorf("unexpected read %v", r.Call)
		}
		return machinecalls.Result{Data: []byte(data), Reply: &link.CallReply{Result: &link.CallReply_ReadFile{ReadFile: &link.FileInfo{Size: uint64(len(data))}}}}
	})})
	repo := target{repositoryID: "repo"}
	c := caller{target: repo, place: place{machine: "machine", agent: "lead", checkout: "/main"}}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/main');
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target)
VALUES ('import','repo','folder','machine','lead','Import','Goal','import','import','main');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,branch,worktree_path)
VALUES ('lead','import','machine','Lead','codex',2,'working',true,'start','run',1,1,1,1,1,'lead','import','/import');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('lead',1,1,transaction_timestamp(),1,'user','Import.');`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256,end_result_agreed) VALUES ('import','repo','import',$1,true)", make([]byte, 32))
		if err != nil {
			return err
		}
		project := c
		project.projectID = "import"
		project.checkout = "/import"
		if _, err := saveMocks(ctx, tx, project, m, nil); err != nil {
			return err
		}
		// Register only the file and sources, just as a finished import did.
		reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "lead", Tool: &link.CallToolRequest_RecordDesign{RecordDesign: d}})
		if err != nil || reply.GetRecordDesign() == nil {
			t.Fatalf("register drawing: %v, %v", reply, err)
		}
		raw, err := selectStoredDesign(ctx, tx, "repo")
		if err != nil || !proto.Equal(raw.record, d) {
			t.Fatal("expanded the saved design", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("import: %#v", err)
	}
	check := func(t *testing.T) {
		t.Helper()
		var view designSnapshot
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			view, err = readDesign(ctx, tx, repo)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		file := view.file
		if len(file.Flows) != 435 || len(file.Components) != 54 || file.Components[0].Name != "Button" || file.Components[0].DemoPath != "mock/button.html" {
			t.Errorf("got %d flows and %d components", len(file.Flows), len(file.Components))
		}
		values, err := s.designValues(ctx, view.recorded, file)
		if err != nil || len(values) != 4 || values[0].Group != web.DesignGroup_DESIGN_GROUP_PALETTE || values[0].Name != "--color-bg" || values[0].Name == values[2].Name {
			t.Errorf("theme values: %v, %v", values, err)
		}
		req := &web.OpenDesignFlowFrameRequest{RepositoryId: "repo", Commit: head, Screen: "screen-4", State: "State 434", Path: "mock/434.html"}
		reply, err := s.OpenDesignFlowFrame(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Release(reply.Msg.Frame.Id)
		res, err := http.Get(server.URL + reply.Msg.Frame.Url)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || !strings.HasPrefix(string(body), files[req.Path]) {
			t.Fatalf("state page %q, %v", body, err)
		}
	}
	t.Run("finished import", check)
	index, err := portableIndex(d, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return s.ImportAssets(ctx, tx, "repo", "machine", "/main", head, d.File, paths, index)
	}); err != nil {
		t.Fatal(err)
	}
	t.Run("applied setup", check)
	// An import counts its verified interface only against the content of the newest revision.
	var kept []byte
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT content_digest FROM design_file_revisions WHERE repository_id='repo' ORDER BY revision DESC LIMIT 1").Scan(&kept)
	}); err != nil || !bytes.Equal(kept, drawing[:]) {
		t.Errorf("the applied drawing has the digest %x: %v", kept, err)
	}
	t.Run("unreadable stylesheet", func(t *testing.T) {
		broken := New(Options{Store: db, Machines: designMachineFunc(func(string, machinecalls.Request) machinecalls.Result {
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}}}}
		})})
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			view, err := readDesign(ctx, tx, repo)
			if err != nil {
				return err
			}
			if file := broken.shownDesign(ctx, view); len(file.Flows) != 435 || len(file.Values) != 0 {
				t.Errorf("got %d flows and values %v", len(file.Flows), file.Values)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("mockups of another commit", func(t *testing.T) {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			project := c
			project.projectID, project.checkout = "import", "/import"
			later := proto.CloneOf(m)
			later.Commit = strings.Repeat("b", 40)
			if _, err := saveMocks(ctx, tx, project, later, nil); err != nil {
				return err
			}
			saved, err := saveDesign(ctx, tx, c, d, nil, false)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE import_design_checkouts SET revision=$1 WHERE project_id='import'", saved.Revision); err != nil {
				return err
			}
			view, err := readDesign(ctx, tx, repo)
			if err != nil {
				return err
			}
			if len(view.file.Flows) != 0 || len(view.file.Components) != 54 {
				t.Errorf("got %d flows and %d components", len(view.file.Flows), len(view.file.Components))
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("distinct default pages and authored values", func(t *testing.T) {
		pages := partScreens(head, 0, 2)
		pages.Screens[0].States = []*link.MockStateRecord{{Name: "Empty", Path: "mock/empty.html"}}
		authored := proto.CloneOf(d)
		authored.Values = []*link.DesignValueRecord{{Group: link.DesignGroup_DESIGN_GROUP_PALETTE, Name: "Ink", DesignValue: "#123"}}
		index, err := portableIndex(authored, pages)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := s.ImportAssets(ctx, tx, "repo", "machine", "/main", head, d.File, paths[:2], index); err != nil {
				return err
			}
			view, err := readDesign(ctx, tx, repo)
			if err != nil {
				return err
			}
			got := view.file
			if len(got.Flows) != 3 || got.Flows[0].Path != paths[0] || got.Flows[1].Path != "mock/empty.html" || got.Flows[2].Path != paths[1] {
				t.Errorf("default and state pages: %v", got.Flows)
			}
			if len(got.Values) != 1 || got.Values[0].DesignValue != "#123" || needsDesignValues(got) {
				t.Error("lost authored values")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("outdated drawing and no surviving pages", func(t *testing.T) {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			index := []byte(`{"version":1,"outdated":true,"design":{"file":"main.fig","source_paths":["design/README.md","design/flows.md","tokens.css"]}}`)
			if err := s.ImportAssets(ctx, tx, "repo", "machine", "/main", head, d.File, nil, index); err != nil {
				return err
			}
			view, err := readDesign(ctx, tx, repo)
			if err != nil {
				return err
			}
			if !view.file.Exists || !view.file.Outdated || len(view.file.SourcePaths) != 1 || view.file.SourcePaths[0] != "tokens.css" || len(view.file.Flows) > 0 {
				t.Errorf("unexpected drawing: %v", view.file)
			}
			mock, err := selectMock(ctx, tx, repo.key(), "", 0)
			if err != nil {
				return err
			}
			if len(mock.record.Screens) > 0 || len(mock.record.Components) > 0 {
				t.Error("the previous previews still appear current")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("kept drawing reads the verified commit", func(t *testing.T) {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO verified_import_results(repository_id,project_id,commit_id,applied) VALUES ('repo','import',$1,true)`, head); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,setup_design)
 VALUES('repo','folder','ready',(SELECT max(revision) FROM design_file_revisions WHERE repository_id='repo'))`); err != nil {
				return err
			}
			view, err := readDesign(ctx, tx, repo)
			if err != nil {
				return err
			}
			if view.main.checkout != "" || view.recorded.checkout != "/main" || view.file.Commit != head {
				t.Error("the drawing would use the working tree")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})

	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		authored := proto.CloneOf(d)
		authored.Flows = []*link.DesignFlowRecord{{Screen: "Custom", Path: "custom.html"}}
		authored.Components = []*link.DesignComponentRecord{{Name: "Custom", Group: "Controls"}}
		if _, err := saveDesign(ctx, tx, c, authored, nil, false); err != nil {
			return err
		}
		reply, err := fixtureSteps(ctx, tx, func(ctx context.Context) (*link.CallToolResponse, error) {
			return s.readDesignRecord(ctx, tx, designWork{c: c}, &link.ReadDesignRecordRequest{Kind: "design"})
		})
		if err != nil {
			return err
		}
		file := new(web.DesignFile)
		if err := protojson.Unmarshal([]byte(reply.GetReadDesignRecord().GetFragment()), file); err != nil {
			return err
		}
		if len(file.Values) != 4 || file.Values[0].WebsiteValue != "#fff" || file.Values[1].Group != web.DesignGroup_DESIGN_GROUP_SPACE ||
			file.Values[2].WebsiteValue != "rgb(8 5 9 / .45)" || !strings.Contains(file.Values[2].Name, "dark") ||
			file.Values[3].Group != web.DesignGroup_DESIGN_GROUP_TYPE || file.Values[3].WebsiteValue != `"A; B", sans-serif` {
			t.Errorf("committed properties: %v", file.Values)
		}
		file.Values = nil
		if !proto.Equal(file, designFile(authored)) {
			t.Error("changed authored data")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
