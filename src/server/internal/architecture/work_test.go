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

// TestRecentWorkFollowsTheCommitsOfATeamsTasks checks that a refresh asks the client for the
// commits since the graph before it, and groups a changed file under the task of the repository
// whose recorded commit touched it. A file that no such task explains stays without a task: an
// uncommitted file, a file of a commit that no task recorded, and a file of a commit that only a
// task of another repository or a review names.
func TestRecentWorkFollowsTheCommitsOfATeamsTasks(t *testing.T) {
	test := func(t *testing.T, f *fixture) {
		first := f.succeed(false)
		before := strings.Repeat("1", 40)
		if got := f.hub.starts[0].GetSinceRevision(); got != "" {
			t.Fatalf("The first analysis asked for the commits since %q.", got)
		}
		ours, theirs, nobody := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
		built := f.addTask(f.repo, newID(t), 3, 2, 1, "Take refunds", "Customers can ask for a refund. The rest of the goal.",
			"The server takes refunds.\nIt keeps them in the order store.", strings.Repeat("d", 40), ours)
		f.addTask(f.repo, newID(t), 4, 1, 3, "Review refunds", "A review.", "The review passed.", theirs)
		f.addTask(f.other, newID(t), 1, 1, 1, "Another repository", "Elsewhere.", "Another repository changed.", theirs)

		refund := &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: "new"}
		next := realScan(strings.Repeat("2", 40), refund)
		// Only the added file and the server's entry differ from the first scan.
		for _, file := range next.GetFiles() {
			switch file.GetPath() {
			case "server/orders/refund.go":
			case "server/main.go":
				file.Hash = "changed"
			default:
				file.Hash = before + file.GetPath()
			}
		}
		next.Dirty, next.DirtyPaths = true, []string{"web/src/main.tsx"}
		next.CommitsSince = before
		next.Commits = []*linkv1.ArchitectureScanCommit{
			{Hash: theirs, Paths: []string{"server/main.go"}},
			{Hash: nobody, Paths: []string{"web/logo.png"}},
			{Hash: ours, Paths: []string{"server/orders/refund.go"}},
		}
		f.hub.set(func(h *fakeHub) { h.next = next })
		refreshed := f.succeed(true)
		if got := f.hub.starts[len(f.hub.starts)-1].GetSinceRevision(); got != before {
			t.Fatalf("The refresh asked for the commits since %q, want the commit of graph %s.", got, first.graphID)
		}

		summary, err := f.summary(f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks := map[string]string{}
		for _, change := range summary.GetRecentChanges() {
			tasks[change.GetPath()] = change.GetTaskId()
		}
		if tasks["server/orders/refund.go"] != built {
			t.Errorf("The added file belongs to %q, want the task %s: %v", tasks["server/orders/refund.go"], built, tasks)
		}
		for _, other := range []string{"server/main.go", "web/src/main.tsx"} {
			if task, listed := tasks[other]; !listed || task != "" {
				t.Errorf("The change of %s belongs to %q, listed %v; no task of this repository explains it.", other, task, listed)
			}
		}
		work := summary.GetRecentWork()
		if len(work) != 1 {
			t.Fatalf("The recent work = %v", work)
		}
		if w := work[0]; w.GetTaskId() != built || w.GetLabel() != "3.2" || w.GetTitle() != "Take refunds" || w.GetAsked() != "Customers can ask for a refund." ||
			w.GetDone() != "The server takes refunds." || w.GetChanges() != 1 || len(w.GetCommits()) != 1 || w.GetCommits()[0] != ours {
			t.Errorf("The task of the recent work = %v", w)
		}
		note := func(path string) string {
			item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: refreshed.graphID, ItemId: path}))
			if err != nil {
				t.Fatal(err)
			}
			return item.Msg.GetItem().GetCard().GetChangeNote()
		}
		if got := note("server/orders/refund.go"); got != "The server takes refunds." {
			t.Errorf("The card of the added file notes %q.", got)
		}
		if got := note("server/main.go"); got != "" {
			t.Errorf("The card of a change that no task explains notes %q.", got)
		}
	}
	t.Run("sqlite", func(t *testing.T) { test(t, withTeams(t, false)) })
	t.Run("postgres", func(t *testing.T) { test(t, withTeams(t, true)) })
}
