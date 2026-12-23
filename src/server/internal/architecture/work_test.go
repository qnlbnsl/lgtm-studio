package architecture

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// teamsStore opens a store with the real migrations of the parts that Architecture reads, and with
// those of the Board and Workflow parts over a stand-in of the agents table, whose part cannot be
// imported here.
func teamsStore(t *testing.T, postgres bool) *store.Store {
	t.Helper()
	var db *store.Store
	var err error
	if postgres {
		db, err = store.Open(t.Context(), storetest.NewDatabase(t, "architecture"), store.ConnectionPolicy{})
	} else {
		db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
	}
	if err != nil {
		t.Fatalf("The store could not be opened: %v", err)
	}
	t.Cleanup(db.Close)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL,
    name text NOT NULL, role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL, start_id text, holds_folder boolean NOT NULL DEFAULT false)`)
		return err
	}); err != nil {
		t.Fatalf("The stand-in of the agents table could not be made: %v", err)
	}
	parts := fixtureMigrations()
	parts = append(parts[:len(parts)-1], board.Migrations(), workflow.Migrations(), Migrations())
	if err := db.Migrate(t.Context(), parts...); err != nil {
		t.Fatalf("The migrations could not be applied: %v", err)
	}
	return db
}

// withTeams makes a fixture whose service reads the teams' work with the real graph engine.
func withTeams(t *testing.T, postgres bool) *fixture {
	t.Helper()
	f := newFixtureOn(t, teamsStore(t, postgres))
	f.stop()
	f.real, f.teamWork = true, true
	f.restart()
	f.hub.set(func(h *fakeHub) { h.next = realScan(strings.Repeat("1", 40)) })
	return f
}

// addTask records a finished task of a sprint of a repository, as the Board part keeps it, with a
// finish event for each commit.
func (f *fixture) addTask(repositoryID, sprintID string, sprint int, task, kind int, title, goal, summary string, commits ...string) string {
	f.t.Helper()
	id := newID(f.t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sprints WHERE id = $1`, sprintID).Scan(&known); err != nil {
			return err
		}
		if known == 0 {
			sum := sha256.Sum256([]byte("workflow"))
			if _, err := tx.Exec(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ($1, $2, $3, $4, 'Sprint', $5, 2, 'build', 2, 1, $6, '', $7)`,
				sprintID, "project-"+repositoryID, repositoryID, sprint, goal, []string{}, sum[:]); err != nil {
				return err
			}
		}
		var last *string
		if len(commits) > 0 {
			last = &commits[len(commits)-1]
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity, state,
    summary, commit, added_by_owner, last_event_number)
VALUES ($1, $2, $3, $4, $5, 'The brief.', $6, $7, $7, '', 1, 'done', $8, $9, false, $10)`,
			id, "project-"+repositoryID, sprintID, task, title, kind, []string{}, summary, last, len(commits)); err != nil {
			return err
		}
		for i, commit := range commits {
			if _, err := tx.Exec(ctx, `INSERT INTO task_events (task_id, number, kind, by_owner, outcome, commit) VALUES ($1, $2, 5, false, 1, $3)`,
				id, i+1, commit); err != nil {
				return err
			}
		}
		return nil
	})
	return id
}

