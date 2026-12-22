package previews

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestManagedImportPreview(t *testing.T) {
	t.Parallel()
	t.Run("Connect", func(t *testing.T) {
		t.Parallel()
		testManagedImportPreview(t, newFixture(t))
	})
	t.Run("Personal", func(t *testing.T) {
		t.Parallel()
		testManagedImportPreview(t, personalPreviewFixture(t))
	})
}

func testManagedImportPreview(t *testing.T, f *fixture) {
	f.service.options.ImportSetup = true
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_request_id text DEFAULT 'request';
        ALTER TABLE projects ADD COLUMN machine_id text DEFAULT '`+desk+`';
        ALTER TABLE projects ADD COLUMN import_start_commit text DEFAULT 'head';
        ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
        ALTER TABLE projects ADD COLUMN deleted boolean DEFAULT false;
        ALTER TABLE agents ADD COLUMN project_id text DEFAULT 'p1';
        ALTER TABLE agents ADD COLUMN started_by_agent_id text;
        ALTER TABLE agents ADD COLUMN role text DEFAULT 'lead';
        ALTER TABLE agents ADD COLUMN state text DEFAULT 'working';
        ALTER TABLE agents ADD COLUMN permission_level int DEFAULT 3;
        CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
        CREATE TABLE teams(id text,project_id text,deleted boolean,sprint_ids text[]);
        CREATE TABLE sprints(id text,project_id text,phase_id text);
        INSERT INTO project_stages VALUES ('p1','define');
        CREATE TABLE import_options(project_id text PRIMARY KEY,setup_policy text,promoted boolean);
        INSERT INTO import_options VALUES ('p1','',false)`)
		return err
	})
	msg := &link.StartImportPreviewRequest{Name: "Catalog", Command: "npm run dev", Port: 3100}
	call := func(policy, machine, agent string) *link.CallToolResponse {
		t.Helper()
		var reply *link.CallToolResponse
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1", policy); err != nil {
				return err
			}
			var err error
			reply, err = f.service.StartImportPreview(ctx, tx, machine, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: msg}})
			return err
		})
		return reply
	}
	for _, policy := range []string{"", "skip", "unknown"} {
		if call(policy, desk, lead).GetRefusal() == nil {
			t.Fatal("Started without permission", policy)
		}
	}
	if call("prepare", laptop, lead).GetRefusal() == nil || call("prepare", desk, "worker").GetRefusal() == nil || len(f.link.sent()) != 0 {
		t.Fatal("Started outside the lead checkout")
	}
	first := call("prepare", desk, lead).GetStartImportPreview()
	second := call("prepare", desk, lead).GetStartImportPreview()
	sent := f.link.sent()
	if first.GetState() != "starting" || second.GetPreviewId() != first.GetPreviewId() || len(sent) != 1 {
		t.Fatalf("Unexpected replies %v %v (%d commands)", first, second, len(sent))
	}
	preview := sent[0].command.GetRunPreview()
	if !preview.GetPreparePackages() || preview.CheckoutPath != "/work/trees/lead" || sent[0].machineID != desk || preview.Command != msg.Command || preview.GetFolderTarget().GetKind() != link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		t.Fatalf("Wrong execution scope: %v", preview)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE previews SET state='failed',error='The port is in use.' WHERE id=$1", first.PreviewId)
		return err
	})
	failure := call("prepare", desk, lead).GetStartImportPreview()
	if failure.GetState() != "failed" || failure.GetDiagnostic() != "The port is in use." || len(f.link.sent()) != 1 {
		t.Fatalf("status lost the diagnostic or restarted the preview: %v", failure)
	}
	msg.RetryFailed = true
	if retry := call("prepare", desk, lead).GetStartImportPreview(); retry.GetState() != "starting" || len(f.link.sent()) != 2 {
		t.Fatal("explicit retry did not start", retry)
	}
	msg.Command = "npm run other"
	if call("prepare", desk, lead).GetRefusal() == nil || len(f.link.sent()) != 2 {
		t.Fatal("Overwrote an existing preview")
	}
	msg.Name, msg.Port = "Existing app", 3200
	manual := call("manual", desk, lead).GetStartImportPreview()
	if manual.GetState() != "starting" || len(f.link.sent()) != 3 || f.link.sent()[2].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("manual launch must run without installation", manual)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE previews SET state='failed' WHERE id=$1", manual.PreviewId)
		return err
	})
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: manual.PreviewId})); err != nil {
		t.Fatal(err)
	}
	if len(f.link.sent()) != 4 || f.link.sent()[3].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("manual restart requested installation")
	}
}

func TestImportTeamBrowserAccess(t *testing.T) {
	t.Parallel()
	for _, policy := range []string{"prepare", "manual"} {
		t.Run("Connect/"+policy, func(t *testing.T) {
			t.Parallel()
			testImportTeamBrowserAccess(t, newFixture(t), policy)
		})
		t.Run("Personal/"+policy, func(t *testing.T) {
			t.Parallel()
			testImportTeamBrowserAccess(t, personalPreviewFixture(t), policy)
		})
	}
}

func personalPreviewFixture(t *testing.T) *fixture {
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "previews.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), Migrations()); err != nil {
		t.Fatal(err)
	}
	return fixtureOnStore(t, db)
}

func testImportTeamBrowserAccess(t *testing.T, f *fixture, policy string) {
	f.service.options.ImportSetup = true
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_request_id text DEFAULT 'request';
        ALTER TABLE projects ADD COLUMN machine_id text DEFAULT '`+desk+`';
        ALTER TABLE projects ADD COLUMN import_start_commit text DEFAULT 'head';
        ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
        ALTER TABLE projects ADD COLUMN deleted boolean DEFAULT false;
        ALTER TABLE agents ADD COLUMN project_id text DEFAULT 'p1';
        ALTER TABLE agents ADD COLUMN role text DEFAULT 'lead';
        ALTER TABLE agents ADD COLUMN state text DEFAULT 'working';
        ALTER TABLE agents ADD COLUMN start_id text DEFAULT 'start';
        ALTER TABLE agents ADD COLUMN started_by_agent_id text;
        ALTER TABLE agents ADD COLUMN permission_level int DEFAULT 3;
        CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
        INSERT INTO project_stages VALUES ('p1','import');
        CREATE TABLE import_options(project_id text PRIMARY KEY,setup_policy text,promoted boolean);
        INSERT INTO import_options VALUES ('p1','',false);
        CREATE TABLE teams(id text,project_id text,deleted boolean,sprint_ids text[]);
        INSERT INTO teams VALUES('team','p1',false,ARRAY['sprint']);
        CREATE TABLE sprints(id text,project_id text,phase_id text);
        INSERT INTO sprints VALUES('sprint','p1','verify');
        CREATE TABLE tasks(id text,sprint_id text,holder_agent_id text,state text,last_event_number int);
        INSERT INTO tasks VALUES('work','sprint','builder','claimed',1);
        CREATE TABLE import_reviews(worker_id text,sprint_id text);
        INSERT INTO import_reviews VALUES ('review','sprint'),('unrelated','other');
        INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path) VALUES
        ('team','`+desk+`','team_lead','`+lead+`','lgtm/team','/work/trees/team'),
        ('builder','`+desk+`','builder','team',NULL,NULL),
        ('review','`+desk+`','reviewer','`+lead+`',NULL,NULL),
        ('unrelated','`+desk+`','reviewer','`+lead+`',NULL,NULL)`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1", policy)
		return err
	})
	start := func(agent string) *link.StartImportPreviewResult {
		t.Helper()
		var result *link.StartImportPreviewResult
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			reply, err := f.service.StartImportPreview(ctx, tx, desk, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: &link.StartImportPreviewRequest{Name: "Demo", Command: "npm run dev", Port: 3100}}})
			result = reply.GetStartImportPreview()
			return err
		})
		return result
	}
	if start("builder") != nil || start("review") != nil {
		t.Fatal("worker launched a command")
	}
	id := start("team").GetPreviewId()
	if id == "" || start(lead) != nil || f.link.sent()[0].command.GetRunPreview().CheckoutPath != "/work/trees/team" {
		t.Fatal("wrong preview scope")
	}
	if f.link.sent()[0].command.GetRunPreview().GetPreparePackages() != (policy == "prepare") {
		t.Fatal("team launch did not honor the preparation choice", policy)
	}
	var pending Launch
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var err error
		pending, err = ImportLaunch(ctx, tx, id, "builder")
		if !errors.Is(err, ErrImportStarting) || pending.ID == "" {
			t.Fatal("startup state not visible to authorized caller", err)
		}
		if _, err = ImportLaunch(ctx, tx, id, "unrelated"); err == nil || errors.Is(err, ErrImportStarting) {
			t.Fatal("startup state exposed to another team")
		}
		return nil
	})
	// An intermediate read of a still-starting preview must survive the
	// store's error sanitization and keep waiting until cancellation.
	waitCtx, cancel := context.WithTimeout(t.Context(), testtime.Prompt(t, 550*time.Millisecond))
	defer cancel()
	if err := WaitImportLaunch(waitCtx, f.db, id, "builder", pending); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("startup wait ended before the next status", err)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE previews SET state='running' WHERE id=$1", id); err != nil {
			return err
		}
		for _, agent := range []string{"team", "builder", "review", lead} {
			launch, err := ImportLaunch(ctx, tx, id, agent)
			if err != nil || launch.ID == "" {
				t.Fatalf("%s: %v", agent, err)
			}
		}
		if _, err := ImportLaunch(ctx, tx, id, "unrelated"); err == nil {
			t.Fatal("review crossed team boundary")
		}
		return nil
	})

	if err := WaitImportLaunch(t.Context(), f.db, id, "builder", pending); err != nil {
		t.Fatal("failed to observe ready event", err)
	}
	var active Launch
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var err error
		active, err = ImportLaunch(ctx, tx, id, "builder")
		return err
	})
	calls := 0
	f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
		calls++
		exchange := req.Call.GetHttpExchange()
		if exchange.GetPreviewId() != id || exchange.GetTarget() != "/main.js?module" || exchange.GetMethod() != "GET" {
			t.Fatal("wrong preview", exchange)
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_HttpExchange{HttpExchange: &link.HttpResponseHead{Status: 200}}}, Data: []byte("ready")}, nil
	}
	page := f.service.ImportPage(id, active.ID, "builder", active.Assignment)
	fetch := func(method string) int {
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, httptest.NewRequest(method, "/main.js?module", nil))
		return rec.Code
	}
	if fetch(http.MethodGet) != 200 || fetch(http.MethodPost) == 200 || calls != 1 {
		t.Fatal("expected exactly one authorized read")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET last_event_number=2")
		return err
	})
	if err := WaitImportLaunch(t.Context(), f.db, id, "builder", pending); err == nil {
		t.Fatal("stale assignment survived startup")
	}
	if fetch(http.MethodGet) == 200 || calls != 1 {
		t.Fatal("stale assignment still reached the client")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state='done'"); err != nil {
			return err
		}
		if _, err := ImportLaunch(ctx, tx, id, "builder"); err == nil {
			t.Fatal("released claim retained browser access")
		}
		rec, err := readRecord(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if path, got, err := f.service.restartCheckout(ctx, tx, rec); err != nil || got != policy || path != "/work/trees/team" {
			t.Fatalf("managed checkout: %q %v %v", path, got, err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path)
 SELECT 'replacement',machine_id,role,started_by_agent_id,branch,worktree_path FROM agents WHERE id='team';
 INSERT INTO teams VALUES('replacement','p1',false,ARRAY['sprint'])`)
		return err
	})
	if start("replacement") != nil {
		t.Fatal("took over from a living team")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state='stopped' WHERE id='team'")
		return err
	})
	if start("replacement").GetPreviewId() != id {
		t.Fatal("replacement lost the same assignment preview")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := ImportLaunch(ctx, tx, id, "replacement"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		if _, err := ImportLaunch(ctx, tx, id, "replacement"); err == nil {
			t.Fatal("policy change did not revoke access")
		}
		return nil
	})
}
