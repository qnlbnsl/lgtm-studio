package agents

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type repositoryChatCommands struct{ resumeCommandFixture }

func (repositoryChatCommands) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return true, nil
}

func TestRepositoryChatProjectNotices(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	parent := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
	chat := f.seedCountLead(t, parent.machine, "working", true)
	storetest.Exec(t, f.observer, `UPDATE agents SET role='repository_chat', chat_id=$2,
    project_id=$3, started_by_agent_id=$4, name='Repository chat' WHERE id=$1`, chat, recordsID(t), parent.project, parent.agent)
	s := projects.NewService(f.db, nil, f.registry, repositoryChatCommands{resumeCommandFixture{f.commands}}, nil, t.Context())
	s.SetAgentLifecycle(f.service)
	var work projects.AgentProjectStarted
	f.apply(t, parent.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyIsolation(ctx, tx, parent.machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}, time.Now()); err != nil {
			return err
		}
		var err error
		work, err = s.StartAgentProject(ctx, tx, projects.AgentProjectStart{
			MachineID: parent.machine, RepositoryID: parent.repository, StartedBy: chat,
			Goal: "Import the data", Harness: "claude", Permission: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		})
		if err != nil {
			t.Errorf("StartAgentProject: %v", err)
		}
		return err
	})
	if !storetest.Scalar[bool](t, f.observer, `SELECT p.started_by_agent_id=$2 AND a.started_by_agent_id=$3
FROM projects p JOIN agents a ON a.id=p.lead_agent_id WHERE p.id=$1`, work.ProjectID, chat, parent.agent) {
		t.Error("The project must remember the calling chat and its lead must report to the repository agent.")
	}

	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		if change.LeadID != parent.agent {
			t.Error("Wrong project parent.")
		}
		if err := f.service.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, "Project status"); err != errMessageInvalid {
			t.Error("A direct notice bypassed the board.")
		}
		return nil
	})
	storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', active_turn=NULL, chat_idle_since=now() WHERE id=$1", chat)
	lead := reportLead{agent: work.LeadID, project: work.ProjectID, machine: parent.machine, run: recordsID(t),
		start: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", work.LeadID)}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(lead.run))
	})
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if !storetest.Scalar[bool](t, f.observer, "SELECT state='idle' AND chat_idle_since IS NOT NULL FROM agents WHERE id=$1", chat) {
		t.Error("A project notice woke its originating chat.")
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET state='stopped', active_turn=NULL, holds_folder=false, chat_retired=true WHERE id=$1", chat)
	f.endAgent(t, lead, true)
	if got := storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM thread_items
WHERE agent_id=$1 AND origin='notice' AND origin_agent_id=$2`, parent.agent, work.LeadID); got != 0 {
		t.Errorf("The repository agent got %d unkeyed notices.", got)
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM agent_waiting_notices WHERE lead_id=$1)", chat) {
		t.Error("A notice was queued for a retired chat.")
	}
}

// Exercise upgrades of both stores with a project from before the routing fix.
// A direct message from the same lead belongs to the chat even after retirement.
func TestRepositoryChatNoticeUpgrade(t *testing.T) {
	t.Parallel()
	before := fstest.MapFS{}
	all := Migrations()
	names, err := fs.Glob(all.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_repository_chat_notices.sql") {
			break
		}
		sql, err := fs.ReadFile(all.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: sql}
	}
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var db *store.Store
			var err error
			if backend == "SQLite" {
				db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "test.db"))
			} else {
				db, err = store.Open(ctx, storetest.NewDatabase(t, "repository_chat_notices"), store.ConnectionPolicy{})
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			if err := db.Migrate(ctx, store.Migrations{Part: all.Part, Files: before}); err != nil {
				t.Fatal(err)
			}
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, last_turn,
    holds_folder, last_item_number, thread_revision, state_thread_revision, role, started_by_agent_id, chat_id, chat_retired)
VALUES ('parent', 'repo', 'm', 'Repository', 'claude', 1, 'idle', 1, true, 1, 1, 1, 'lead', NULL, NULL, false),
       ('chat', 'repo', 'm', 'Chat', 'claude', 1, 'stopped', 1, false, 1, 1, 1, 'repository_chat', 'parent', 'c', true),
       ('child', 'work', 'm', 'Work', 'claude', 1, 'idle', 1, true, 1, 1, 1, 'lead', 'chat', NULL, false)`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, worker_id, origin, text)
VALUES ('m', 'chat', 'child', 'notice', 'Status'), ('m', 'chat', 'child', 'agent', 'Direct')`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx, all); err != nil {
				t.Fatal(err)
			}
			var correct bool
			err = db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, `
SELECT (SELECT started_by_agent_id FROM agents WHERE id='child') = 'parent'
   AND (SELECT lead_id FROM agent_waiting_notices WHERE origin='notice') = 'parent'
   AND (SELECT lead_id FROM agent_waiting_notices WHERE origin='agent') = 'chat'`).Scan(&correct)
			})
			if err != nil || !correct {
				t.Fatalf("Upgrade failed to repair the lead and its notice while preserving direct messages: %v", err)
			}
		})
	}
}
