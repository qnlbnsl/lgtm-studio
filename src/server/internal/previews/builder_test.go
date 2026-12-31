package previews

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestBuilderPreview(t *testing.T) {
	t.Run("Personal", func(t *testing.T) { testBuilderPreview(t, personalPreviewFixture(t)) })
	t.Run("Connect", func(t *testing.T) { testBuilderPreview(t, newFixture(t)) })
}

func testBuilderPreview(t *testing.T, f *fixture) {
	setupImportTeam(f, "prepare")
	exec := func(sql string) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		})
	}
	exec(`UPDATE projects SET kind='import';
	UPDATE sprints SET phase_id='collect';
	UPDATE agents SET branch='lgtm/build',worktree_path='/work/trees/build' WHERE id='builder';`)
	msg := &link.StartImportPreviewRequest{Name: "Demo", Command: "npm run dev", Port: 3100, Component: "web"}
	start := func(agent string) *link.CallToolResponse {
		t.Helper()
		var result *link.CallToolResponse
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			var err error
			result, err = f.service.StartImportPreview(ctx, tx, desk, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: msg}})
			return err
		})
		return result
	}
	for _, tc := range []struct{ table, field, changed, original string }{
		{"tasks", "state", "'done'", "'claimed'"},
		{"tasks", "holder_agent_id", "'someone'", "'builder'"},
		{"tasks", "project_id", "'elsewhere'", "'p1'"},
		{"tasks", "kind", "2", "1"},
		{"tasks", "read_only_boundary", "true", "false"},
		{"sprints", "phase_id", "'verify'", "'execute'"},
		{"teams", "deleted", "true", "false"},
		{"agents", "started_by_agent_id", "'other-team'", "'team'"},
		{"agents", "permission_level", "1", "3"},
		{"agents", "worktree_path", "'/work/trees/team'", "'/work/trees/build'"},
		{"agents", "worktree_path", "'/work/trees/lead'", "'/work/trees/build'"},
		{"agents", "branch", "'lgtm/team'", "'lgtm/build'"},
		{"agents", "branch", "NULL", "'lgtm/build'"},
		{"agents", "worktree_path", "NULL", "'/work/trees/build'"},
		{"agents", "state", "'idle'", "'working'"},
		{"import_options", "setup_policy", "'skip'", "'prepare'"},
		{"projects", "import_end_requested", "true", "false"},
	} {
		set := func(value string) {
			sql := "UPDATE " + tc.table + " SET " + tc.field + "=" + value
			if tc.table == "agents" {
				sql += " WHERE id='builder'"
			}
			exec(sql)
		}
		set(tc.changed)
		if got := start("builder"); got.GetRefusal() == nil {
			t.Fatal("started without authority", tc, got)
		}
		set(tc.original)
	}
	msg.Component = "admin"
	if start("builder").GetRefusal() == nil || len(f.link.sent()) != 0 {
		t.Fatal("launched an unselected component")
	}
	msg.Component = "web"
	launch := start("builder")
	if launch.GetStartImportPreview().GetState() != "starting" {
		t.Fatal("assigned builder", launch)
	}
	id := launch.GetStartImportPreview().PreviewId
	run := f.link.sent()[0].command.GetRunPreview()
	if run.CheckoutPath != "/work/trees/build" || !run.PreparePackages || run.ComponentPath != "web" || run.SourceCommit != "head" {
		t.Fatal(run)
	}
	if len(f.list(place{projectID: "p1"})) != 0 {
		t.Fatal("public preview list includes private preview")
	}
	if again := start("builder").GetStartImportPreview(); again.GetPreviewId() != id || len(f.link.sent()) != 1 {
		t.Fatal("duplicate start", again)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	var current Launch
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var err error
		current, err = ImportLaunch(ctx, tx, id, "builder")
		if err != nil {
			return err
		}
		for _, agent := range []string{lead, "team", "review", "unrelated"} {
			if _, err := ImportLaunch(ctx, tx, id, agent); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal("private preview exposed", agent, err)
			}
		}
		if _, err := DrawingLaunch(ctx, tx, id, "builder"); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("private preview exposed for drawing", err)
		}
		return nil
	})
	if _, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("public preview opened", err)
	}

	f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_HttpExchange{HttpExchange: &link.HttpResponseHead{Status: 200}}}, Data: []byte("ok")}, nil
	}
	fetch := func(h http.Handler) bool {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/page", nil))
		return rec.Code == 200
	}
	page := f.service.ImportPage(id, current.ID, "builder", current.Assignment)
	if !fetch(page) || fetch(f.service.proxy(id)) || fetch(f.service.ImportPage(id, current.ID, "team", current.Assignment)) {
		t.Fatal("wrong page proxy scope")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		fail, err := RecordImportPage(ctx, tx, id, "builder", current, web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT)
		if fail == nil || err != nil {
			t.Fatal("builder lost diagnostic", err)
		}
		if fail, err := ImportFailure(ctx, tx, "p1"); fail != nil || err != nil {
			t.Fatal("blocked global import", fail, err)
		}
		if fail, err := SprintFailure(ctx, tx, "p1", "sprint"); fail != nil || err != nil {
			t.Fatal("blocked sprint", fail, err)
		}
		if fail, err := AssignmentFailure(ctx, tx, "p1", "team"); fail != nil || err != nil {
			t.Fatal("blocked assignment", fail, err)
		}
		return nil
	})
	sweep := func() {
		t.Helper()
		if err := f.service.sweepImportPreviews(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if len(f.link.sent()) != 1 {
		t.Fatal("stopped a live assignment")
	}
	exec("UPDATE agents SET state='idle' WHERE id='builder'")
	sweep()
	if fetch(page) || len(f.link.sent()) != 1 {
		t.Fatal("idle builder must retain its claimed process without page access")
	}
	exec("UPDATE agents SET state='working' WHERE id='builder'")
	if !fetch(page) {
		t.Fatal("idle turn lost a live claim")
	}
	exec("UPDATE tasks SET last_event_number=2")
	if fetch(page) {
		t.Fatal("new task event retained access")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if info, err := ImportLaunch(ctx, tx, id, "builder"); !errors.Is(err, pgx.ErrNoRows) || info != (Launch{}) {
			t.Error("stale access disclosed a launch", info, err)
		}
		return nil
	})
	f.link.online[desk] = false
	sweep()
	if len(f.link.sent()) != 1 {
		t.Fatal("sent stop to disconnected machine")
	}
	f.link.online[desk] = true
	sweep()
	if got := f.link.sent(); len(got) != 2 || got[1].command.GetStopPreview().GetPreviewId() != id {
		t.Fatal("stale preview did not stop", got)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	sweep()
	exec("UPDATE import_options SET setup_policy='manual'")
	exec("UPDATE tasks SET id='replacement'")
	next := start("builder").GetStartImportPreview().GetPreviewId()
	if next == "" || next == id || f.link.sent()[2].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("wrong replacement", next)
	}
	f.observe(desk, next, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	msg.Port = 3177
	if start("builder").GetRefusal() == nil || f.link.sent()[3].command.GetStopPreview().GetPreviewId() != next {
		t.Fatal("launched two private previews")
	}
	f.observe(desk, next, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	rotated := start("builder").GetStartImportPreview().GetPreviewId()
	if rotated == "" || rotated == next {
		t.Fatal("failed to rotate private preview")
	}
	f.observe(desk, rotated, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "private")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if fail, err := FailedImportLaunch(ctx, tx, rotated, "builder", nil); err != nil || fail == nil {
			t.Fatal("lost failed preview diagnostic", fail, err)
		}
		if fail, err := FailedImportLaunch(ctx, tx, rotated, lead, nil); err != nil || fail != nil {
			t.Fatal("leaked failed preview", fail, err)
		}
		if fail, err := ImportFailure(ctx, tx, "p1"); fail != nil || err != nil {
			t.Fatal("private failure blocked global import", fail, err)
		}
		return nil
	})
	exec("UPDATE agents SET state='stopped' WHERE id='builder'")
	sweep()
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM previews").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			t.Fatal("exited builder left private previews", count)
		}
		return nil
	})

	// A successful builder launch cannot repair the team's broken app.
	exec("UPDATE agents SET state='working' WHERE id='builder'")
	public := start("team").GetStartImportPreview().GetPreviewId()
	if public == "" {
		t.Fatal("team could not launch")
	}
	f.observe(desk, public, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "team")
	msg.Port++
	private := start("builder").GetStartImportPreview().GetPreviewId()
	if private == "" || private == public {
		t.Fatal("builder cannot share a team identity")
	}
	f.observe(desk, private, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if fail, err := ImportFailure(ctx, tx, "p1"); err != nil || fail.GetPreviewId() != public {
			t.Fatal("healthy builder cleared the team failure", fail, err)
		}
		return nil
	})
	exec("UPDATE tasks SET id='another-claim'")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := ImportLaunch(ctx, tx, private, "builder"); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("a new task inherited an old private preview", err)
		}
		return nil
	})
}
