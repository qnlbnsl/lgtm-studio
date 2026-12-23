package actions

import (
	"context"
	"errors"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAgentActionUsesItsEffectiveCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE agents ADD COLUMN checkout_folder_id text, ADD COLUMN started_by_agent_id text;
INSERT INTO repository_folders VALUES ('f2', 'r1', '`+desk+`', '/work/held');
INSERT INTO agents (id, project_id, machine_id) VALUES ('repo-lead', 'repo-project', '`+desk+`');
INSERT INTO projects (id, repository_id, lead_agent_id, kind, folder_id, machine_id)
VALUES ('repo-project', 'r1', 'repo-lead', 'repository', 'f2', '`+desk+`');
UPDATE projects SET folder_id = 'f2' WHERE id = 'p1';
UPDATE agents SET branch = NULL, worktree_path = NULL, started_by_agent_id = '`+lead+`' WHERE id = '`+worker+`';
INSERT INTO agents (id, project_id, machine_id, checkout_folder_id, started_by_agent_id)
VALUES ('main-worker', 'p1', '`+laptop+`', 'f1', '`+lead+`'),
       ('wrong-machine', 'p1', '`+laptop+`', 'f2', '`+lead+`');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.list(place{projectID: "p1"})
	f.list(place{repositoryID: "r1"})
	for _, test := range []struct {
		agent, project, branch, checkout, machine string
	}{
		{"repo-lead", "", "main", "/work/held", desk},
		{worker, "p1", "lgtm/shop", "/work/trees/lead", desk},
		{"main-worker", "p1", "main", "/work/shop", laptop},
		{"wrong-machine", "", "", "", ""},
	} {
		t.Run(test.agent, func(t *testing.T) {
			// Serial. The cases share the checkout and its state.
			var run *webv1.ActionRun
			err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				var err error
				run, err = f.part.StartForAgent(ctx, tx, test.agent, &linkv1.RunActionRequest{Path: checkYml, Commit: headOne})
				return err
			})
			if test.checkout == "" {
				if !errors.Is(err, errNoAgent) {
					t.Fatalf("The agent without a checkout for its machine returned %v, %v.", run, err)
				}
				return
			}
			if err != nil || run.GetProjectId() != test.project || run.GetRepositoryId() != "r1" ||
				run.GetBranch() != test.branch || run.GetRunnerId() != test.machine {
				t.Fatalf("The queued run was %v, %v.", run, err)
			}
			if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				record, err := readRunRecord(ctx, tx, run.GetId(), false)
				if err == nil && record.checkoutPath != test.checkout {
					t.Errorf("The checkout was %q, want %q.", record.checkoutPath, test.checkout)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