// TestRecentWorkFollowsTheCommitsOfATeamsTasks checks that a refresh asks the runner for the
// commits since the graph before it, and groups a changed file under the task of the repository
// whose recorded commit touched it. A file that no such task explains stays without a task: an
// uncommitted file, a file of a commit that no task recorded, and a file of a commit that only a
// task of another repository or a review names. What the person asked for appears only for a task
// that the person added, in the words of its brief, and never as the sprint goal. Each changed card
// carries only the note that the agent wrote for it: two cards of one task get two different notes,
// a note that another card carries or that copies the task's words is refused, and a card without
// an accepted note shows none.
func TestRecentWorkFollowsTheCommitsOfATeamsTasks(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		first := f.succeed(false)
		before := strings.Repeat("1", 40)
		if got := f.hub.starts[0].GetSinceRevision(); got != "" {
			t.Fatalf("The first analysis asked for the commits since %q.", got)
		}
		ours, theirs, nobody, asked := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("e", 40)
		goal := "Customers can ask for a refund. The rest of the goal."
		sprint := newID(t)
		built := f.addTask(f.repo, sprint, 3, 2, 1, "Take refunds", goal,
			"The server takes refunds.\nIt keeps them in the order store.", strings.Repeat("d", 40), ours)
		wanted := f.addTask(f.repo, sprint, 3, 3, 1, "Show refunds", goal, "The website shows refunds.", asked)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE tasks SET added_by_owner = true, brief = 'Show each refund on the order page. Keep it short.' WHERE id = $1`, wanted)
			return err
		})
		f.addTask(f.repo, newID(t), 4, 1, 3, "Review refunds", "A review.", "The review passed.", theirs)
		f.addTask(f.other, newID(t), 1, 1, 1, "Another repository", "Elsewhere.", "Another repository changed.", theirs)

		refund := &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: "new"}
		next := realScan(strings.Repeat("2", 40), refund)
		// Only the added file, the store, the runner and the server's entry differ from the first scan.
		for _, file := range next.GetFiles() {
			switch file.GetPath() {
			case "server/orders/refund.go":
			case "server/main.go", "server/orders/store.go", "web/src/api/client.ts":
				file.Hash = "changed"
			default:
				file.Hash = before + file.GetPath()
			}
		}
		next.Dirty, next.DirtyPaths = true, []string{"web/src/main.tsx"}
		next.CommitsSince = before
		next.Commits = []*linkv1.ArchitectureScanCommit{
			{Hash: asked, Paths: []string{"web/src/api/client.ts"}},
			{Hash: theirs, Paths: []string{"server/main.go"}},
			{Hash: nobody, Paths: []string{"web/logo.png"}},
			{Hash: ours, Paths: []string{"server/orders/refund.go", "server/orders/store.go"}},
		}
		f.hub.set(func(h *fakeHub) { h.next = next })
		// The refresh runs the agent, which describes the files and writes the notes.
		job := f.startJob(true, true)
		f.planning(job.GetId())
		if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %v", result)
		}
		f.until("the job describes", func() bool { return f.job(job.GetId()).describing() })
		refreshed := f.job(job.GetId())
		if got := f.hub.starts[len(f.hub.starts)-1].GetSinceRevision(); got != before {
			t.Fatalf("The refresh asked for the commits since %q, want the commit of graph %s.", got, first.graphID)
		}
		if refreshed.notesNeeded != 3 || refreshed.notesDone != 0 {
			t.Fatalf("The refresh needs %d notes and has %d, want 3 and 0.", refreshed.notesNeeded, refreshed.notesDone)
		}

		summary, err := f.summary(f.repo, refreshed.graphID)
		if err != nil {
			t.Fatal(err)
		}
		tasks := map[string]string{}
		for _, change := range summary.GetRecentChanges() {
			tasks[change.GetPath()] = change.GetTaskId()
		}
		if tasks["server/orders/refund.go"] != built || tasks["server/orders/store.go"] != built || tasks["web/src/api/client.ts"] != wanted {
			t.Errorf("The changed files belong to the wrong tasks: %v", tasks)
		}
		for _, other := range []string{"server/main.go", "web/src/main.tsx"} {
			if task, listed := tasks[other]; !listed || task != "" {
				t.Errorf("The change of %s belongs to %q, listed %v; no task of this repository explains it.", other, task, listed)
			}
		}
		work := map[string]*lgtmv1.ArchitectureWork{}
		for _, w := range summary.GetRecentWork() {
			work[w.GetTaskId()] = w
		}
		if len(work) != 2 {
			t.Fatalf("The recent work = %v", summary.GetRecentWork())
		}
		if w := work[built]; w.GetLabel() != "3.2" || w.GetTitle() != "Take refunds" || w.GetAsked() != "" ||
			w.GetDone() != "The server takes refunds." || w.GetChanges() != 2 || len(w.GetCommits()) != 1 || w.GetCommits()[0] != ours {
			t.Errorf("The lead's task of the recent work = %v; the sprint goal is no request of the person.", w)
		}
		if w := work[wanted]; w.GetAsked() != "Show each refund on the order page." || w.GetChanges() != 1 {
			t.Errorf("The person's task of the recent work = %v", w)
		}
		note := func(path string) string {
			item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: refreshed.graphID, ItemId: path}))
			if err != nil {
				t.Fatal(err)
			}
			return item.Msg.GetItem().GetCard().GetChangeNote()
		}
		// Without an accepted note, no card shows one, and none falls back to the task's words.
		for _, path := range []string{"server/orders/refund.go", "server/orders/store.go", "server/main.go"} {
			if got := note(path); got != "" {
				t.Errorf("The card of %s notes %q before the agent wrote any note.", path, got)
			}
		}
		refundNote := "Takes a refund that a customer asks for, so that the order service can pay it back."
		storeNote := "Keeps each refund beside its order, so that a refund is never paid twice."
		for _, c := range []struct{ item, note, says string }{
			{"server/orders/refund.go", "Customers can ask for a refund.", "copies the words of the task"},
			{"server/orders/refund.go", "The server takes refunds. It keeps them in the order store.", "copies the words of the task"},
			{"server/main.go", "Starts the server with refunds switched on for every customer.", "names no card that changed"},
		} {
			result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: c.item, Note: c.note})
			if result.GetAccepted() || !strings.Contains(result.GetText(), c.says) {
				t.Errorf("The note %q of %s was not refused for %q: %q", c.note, c.item, c.says, result.GetText())
			}
		}
		if result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: "server/orders/refund.go", Note: refundNote},
			&linkv1.ArchitectureChangeNote{Item: "server/orders/store.go", Note: refundNote}); result.GetAccepted() ||
			!strings.Contains(result.GetText(), "Another card carries the same note") {
			t.Errorf("A note that another card carries was accepted: %q", result.GetText())
		}
		if result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: "server/orders/store.go", Note: storeNote}); !result.GetAccepted() {
			t.Fatalf("The note of the store was refused: %q", result.GetText())
		}
		if got := note("server/orders/refund.go"); got != refundNote {
			t.Errorf("The card of the added file notes %q, want its own note.", got)
		}
		if got := note("server/orders/store.go"); got != storeNote {
			t.Errorf("The card of the store notes %q, want its own note.", got)
		}
		for _, path := range []string{"server/main.go", "web/src/api/client.ts"} {
			if got := note(path); got != "" {
				t.Errorf("The card of %s, which has no accepted note, notes %q.", path, got)
			}
		}
		if job := f.job(job.GetId()); job.notesDone != 2 {
			t.Errorf("The job counts %d notes, want 2.", job.notesDone)
		}
		// A note is stored for the graph of this repository only.
		if got := f.count(`SELECT count(*) FROM architecture_change_notes WHERE repository_id = $1 AND graph_id = $2`, f.repo, refreshed.graphID); got != 2 {
			t.Errorf("The graph holds %d notes, want 2.", got)
		}
		if got := f.count(`SELECT count(*) FROM architecture_change_notes WHERE repository_id = $1`, f.other); got != 0 {
			t.Errorf("The other repository holds %d notes.", got)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, withTeams(t, false))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, withTeams(t, true))
	})
}
