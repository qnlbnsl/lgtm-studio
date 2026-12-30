package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestImportOpenPencil(t *testing.T) {
	t.Parallel()
	checkImportOpenPencil(t, migrated.NewStore(t, "import_pencil", projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()))
}

func TestSQLiteImportOpenPencil(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	checkImportOpenPencil(t, db)
}

func TestSQLiteKeptOpenPencil(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	head := strings.Repeat("a", 40)
	data := []byte("kept drawing")
	digest := sha256.Sum256(data)
	adapter := &importPencilMachine{guardedDesignMachine: guardedDesignMachine{t: t, data: data}}
	reads := 0
	runner := designRunner(func(ctx context.Context, machine string, r machinecalls.Request) (machinecalls.Result, error) {
		read := r.Call.GetReadFile()
		if machine != "machine" || r.Call.CheckoutPath != "/main" || read.GetPath() != "main.fig" || read.GetCommit() != head {
			t.Fatalf("Kept drawing accessed a working file: %v", r.Call)
		}
		reads++
		return machinecalls.Result{Data: data, Reply: &link.CallReply{Result: &link.CallReply_ReadFile{ReadFile: &link.FileInfo{Size: uint64(len(data))}}}}, nil
	})
	s := New(Options{Machines: runner, EditorTransport: adapter, EditorToolsURL: "http://editor"})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := setupUIImport(ctx, tx, head); err != nil {
			return err
		}
		c := caller{target: target{repositoryID: "repo"}, place: place{machine: "machine", agent: "lead", checkout: "/main"}, kind: "repository", mainCheckout: true}
		saved, err := saveDesign(ctx, tx, c, &link.RecordDesignRequest{Commit: head, File: "main.fig"}, digest[:], false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/main');
UPDATE agents SET permission_level=3 WHERE id='lead'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO verified_import_results(repository_id,project_id,commit_id,applied) VALUES ('repo','import',$1,true)`, head); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,setup_design) VALUES('repo','folder','ready',$1)`, saved.Revision); err != nil {
			return err
		}
		call := func(tool, base string) *link.CallToolResponse {
			t.Helper()
			reply, err := fixtureSteps(ctx, tx, func(ctx context.Context) (*link.CallToolResponse, error) {
				return s.callOpenPencil(ctx, tx, designWork{c: c, role: "lead"}, tool, &link.OpenPencilRequest{Operation: "call", Tool: tool, BaseSha256: base})
			})
			if err != nil {
				t.Fatal(err)
			}
			return reply
		}
		base := hex.EncodeToString(digest[:])
		if got := call("list_pages", "").GetOpenpencil(); got.GetSha256() != base || got.GetSaved() || reads != 1 {
			t.Fatal("Expected a committed read", got)
		}
		if got := call("create_page", base); !strings.Contains(got.GetRefusal().GetSentence(), "read-only") || reads != 1 {
			t.Fatal("Allowed a working edit of a kept drawing", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type importPencilMachine struct {
	guardedDesignMachine
	liveError link.CallErrorKind
}

func (m *importPencilMachine) Call(ctx context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	if stat := req.Call.GetStatFile(); stat != nil {
		if stat.Commit == nil {
			if req.Call.CheckoutPath != "/import" || (stat.Path != "design/import-interface.fig" && stat.Path != "design.fig") {
				m.t.Fatalf("Compared the wrong live drawing: %v", req.Call)
			}
			if m.liveError != 0 {
				return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_Error{Error: &link.CallError{Kind: m.liveError}}}}, nil
			}
		} else if req.Call.CheckoutPath != "/main" || stat.GetCommit() != strings.Repeat("a", 40) {
			m.t.Fatalf("Compared the wrong committed drawing: %v", req.Call)
		}
		data := m.data
		if stat.Path == "design/different.fig" {
			data = []byte("different")
		}
		sum := sha256.Sum256(data)
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_StatFile{StatFile: &link.FileInfo{Sha256: sum[:], Size: uint64(len(data))}}}}, nil
	}
	if lookup := req.Call.GetResolveObjects(); lookup != nil {
		if machine != "machine" || req.Call.CheckoutPath != "/main" || lookup.Commit != strings.Repeat("a", 40) || len(lookup.Paths) != 1 {
			m.t.Fatalf("The committed drawing lookup changed: %v", req.Call)
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: &link.ResolvedObjects{Objects: []string{strings.Repeat("b", 40)}}}}}, nil
	}
	if read := req.Call.GetReadFile(); read != nil {
		if machine != "machine" || req.Call.CheckoutPath != "/checkout" || read.Commit != nil || read.Path != "design/archive.fig" {
			m.t.Fatalf("Read outside the team's worktree: %v", req.Call)
		}
		digest := sha256.Sum256(m.data)
		return machinecalls.Result{Data: m.data, Reply: &link.CallReply{Result: &link.CallReply_ReadFile{ReadFile: &link.FileInfo{Size: uint64(len(m.data)), Sha256: digest[:]}}}}, nil
	}
	return m.guardedDesignMachine.Call(ctx, machine, req)
}

