package agents

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestDeletedProjectRemovesItsAgents(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	migrateBoard(t, f)
	lead := f.leadReport
	worker, err := f.start(t, WorkerStart{
		LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE requests (id text PRIMARY KEY, project_id text NOT NULL)"); err != nil {
			return err
		}
		// Each sprint leaves two watches. The deletion must fit even when it exceeds the
		// store's limit on individual feed references.
		if _, err := tx.Exec(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank,
    depends_on, plan, workflow_sha256)
SELECT 'sprint-' || n, $1, $2, n, 'Sprint ' || n, 'Keep the project history.', 2, 'done', 4, n,
    '{}', '', decode(repeat('00', 32), 'hex')
FROM generate_series(1, 130) n`, lead.project, lead.repository); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
UPDATE projects SET kind = 'work', merge_target = 'main', branch = 'work', archived = true WHERE id = $1`, lead.project)
		return err
	})
	for _, id := range []string{lead.agent, worker.ID} {
		if f.record(t, id).GetProjectId() != lead.project {
			t.Fatal("The agent did not belong to the archived project.")
		}
	}

	before := recordsFeedHead(t, f.observer)
	req := connect.NewRequest(&webv1.DeleteProjectRequest{ProjectId: lead.project})
	req.Header().Set("Lgtm-Request-Key", actionKey(t))
	if _, err := f.projects.DeleteProject(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{lead.agent, worker.ID} {
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM feed WHERE position > $1 AND topic = 'agents' AND key = $2 AND change = 'removed')`, before, id) {
			t.Errorf("The agent %s had no removal on the feed.", id)
		}
		_, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", id))
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("Loading agent %s returned %v, want no row.", id, err)
		}
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 2 FROM agents WHERE project_id = $1 AND id IN ($2, $3)`, lead.project, lead.agent, worker.ID) {
		t.Error("Deleting the project discarded its stored agents.")
	}
	if count := storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM feed WHERE position > $1 AND change = 'removed' AND
    ((topic = 'sprints' AND scope = $2) OR (topic = 'repository_sprints' AND scope = $3))`,
		before, lead.project, lead.repository); count != 260 {
		t.Errorf("The sprint watches received %d removals, want 260.", count)
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT NOT EXISTS (SELECT FROM link_commands WHERE machine_id = $1 AND action = 'stop_agent')`, lead.machine) {
		t.Error("Deleting the project sent a stop command.")
	}
}
