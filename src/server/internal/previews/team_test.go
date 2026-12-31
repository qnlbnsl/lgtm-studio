package previews

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestFinishedTeamPreviews(t *testing.T) {
	t.Run("Personal", func(t *testing.T) { testFinishedTeamPreviews(t, personalPreviewFixture(t)) })
	t.Run("Connect", func(t *testing.T) { testFinishedTeamPreviews(t, newFixture(t)) })
}

func testFinishedTeamPreviews(t *testing.T, f *fixture) {
	setupImportTeam(f, "manual")
	exec := func(sql string, args ...any) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err })
	}
	exec("CREATE TABLE ui_lists(project_id text,status text,request bytea)")
	launch := func(agent, name string, port uint32) string {
		t.Helper()
		var id string
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			result, err := f.service.StartImportPreview(ctx, tx, desk, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: &link.StartImportPreviewRequest{Name: name, Command: "pnpm dev", Component: "web", Port: port}}})
			if err == nil {
				id = result.GetStartImportPreview().GetPreviewId()
				if id == "" {
					t.Fatal(result)
				}
			}
			return err
		})
		f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
		return id
	}
	team := launch("team", "Team", 3111)
	other := launch("team", "Other", 3112)
	launch(lead, "Lead", 3113)
	exec("INSERT INTO sprints VALUES('more','p1','execute'); UPDATE teams SET sprint_ids=ARRAY['sprint','more']")
	owner := launch("team", "Restart", 3114)
	multi := launch("team", "Multi", 3115)
	f.observe(desk, owner, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: owner})); err != nil {
		t.Fatal(err)
	}
	f.observe(desk, owner, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := DrawingLaunch(ctx, tx, owner, "team"); !errors.Is(err, pgx.ErrNoRows) {
			t.Error("owner restart available as evidence", err)
		}
		return nil
	})
	at := len(f.link.sent())
	sweep := func(want ...string) {
		t.Helper()
		if err := f.service.sweepImportPreviews(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := f.link.sent()[at:]
		at += len(got)
		if len(got) != len(want) {
			t.Fatalf("got %d stops, want %v", len(got), want)
		}
		for i, id := range want {
			if got[i].command.GetStopPreview().GetPreviewId() != id {
				t.Fatal("stopped a different preview")
			}
		}
	}
	sweep()
	exec("UPDATE sprints SET phase_id='done' WHERE id='sprint'")
	sweep() // A worker still holds its task.
	exec("UPDATE tasks SET state='done'")
	sweep()
	opened, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: other}))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the second lookup failing after we renewed an existing frame.
	renew := connect.NewRequest(&web.OpenPreviewRequest{Id: other, FrameId: opened.Msg.Frame.Id})
	exec("ALTER TABLE import_preview_launches RENAME COLUMN team_retiring TO temporarily_unavailable")
	if _, err := f.service.OpenPreview(t.Context(), renew); err == nil {
		t.Fatal("expected the renewal check to fail")
	}
	exec("ALTER TABLE import_preview_launches RENAME COLUMN temporarily_unavailable TO team_retiring")
	if _, err := f.service.OpenPreview(t.Context(), renew); err != nil {
		t.Fatal("a failed renewal closed the existing frame", err)
	}
	exec("INSERT INTO ui_lists VALUES('p1','queued',$1)", []byte(`{"preview_id":"`+team+`"}`))
	exec("UPDATE sprints SET phase_id='done'")
	sweep(multi) // One has a pending capture. The other has a viewer.
	f.observe(desk, multi, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	exec("UPDATE ui_lists SET status='done'")
	f.link.online[desk] = false
	sweep()
	f.link.online[desk] = true
	// A sprint can reopen after the sweep has collected its candidates.
	held := f.service.options.Held
	f.service.options.Held = func(ctx context.Context, tx *store.Tx, machine string) (bool, error) {
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='execute'"); err != nil {
			return false, err
		}
		return held(ctx, tx, machine)
	}
	sweep()
	f.service.options.Held = held
	exec("UPDATE sprints SET phase_id='done'")
	sweep(team)
	f.observe(desk, team, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	f.display.Release(opened.Msg.Frame.Id)
	sweep(other)
	f.observe(desk, other, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	sweep()
}

func TestTeamPreviewLifecycle(t *testing.T) {
	t.Run("Personal", func(t *testing.T) { testTeamPreviewLifecycle(t, personalPreviewFixture(t)) })
	t.Run("Connect", func(t *testing.T) { testTeamPreviewLifecycle(t, newFixture(t)) })
}

func testTeamPreviewLifecycle(t *testing.T, f *fixture) {
	setupImportTeam(f, "manual")
	exec := func(sql string, args ...any) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err })
	}
	exec("CREATE TABLE ui_lists(project_id text,status text,request bytea)")
	call := func(agent string) *link.CallToolResponse {
		t.Helper()
		var result *link.CallToolResponse
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			var err error
			result, err = f.service.StartImportPreview(ctx, tx, desk, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: &link.StartImportPreviewRequest{Name: "Demo", Command: "pnpm dev", Component: "web", Port: 3214}}})
			return err
		})
		return result
	}
	id := call("team").GetStartImportPreview().GetPreviewId()
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	checkQueue := func(preview string, want bool) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			got, err := HoldForCapture(ctx, tx, "p1", preview)
			if got != want {
				t.Error("capture accepted", got, "want", want)
			}
			return err
		})
	}
	checkQueue(id, true)
	checkQueue("", true)
	// A pre-migration launch with no proven lifespan is still readable.
	exec("UPDATE import_preview_launches SET team_cleanup_at=NULL")
	if got := call("team"); got.GetStartImportPreview().GetState() != "running" {
		t.Error("old launch refused", got)
	}
	exec("UPDATE import_preview_launches SET team_cleanup_at=transaction_timestamp(); UPDATE tasks SET state='done'; UPDATE sprints SET phase_id='done'")
	if err := f.service.sweepImportPreviews(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkQueue(id, false)
	if _, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: id})); err == nil {
		t.Error("opened a retiring preview")
	}
	start := func() error {
		_, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: id}))
		return err
	}
	if start() == nil {
		t.Error("said a retiring preview was started")
	}
	exec("UPDATE sprints SET phase_id='verify'; UPDATE import_preview_launches SET team_cleanup_at=transaction_timestamp()")
	at := len(f.link.sent())
	// The expired stop is still owed after the sprint reopened.
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		return f.service.streamAdmitted(ctx, tx, serverlink.Admission{MachineID: desk, Ready: true})
	})
	if got := f.link.sent()[at:]; len(got) != 1 || got[0].command.GetStopPreview().GetPreviewId() != id {
		t.Error("did not repeat the stop for a retiring preview after reconnection")
	}
	at = len(f.link.sent())
	if got := call("team"); got.GetRefusal() == nil || len(f.link.sent()) != at+1 {
		t.Error("reopened a retired preview without retrying its stop", got)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	if got := call("team"); got.GetStartImportPreview().GetState() != "starting" {
		t.Fatal("refused restart", got)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "Port occupied.")
	blocked := func() {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			failure, err := ImportFailure(ctx, tx, "p1")
			if failure == nil {
				t.Error("owner restart prematurely cleared a blocker")
			}
			return err
		})
	}
	blocked()
	if err := start(); err != nil {
		t.Fatal(err)
	}
	blocked()
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "Port occupied.")
	blocked()
	if err := start(); err != nil {
		t.Fatal(err)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	exec(`UPDATE agents SET state='stopped' WHERE id='team';
INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path)
SELECT 'replacement',machine_id,role,started_by_agent_id,branch,worktree_path FROM agents WHERE id='team';
INSERT INTO teams VALUES('replacement','p1',false,ARRAY['sprint'])`)
	if got := call("replacement"); got.GetRefusal() == nil {
		t.Error("offered the owner launch to a replacement", got)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var assigned string
		err := tx.QueryRow(ctx, "SELECT agent_id FROM import_preview_launches WHERE preview_id=$1", id).Scan(&assigned)
		if assigned != "team" {
			t.Error("refusal reassigned the owner launch")
		}
		return err
	})
}
