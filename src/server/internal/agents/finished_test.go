package agents

import (
	"context"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The server ends a finished agent only when nothing that a stop would end is open: a request or a
// dialog that waits for the owner, a message or an answer of the owner that the agent did not read, and a
// change of its run mode or its sign-in. A notice of Studio stays stored for a stopped agent, so it does
// not hold the agent back.
func TestFinishedAgentKeepsWhatAStopWouldEnd(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	f.withWorkflows(t)
	lead := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE agents SET state = 'idle', active_turn = NULL WHERE id = $1", lead.agent)
	stop := func() (keeps string) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) (err error) {
			keeps, err = f.service.StopFinished(ctx, tx, lead.agent)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return keeps
	}
	const answer, message, full = "waits for the owner's answer", "has a message of the owner to answer", "as many agents as its limit"
	for _, c := range []struct{ name, change, undo, keeps string }{
		{"a request", "", "", answer},
		{"a dialog", "UPDATE agents SET start_mode = 2, terminal_state = 5, terminal_dialog_text = 'Confirm', terminal_waiting_since = clock_timestamp(), terminal_dialog_shown = true WHERE id = $1",
			"UPDATE agents SET start_mode = 1, terminal_state = 0, terminal_dialog_text = NULL, terminal_waiting_since = NULL, terminal_dialog_shown = false WHERE id = $1", answer},
		{"a queued message", "INSERT INTO agent_waiting_messages (agent_id, item, start_id, usage_held) SELECT id, 1, start_id, true FROM agents WHERE id = $1",
			"DELETE FROM agent_waiting_messages WHERE agent_id = $1", message},
		{"an answer on its way", "INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text) SELECT machine_id, id, 'owner', 'Yes.' FROM agents WHERE id = $1",
			"DELETE FROM agent_waiting_notices WHERE lead_id = $1", message},
		{"a new run mode", "UPDATE agents SET handoff_mode = 2 WHERE id = $1", "UPDATE agents SET handoff_mode = NULL WHERE id = $1", full},
		{"a new sign-in", "UPDATE agents SET sign_in_id = id, sign_in_revision = 1, sign_in_renewal = 'waiting' WHERE id = $1",
			"UPDATE agents SET sign_in_id = NULL, sign_in_revision = NULL, sign_in_renewal = NULL WHERE id = $1", full},
	} {
		if c.change == "" {
			f.service.RegisterRequestHooks(RequestHooks{Waits: func(context.Context, machines.Querier, []string) (map[string][]RequestWait, error) {
				return map[string][]RequestWait{lead.agent: {{ID: "request"}}}, nil
			}})
		} else {
			storetest.Exec(t, f.observer, c.change, lead.agent)
		}
		if keeps := stop(); !strings.Contains(keeps, c.keeps) {
			t.Fatalf("The agent with %s was answered with %q.", c.name, keeps)
		}
		f.requireStops(t, lead, 0)
		f.service.RegisterRequestHooks(RequestHooks{})
		if c.undo != "" {
			storetest.Exec(t, f.observer, c.undo, lead.agent)
		}
	}
	storetest.Exec(t, f.observer, "INSERT INTO agent_waiting_notices (machine_id, lead_id, worker_id, text) SELECT machine_id, id, id, 'A notice.' FROM agents WHERE id = $1", lead.agent)
	if keeps := stop(); keeps != "" {
		t.Fatalf("The finished agent keeps its place: %q.", keeps)
	}
	stop()
	if commands := f.agentCommands(t, lead, "stop_agent"); len(commands) != 1 || !commands[0].GetStopAgent().GetKeepCheckout() {
		t.Fatalf("The machine got the stops %v, want one that keeps the checkout while the run goes on.", commands)
	}
}

// The question whether an agent left something open gives the same answer on SQLite and on PostgreSQL.
func TestUnfinishedOnBothDatabases(t *testing.T) {
	t.Parallel()
	mapStartStores(t, func(t *testing.T, db *store.Store) {
		service := NewService(db, nil, machines.NewRegistry(), nil, nil, nil, t.Context())
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			for _, seed := range []string{
				"INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Example', 'main', true)",
				`INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, archived, deleted)
VALUES ('project', 'repo', 'folder', 'desk', 'agent', 'Project', 'Goal', false, false)`,
				`INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    last_turn, last_item_number, thread_revision, state_thread_revision, role, architecture_chat)
VALUES ('agent', 'project', 'desk', 'Lead', 'claude', 1, 'idle', false, 'start', 'run', 1, 1, 1, 1, 'lead', false)`,
			} {
				if _, err := tx.Exec(ctx, seed); err != nil {
					return err
				}
			}
			for _, c := range []struct{ change, keeps string }{
				{"UPDATE agents SET name = 'Lead'", ""},
				{"UPDATE agents SET handoff_mode = 2", workflow.MachineFull},
				{"INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text) VALUES ('desk', 'agent', 'owner', 'Yes.')",
					"The machine is full, and Lead has a message of the owner to answer."},
			} {
				if _, err := tx.Exec(ctx, c.change); err != nil {
					return err
				}
				if keeps, err := service.unfinished(ctx, tx, "agent"); err != nil || keeps != c.keeps {
					t.Errorf("After %q the agent keeps its place with %q, %v, want %q.", c.change, keeps, err, c.keeps)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}