// Exercise the native adapter without a listening socket.
func (m *importPencilMachine) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if err := r.ParseMultipartForm(4096); err != nil {
		return nil, err
	}
	file, _, err := r.FormFile("document")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if data, err := io.ReadAll(file); err != nil || !bytes.Equal(data, m.data) {
		m.t.Fatalf("Unexpected drawing %q, %v", data, err)
	}
	w := httptest.NewRecorder()
	form := multipart.NewWriter(w)
	w.Header().Set("Content-Type", form.FormDataContentType())
	_ = form.WriteField("result", "{}")
	if strings.Contains(r.FormValue("request"), `"canSave":true`) {
		part, _ := form.CreateFormFile("document", "document.fig")
		_, _ = part.Write([]byte("edited"))
	}
	_ = form.Close()
	return w.Result(), nil
}

func checkImportOpenPencil(t *testing.T, db *store.Store) {
	machine := &importPencilMachine{guardedDesignMachine: guardedDesignMachine{t: t, data: []byte("original")}}
	s := New(Options{Machines: machine, EditorTransport: machine, EditorToolsURL: "http://editor"})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/main');
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target)
VALUES ('import','repo','folder','machine','lead','Import','Goal','import','import','main');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task,branch,worktree_path)
VALUES ('lead','import','machine','Lead','codex',2,'working',true,'start','run',1,1,1,1,1,'lead',NULL,NULL,'import','/import'),
 ('team','import','machine','Team','codex',2,'working',false,'team-start','run',1,1,1,1,1,'team_lead','lead','Draw','team','/checkout');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('lead',1,1,transaction_timestamp(),1,'user','Import.'), ('team',1,1,transaction_timestamp(),1,'user','Draw.');`); err != nil {
			return err
		}
		register := func(agent string) {
			t.Helper()
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{Commit: strings.Repeat("a", 40), File: "design/archive.fig"}}})
			if err != nil || reply.GetRecordDesign() == nil {
				t.Fatal(reply, err)
			}
		}
		call := func(agent, base string) *link.CallToolResponse {
			t.Helper()
			tool := "list_pages"
			if base != "" {
				tool = "create_page"
			}
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: agent, CallId: "call", Tool: &link.CallToolRequest_Openpencil{Openpencil: &link.OpenPencilRequest{Operation: "call", Tool: tool, BaseSha256: base}}})
			if err != nil {
				t.Fatal(err)
			}
			return reply
		}
		reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "team", Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{Commit: strings.Repeat("a", 40), File: "design/archive.fig"}}})
		if err != nil || reply.GetRefusal() == nil {
			t.Errorf("Design registered before approval: %v %v", reply, err)
		}
		if err := checkBlockedInterfaceTools(t, ctx, tx, s); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='import'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='request' WHERE id='import'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256,end_result_agreed) VALUES ('import','repo','import',$1,true)", make([]byte, 32)); err != nil {
			return err
		}
		for _, req := range []*link.CallToolRequest{
			{Tool: &link.CallToolRequest_CaptureUiPage{CaptureUiPage: &link.CaptureUiPageRequest{}}},
			{Tool: &link.CallToolRequest_AddUiFlow{AddUiFlow: &link.AddUiFlowRequest{}}},
		} {
			req.AgentId, req.StartId, req.RunId = "lead", "start", "run"
			reply, err := fixtureTool(ctx, tx, s, req)
			if err != nil || !strings.Contains(reply.GetRefusal().GetSentence(), "save") || !strings.Contains(reply.GetRefusal().GetSentence(), "owner") {
				t.Fatalf("%T: %v, %v", req.Tool, reply, err)
			}
		}
		for _, inventory := range []*link.RecordUiInventoryRequest{
			{Cell: "web", Components: []*link.UiComponent{{SourcePath: "outside/button.ts"}}},
			{Cell: "web", Screens: []*link.UiScreen{{SourcePath: "outside/home.ts"}}},
		} {
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "lead", Tool: &link.CallToolRequest_RecordUiInventory{RecordUiInventory: inventory}})
			if err != nil || !strings.Contains(reply.GetRefusal().GetSentence(), "unmapped") {
				t.Fatal("missing inventory diagnostic", reply, err)
			}
		}
		c, err := toolCaller(ctx, tx, "machine", "lead")
		if err != nil {
			return err
		}
		if path, fallback, err := sharedUIPath(ctx, tx, c); err != nil || fallback || path != "design/import-interface.fig" {
			t.Errorf("The default drawing is %q, fallback %v, %v", path, fallback, err)
		}
		root, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "lead", Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{File: "original.fig", Commit: strings.Repeat("a", 40)}}})
		if err != nil || root.GetRecordDesign() == nil {
			t.Fatal(root, err)
		}
		if path, fallback, err := sharedUIPath(ctx, tx, c); err != nil || !fallback || path != "design/import-interface.fig" {
			t.Errorf("A root drawing selected %q, fallback %v, %v", path, fallback, err)
		}
		for _, declared := range []bool{false, true} {
			if declared {
				if err := saveUIItems(ctx, tx, "repo", "import", "web", "team", "commit", []*link.UiItem{{Key: "k", SourcePath: "web/x", Route: "/", State: "Ready"}}, nil); err != nil {
					return err
				}
			}
			reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "team", Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{File: "design/import-interface.fig", Commit: strings.Repeat("a", 40)}}})
			if err != nil || !strings.Contains(reply.GetRefusal().GetSentence(), "Import lead") {
				t.Error(reply, err)
			}
			register("team")
			if path, _, err := sharedUIPath(ctx, tx, c); err != nil || path != "design/import-interface.fig" {
				t.Errorf("A team registration left the shared path at %q, %v", path, err)
			}
		}
		if got := call("lead", ""); got.GetRefusal() == nil {
			t.Fatal("Other checkout inherited the drawing", got)
		}
		read := call("team", "")
		base := read.GetOpenpencil().GetSha256()
		if base == "" || read.GetOpenpencil().GetSaved() || string(machine.data) != "original" {
			t.Fatal("Expected inspection of the unchanged drawing under Ask before sample pages", read)
		}
		if got := call("team", base); !strings.Contains(got.GetRefusal().GetSentence(), "owner") || string(machine.data) != "original" {
			t.Fatal("Registration under Ask allowed an edit", got)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=3 WHERE project_id='import'"); err != nil {
			return err
		}
		for _, agent := range []string{"team", "lead"} {
			if _, err := tx.Exec(ctx, "UPDATE agents SET requested_level=2,level_command_id='lower' WHERE id=$1", agent); err != nil {
				return err
			}
			if got := call("team", base); !strings.Contains(got.GetRefusal().GetSentence(), "owner") || string(machine.data) != "original" {
				t.Fatalf("Pending lowering on %s allowed the edit: %v", agent, got)
			}
			if got := call("team", ""); got.GetOpenpencil().GetSha256() != base {
				t.Fatal("Read failed while waiting for permission", got)
			}
			if _, err := tx.Exec(ctx, "UPDATE agents SET requested_level=NULL,level_command_id=NULL WHERE id=$1", agent); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE project_stages SET end_result_agreed=false"); err != nil {
			return err
		}
		if call("team", "").GetOpenpencil().GetSha256() != base || call("team", base).GetRefusal() == nil || string(machine.data) != "original" {
			t.Fatal("A reopened scope must allow inspection alone")
		}
		if _, err := tx.Exec(ctx, "UPDATE project_stages SET end_result_agreed=true"); err != nil {
			return err
		}
		checkRunnerDesign(t, ctx, tx, s, machine, call, base)
		edit := call("team", base)
		if !edit.GetOpenpencil().GetSaved() || string(machine.data) != "edited" {
			t.Fatal("Edit failed", edit)
		}
		if got := call("team", base); got.GetRefusal().GetSentence() != errPencilChanged.Error() {
			t.Fatal("Stale edit", got)
		}
		// A repository registration supersedes the team's binding even
		// though it does not replace the project's checkout row.
		if err := s.ImportAssets(ctx, tx, "repo", "machine", "/main", strings.Repeat("a", 40), "design/archive.fig", nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := call("team", ""); got.GetRefusal() == nil {
			t.Fatal("Superseded revision still available", got)
		}
		register("lead")
		if got := call("team", ""); got.GetRefusal() == nil {
			t.Fatal("Superseded drawing still available", got)
		}
		return checkDrawingMove(t, ctx, tx, s, machine)
	})
	if err != nil {
		t.Fatalf("Import tooling failed: %#v", err)
	}
}

func checkBlockedInterfaceTools(t *testing.T, ctx context.Context, tx *store.Tx, s *Service) error {
	t.Helper()
	if _, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,setup_policy) VALUES ('import','manual');
 INSERT INTO previews(id,project_id,name,command,port,machine_id,state,error)
 VALUES('01800000-0000-7000-8000-000000000001','import','Screen','start',3200,'machine','running','');
 INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id)
 SELECT id,'team','/checkout','launch' FROM previews`); err != nil {
		return err
	}
	const broken = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT
	if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=$1", int32(broken)); err != nil {
		return err
	}
	c, err := toolCaller(ctx, tx, "machine", "team")
	if err != nil {
		return err
	}
	calls := []*link.CallToolRequest{
		{Tool: &link.CallToolRequest_RecordUiInventory{RecordUiInventory: &link.RecordUiInventoryRequest{}}},
		{Tool: &link.CallToolRequest_CaptureUiPage{CaptureUiPage: &link.CaptureUiPageRequest{}}},
		{Tool: &link.CallToolRequest_CheckUiItem{CheckUiItem: &link.CheckUiItemRequest{}}},
		{Tool: &link.CallToolRequest_DecideUiRegion{DecideUiRegion: &link.DecideUiRegionRequest{}}},
		{Tool: &link.CallToolRequest_AddUiFlow{AddUiFlow: &link.AddUiFlowRequest{}}},
		{Tool: &link.CallToolRequest_RecordMocks{RecordMocks: &link.RecordMocksRequest{}}},
		{Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{}}},
		{Tool: &link.CallToolRequest_Openpencil{Openpencil: &link.OpenPencilRequest{Operation: "call"}}},
	}
	for _, req := range calls {
		req.AgentId = "team"
		reply, err := fixtureTool(ctx, tx, s, req)
		failure := reply.GetRefusal().GetPreviewFailure()
		if err != nil || failure.GetReason() != broken || failure.Sentence != reply.GetRefusal().Sentence {
			t.Fatalf("%T: %v, %v", req.Tool, reply, err)
		}
	}
	read := &link.CallToolRequest{Tool: &link.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &link.ReadDesignRecordRequest{Kind: "preview"}}}
	if reply, err := checkImportPreview(ctx, tx, c, read); err != nil || reply != nil {
		t.Fatal("recovery read blocked", reply, err)
	}
	if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=0"); err != nil {
		return err
	}
	if reply, err := checkImportPreview(ctx, tx, c, calls[0]); err != nil || reply != nil {
		t.Fatal("repaired preview still blocked", reply, err)
	}
	return nil
}

