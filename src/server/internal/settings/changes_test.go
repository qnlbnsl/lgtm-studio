package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

// An approved suggestion becomes a revision that the owner edits, reverts and withdraws. A start
// gets the revision in force for its repository and its profile, or the one of its sprint.
func TestAppliedChanges(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var db *store.Store
			if engine == "SQLite" {
				var err error
				if db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "changes.db")); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
				if err = db.Migrate(ctx, Migrations(), changes.Migrations()); err != nil {
					t.Fatal(err)
				}
			} else {
				db = migrated.NewStore(t, "changes", Migrations(), changes.Migrations())
			}
			f := &closingFixture{t: t, db: db, service: NewService(db, nil, nil, ctx, Options{})}
			f.exec("CREATE TABLE projects(id text PRIMARY KEY,repository_id text)")
			f.exec("CREATE TABLE repositories(id text PRIMARY KEY,removed boolean NOT NULL)")
			f.exec("INSERT INTO projects VALUES('project','repo'),('other-project','other')")
			f.exec("INSERT INTO repositories VALUES('repo',false),('other',false),('gone',true)")
			f.exec("INSERT INTO session_reports (id,agent_id,project_id,outcome,what_went_wrong,prevention,improvement,automatic,repository_id,category,proposal,suggestion_head,review_number) VALUES ('report','','','Failed','','','Seed it',false,'repo','rule','Seed the database',true,1)")

			approve := func(apply *v1.InstructionText) error {
				req := connect.NewRequest(&v1.ApproveSessionSuggestionRequest{Id: "report", Suggestion: "Seed the database", Apply: apply})
				req.Header().Set("Lgtm-Request-Key", newTestKey(t))
				_, err := f.service.ApproveSessionSuggestion(ctx, req)
				return err
			}
			save := func(id string, revision uint32, content *v1.InstructionText) error {
				req := connect.NewRequest(&v1.SaveInstructionChangeRequest{Id: id, Revision: revision, Content: content})
				req.Header().Set("Lgtm-Request-Key", newTestKey(t))
				_, err := f.service.SaveInstructionChange(ctx, req)
				return err
			}
			list := func(repository string) []*v1.InstructionChange {
				t.Helper()
				reply, err := f.service.ListInstructionChanges(ctx, connect.NewRequest(&v1.ListInstructionChangesRequest{RepositoryId: repository}))
				if err != nil {
					t.Fatal(err)
				}
				return reply.Msg.Changes
			}
			var due []changes.Applied
			start := func(project, profile string, at time.Time) string {
				t.Helper()
				f.write(func(ctx context.Context, tx *store.Tx) (err error) {
					due, err = changes.ForStart(ctx, tx, project, profile, at)
					return err
				})
				return changes.Section(due)
			}
			refused := func(err error, want string) {
				t.Helper()
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
					t.Fatalf("The refusal is %v, want %q.", err, want)
				}
			}

			// A refused text leaves the suggestion pending.
			refused(approve(&v1.InstructionText{Text: " "}), "1 to 2,000 bytes")
			refused(approve(&v1.InstructionText{Text: "Seed it.", RepositoryId: "gone"}), "a repository that Studio has")
			if err := approve(&v1.InstructionText{Text: "Seed the database first.\nThen test.", RepositoryId: "repo", Profile: "test-writer"}); err != nil {
				t.Fatal(err)
			}
			change := list("repo")[0]
			if change.Suggestion != "Seed the database" || len(change.Revisions) != 1 || len(list("other")) != 0 || len(list("")) != 1 {
				t.Fatalf("The saved change is %v.", change)
			}
			const first = "## Changes that the owner approved\n\n- Seed the database first.\n  Then test."
			if got := start("project", "test-writer", time.Time{}); got != first {
				t.Fatalf("The next run is told %q.", got)
			}
			if start("project", "builder", time.Time{}) != "" || start("other-project", "test-writer", time.Time{}) != "" {
				t.Fatal("The change reached another profile or repository.")
			}
			// The page shows the receipt after the machine fetched the text, and not before.
			start("project", "test-writer", time.Time{})
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return changes.SaveStart(ctx, tx, "tester-1", "start-1", due, false)
			})
			if r := list("")[0].Revisions[0]; r.Received != 0 || r.LastAgentId != "" {
				t.Fatalf("A start that fetched nothing counts as received: %v.", r)
			}
			f.write(func(ctx context.Context, tx *store.Tx) error { return changes.Received(ctx, tx, "start-1") })
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return changes.SaveStart(ctx, tx, "tester-2", "start-2", due, true)
			})
			if r := list("")[0].Revisions[0]; r.Received != 1 || r.LastAgentId != "tester-1" || r.LastReceivedAt == nil || r.LeftOut != 1 {
				t.Fatalf("The receipt is %v.", r)
			}

			sprint := time.Now()
			time.Sleep(20 * time.Millisecond)
			if err := save(change.Id, 1, &v1.InstructionText{Text: "Seed it."}); err != nil {
				t.Fatal(err)
			}
			refused(save(change.Id, 1, &v1.InstructionText{Text: "Late."}), "newer revision")
			refused(save("unknown", 1, &v1.InstructionText{Text: "Late."}), "newer revision")
			if start("other-project", "builder", time.Time{}) != "## Changes that the owner approved\n\n- Seed it." || start("project", "test-writer", sprint) != first {
				t.Fatal("The edit did not widen its scope, or a running sprint lost its revision.")
			}
			refused(save(change.Id, 2, &v1.InstructionText{Text: strings.Repeat("a", 2001)}), "1 to 2,000 bytes")

			// A revert is a new revision with the earlier content, and a withdrawal is one without.
			if err := save(change.Id, 2, change.Revisions[0].Content); err != nil {
				t.Fatal(err)
			}
			if start("project", "test-writer", time.Time{}) != first || start("project", "builder", time.Time{}) != "" {
				t.Fatal("The revert did not restore the first revision.")
			}
			if err := save(change.Id, 3, nil); err != nil {
				t.Fatal(err)
			}
			if start("project", "test-writer", time.Time{}) != "" {
				t.Fatal("A withdrawn change is still told.")
			}
			if revisions := list("")[0].Revisions; len(revisions) != 4 || revisions[0].Number != 4 || revisions[0].Content != nil || revisions[3].Received != 1 {
				t.Fatalf("The history is %v.", revisions)
			}

			// The changes of one start stay within their room.
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return changes.Save(ctx, tx, "", 0, "One", &v1.InstructionText{Text: strings.Repeat("a", 2000), Profile: "builder"})
			})
			refused(save(change.Id, 4, &v1.InstructionText{Text: strings.Repeat("b", 2000)}), "longer than 3,500 bytes")
			if err := save(change.Id, 4, &v1.InstructionText{Text: strings.Repeat("b", 2000), Profile: "reviewer"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func newTestKey(t *testing.T) string {
	t.Helper()
	key, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return key
}
