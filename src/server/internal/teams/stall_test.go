package teams

import (
	"context"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Stage 2, part 9, sprint D: the notices of the stall watch, and the replaced worker's task that
// returns to the queue.
func TestStallWatchNotices(t *testing.T) {
	t.Parallel()
	task := board.TaskRef{ID: "t1", Label: "1.2", Title: "Build the parser"}
	for _, c := range []struct {
		name  string
		event agents.StallEvent
		who   string
		task  board.TaskRef
		team  string
		want  string
	}{
		{"LeadSilent", agents.StallEvent{Kind: agents.StallLeadSilent, Silence: 20 * time.Minute}, "Team lead 1", board.TaskRef{}, "",
			"Team lead 1 has written nothing for 20 minutes."},
		{"Assigned", agents.StallEvent{Kind: agents.StallAssignedNotStarted, Silence: 5 * time.Minute}, "Builder 1 (builder)", task, "",
			"Builder 1 (builder) has not started on task 1.2, Build the parser, 5 minutes after it got it."},
		{"Replaced", agents.StallEvent{Kind: agents.StallReplaced, Stalls: 3}, "Builder 1 (builder)", task, "",
			"Builder 1 (builder) stalled 3 times in a row, so LGTM Studio stopped it and returned task 1.2, Build the parser, to the queue."},
		{"ReplacedWithoutTask", agents.StallEvent{Kind: agents.StallReplaced, Stalls: 2}, "Builder 1 (builder)", board.TaskRef{}, "",
			"Builder 1 (builder) stalled 2 times in a row, so LGTM Studio stopped it."},
		{"TeamClosed", agents.StallEvent{Kind: agents.StallTeamClosed, Silence: time.Hour}, "Team lead 1", board.TaskRef{}, "Team 1",
			"Team 1 was idle for 60 minutes with no queued or claimed task, so LGTM Studio stopped its agents. Its branch stays."},
	} {
		if got := stallEventText(c.event, c.who, c.task, c.team); got != c.want {
			t.Errorf("%s: the notice was %q, want %q.", c.name, got, c.want)
		}
	}

	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_stall_requeue"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	// The store's own schema holds the change feed that the requeue records into.
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatalf("The store's schema could not be made: %v", err)
	}
	var requeued, none string
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, import_request_id text, kind text);
INSERT INTO projects VALUES ('p1', NULL), ('p2', 'import');
CREATE TABLE sprints (id text PRIMARY KEY, repository_id text NOT NULL);
CREATE TABLE tasks (id text PRIMARY KEY, project_id text NOT NULL, sprint_id text NOT NULL, state text NOT NULL, holder_agent_id text);
INSERT INTO sprints VALUES ('s1', 'r1'), ('s2','r2');
INSERT INTO tasks VALUES ('t3','p2','s2','claimed','builder-3');
INSERT INTO tasks VALUES ('t1', 'p1', 's1', 'claimed', 'builder-1'), ('t2', 'p1', 's1', 'review', 'builder-2')`); err != nil {
			return err
		}
		if requeued, err = RequeueHeldTask(ctx, tx, "builder-1"); err != nil {
			return err
		}
		if id, err := RequeueHeldTask(ctx, tx, "builder-3"); err != nil || id != "" {
			t.Fatalf("Released an import claim before stop confirmation: %q, %v", id, err)
		}
		none, err = RequeueHeldTask(ctx, tx, "builder-2")
		return err
	}); err != nil {
		t.Fatalf("The requeue failed: %v", err)
	}
	if requeued != "t1" || none != "" {
		t.Fatalf("The requeue returned %q and %q, want t1 and nothing for a task in review.", requeued, none)
	}
	var queued bool
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT state = 'queued' AND holder_agent_id IS NULL FROM tasks WHERE id = 't1'").Scan(&queued)
	}); err != nil || !queued {
		t.Fatalf("The replaced worker's task did not return to the queue (%v).", err)
	}
}