func checkDrawingMove(t *testing.T, ctx context.Context, tx *store.Tx, s *Service, machine *importPencilMachine) error {
	t.Helper()
	const original = "design/import-interface.fig"
	if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('other','Example two','main',true);
 INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state) VALUES
 ('repo','second','web','web/y','/y','Ready'),('other','k','web','web/x','/','Ready');
`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET design_path=$1,node_id=item_key,snapshot='snapshot',capture=$2,checked=true`, original, []byte("evidence")); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
 INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,inventory_project,source_commit)
 VALUES ('repo','new','web','web/z','/z','Ready','import','commit')`); err != nil {
		return err
	}
	register := func(agent, path string) *link.CallToolResponse {
		t.Helper()
		reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_RecordDesign{RecordDesign: &link.RecordDesignRequest{Commit: strings.Repeat("a", 40), File: path}}})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	check := func(path string) {
		t.Helper()
		var count int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM ui_items WHERE
 (item_key='new' AND design_path='') OR (node_id=item_key AND snapshot='snapshot' AND capture=$1 AND checked AND
 design_path=CASE WHEN repository_id='other' THEN $2 ELSE $3 END)`, []byte("evidence"), original, path).Scan(&count)
		if err != nil || count != 4 {
			t.Errorf("Expected all four records intact after registration at %q, got %d, %v", path, count, err)
		}
	}
	if got := register("team", "design/archive.fig"); got.GetRecordDesign() == nil {
		t.Fatal(got)
	}
	check(original)
	if got := register("lead", "design/different.fig").GetRefusal().GetSentence(); !strings.Contains(got, "copy") || !strings.Contains(got, "record_design") {
		t.Errorf("Missing recovery instructions: %q", got)
	}
	machine.liveError = link.CallErrorKind_CALL_ERROR_KIND_OTHER
	if got := register("lead", "design/archive.fig").GetRefusal().GetSentence(); got != errDesignUnread.Error() {
		t.Errorf("A read failure returned %q", got)
	}
	machine.liveError = link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND
	if got := register("lead", "design/archive.fig").GetRefusal().GetSentence(); !strings.Contains(got, original) {
		t.Errorf("The missing drawing was not named in %q", got)
	}
	machine.liveError = 0
	check(original)
	var revision int
	if err := tx.QueryRow(ctx, "SELECT max(revision) FROM design_file_revisions WHERE repository_id='repo'").Scan(&revision); err != nil {
		return err
	}
	if got := register("lead", "docs/import/copy.fig"); got.GetRecordDesign().GetRevision() != uint64(revision+1) {
		t.Fatal(got)
	}
	check("docs/import/copy.fig")
	var digest []byte
	if err := tx.QueryRow(ctx, "SELECT content_digest FROM design_file_revisions WHERE repository_id='repo' AND design_path='docs/import/copy.fig'").Scan(&digest); err != nil {
		return err
	}
	want := sha256.Sum256([]byte("edited"))
	if !bytes.Equal(digest, want[:]) {
		t.Error("The moved revision lost its content digest.")
	}
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET design_path='design.fig' WHERE repository_id='repo' AND node_id<>''"); err != nil {
		return err
	}
	for _, key := range []string{"k", "new"} {
		reply, err := fixtureTool(ctx, tx, s, &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run",
			Tool: &link.CallToolRequest_CaptureUiPage{CaptureUiPage: &link.CaptureUiPageRequest{Key: key, Script: &link.UiPageScript{Route: "/"}}}})
		got := reply.GetRefusal().GetSentence()
		if err != nil || !strings.Contains(got, "Import lead") || !strings.Contains(got, "unchanged copy") || !strings.Contains(got, "design/") {
			t.Errorf("Capture of %s with an undeliverable drawing returned %q, %v", key, got, err)
		}
	}
	if got := register("lead", "design/different.fig").GetRefusal().GetSentence(); !strings.Contains(got, "unchanged copy") {
		t.Errorf("An existing drawing outside the allowed folders was not compared: %q", got)
	}
	check("design.fig")
	machine.liveError = link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND
	if got := register("lead", "design/archive.fig"); got.GetRecordDesign() == nil {
		t.Fatal(got)
	}
	check("design/archive.fig")
	return nil
}

// These unit fixtures keep uncommitted setup in one transaction. Only their
// in-memory machine runs here. Link integration tests exercise real rollback.
func fixtureTool(ctx context.Context, tx *store.Tx, s *Service, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	return fixtureSteps(ctx, tx, func(ctx context.Context) (*link.CallToolResponse, error) { return s.CallTool(ctx, tx, "machine", req) })
}

func fixtureSteps(ctx context.Context, tx *store.Tx, attempt func(context.Context) (*link.CallToolResponse, error)) (*link.CallToolResponse, error) {
	asking, q := serverlink.WithQuestions(ctx)
	defer q.Close()
	for {
		reply, err := attempt(asking)
		if err != nil || !q.Open() {
			return reply, err
		}
		q.Answer(ctx)
		if q.Finish != nil {
			return q.Finish(tx)
		}
	}
}
