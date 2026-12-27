package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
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
	storetest.Exec(t, f.observer, "UPDATE workflow_assignments SET step_id = 'do', attempt = 1 WHERE agent_id = $1", lead.agent)
	storetest.Exec(t, f.observer, "INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, started_at) SELECT run_id, 'do', 1, 'done', assigned_at FROM workflow_assignments WHERE agent_id = $1", lead.agent)
	run := storetest.Scalar[string](t, f.observer, "SELECT run_id FROM workflow_assignments WHERE agent_id = $1", lead.agent)
	stop := func() (keeps string) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) (err error) {
			keeps, err = f.service.StopFinished(ctx, tx, lead.agent, run)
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
		{"a dialog that is not confirmed yet", "UPDATE agents SET start_mode = 2, terminal_state = 5, terminal_dialog_text = 'Confirm', terminal_waiting_since = clock_timestamp() WHERE id = $1",
			"UPDATE agents SET start_mode = 1, terminal_state = 0, terminal_dialog_text = NULL, terminal_waiting_since = NULL WHERE id = $1", answer},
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
	if commands := f.agentCommands(t, lead, "stop_agent"); len(commands) != 1 || !commands[0].GetStopAgent().GetKeepCheckout() || !commands[0].GetStopAgent().GetMayRefuse() {
		t.Fatalf("The machine got the stops %v, want one that keeps the checkout while the run goes on, and that the runner may refuse.", commands)
	}

	// The owner stops the agent too. The runner then gets a stop that it cannot refuse.
	if err := f.commands.RegisterPart(link.PartHooks{CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{link.CommandStopAgent: f.service.SettleCommand}}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		machine, target, _, err := f.service.lockedTarget(ctx, tx, lead.agent)
		if err != nil {
			return err
		}
		return f.service.stopAgent(ctx, tx, machine, target)
	}); err != nil {
		t.Fatal(err)
	}
	if commands := f.agentCommands(t, lead, "stop_agent"); len(commands) != 1 || !commands[0].GetStopAgent().GetKeepCheckout() || commands[0].GetStopAgent().GetMayRefuse() {
		t.Fatalf("The machine got the stops %v after the owner's stop, want one that the runner cannot refuse.", commands)
	}
	f.ownerIntent(t, lead)
}

// The runner refused the stop of a finished agent, because its terminal has unsent text. The agent stays with
// that reason, and the server asks again after a minute and not before. A stop that the owner or a removed
// sign-in asked for meanwhile stays, whatever the runner said to the earlier one.
func TestRefusedStopOfAFinishedAgentOnBothDatabases(t *testing.T) {
	t.Parallel()
	const holds = "Its terminal has unsent text."
	for _, by := range []string{actionOwner, stopOwnerSignInRemoved} {
		t.Run(by, func(t *testing.T) {
			t.Parallel()
			mapStartStores(t, func(t *testing.T, db *store.Store) {
				service, change := finishedAgent(t, db)
				change([]string{"UPDATE agents SET start_mode = 2, writer_fence = 3 WHERE id = 'agent'"})
				stop := func() (keeps, intent string) {
					t.Helper()
					if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) (err error) {
						if keeps, err = service.StopFinished(ctx, tx, "agent", ""); err != nil {
							return err
						}
						return tx.QueryRow(ctx, "SELECT coalesce(max(owner_requested_by), '') FROM agent_stop_intents").Scan(&intent)
					}); err != nil {
						t.Fatal(err)
					}
					return keeps, intent
				}
				refuse := func() {
					t.Helper()
					if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						return service.ApplyAgentIdleClose(ctx, tx, finishedMachine, &linkv1.AgentIdleClose{AgentId: "agent", StartId: "start-agent", RunId: "run", WriterFence: 3,
							Outcome: linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, Cause: holds})
					}); err != nil {
						t.Fatal(err)
					}
				}
				if keeps, intent := stop(); keeps != "" || intent != stopOwnerFinished {
					t.Fatalf("The finished agent was answered with %q, and its stop is by %q.", keeps, intent)
				}
				refuse()
				for range 3 {
					if keeps, intent := stop(); !strings.Contains(keeps, holds) || intent != "" {
						t.Fatalf("The agent stays with %q, and its stop is by %q.", keeps, intent)
					}
				}
				change([]string{"UPDATE workflow_assignments SET stop_refused_at = '2026-01-01T00:00:00Z'"})
				if keeps, intent := stop(); keeps != "" || intent != stopOwnerFinished {
					t.Fatalf("After a minute the agent was answered with %q, and its stop is by %q.", keeps, intent)
				}
				if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					machine, target, _, err := service.lockedTarget(ctx, tx, "agent")
					if err != nil {
						return err
					}
					if by == actionOwner {
						return service.requestStop(ctx, tx, machine, target)
					}
					return service.stopForSignIn(ctx, tx, machine, signInAgent{ID: "agent", StartID: "start-agent"}, by)
				}); err != nil {
					t.Fatal(err)
				}
				refuse()
				if _, intent := stop(); intent != by {
					t.Fatalf("The later stop is by %q, want %q.", intent, by)
				}
			})
		})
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
					"No place is free, and Lead has a message of the owner to answer."},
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

// awayLink is the link to machines that are all away, so each stop is stored and waits.
type awayLink struct{ CommandLink }

func (awayLink) Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error) {
	return nil, nil
}

// The queue lists the finished agents in a read, and ends each of them in a later write. An agent whose
// work is not over any more in that write goes on, and so does the folder that it needs.
func TestStopFinishedLooksAgainOnBothDatabases(t *testing.T) {
	t.Parallel()
	const kept = "UPDATE agents SET state = 'stopped', holds_folder = false, branch = 'work', worktree_path = 'tree'"
	for name, c := range map[string]struct {
		before, between []string
		stops           int
	}{
		"nothing changed":                     {stops: 1},
		"the owner started it again":          {between: []string{"UPDATE agents SET created_at = '2030-01-01T00:00:00Z' WHERE id = 'agent'"}},
		"it got the work of a new run":        {between: []string{"UPDATE workflow_assignments SET run_id = 'next' WHERE agent_id = 'agent'"}},
		"nobody uses the folder":              {before: []string{kept}, stops: 1},
		"another agent uses the folder again": {before: []string{kept}, between: []string{"UPDATE agents SET state = 'idle', holds_folder = true WHERE id = 'other'"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			mapStartStores(t, func(t *testing.T, db *store.Store) {
				service, change := finishedAgent(t, db)
				change(c.before)
				var list []string
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
					list, err = workflow.Finished(ctx, tx, "", "", "")
					return err
				}); err != nil || !slices.Contains(list, "agent") {
					t.Fatalf("The list of the finished agents is %q, %v.", list, err)
				}
				change(c.between)
				if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					_, err := service.StopFinished(ctx, tx, "agent", "")
					return err
				}); err != nil {
					t.Fatal(err)
				}
				var stops, keeping int
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, "SELECT count(*), count(CASE WHEN keep_checkout THEN 1 END) FROM agent_stop_intents").Scan(&stops, &keeping)
				}); err != nil || stops != c.stops || keeping != 0 {
					t.Fatalf("%d stops wait for the machine and %d of them keep the checkout, %v, want %d and none.", stops, keeping, err, c.stops)
				}
			})
		})
	}
}

// A start on another machine finds that machine full. The end of a finished agent beside the lead would free
// nothing there, so the start names no agent's place and the lead stays.
func TestFullOtherMachineEndsNoAgentHere(t *testing.T) {
	t.Parallel()
	f, _, request := newRemoteWorker(t, 1, "")
	workflowtest.OtherWork(t, f.db)
	f.service.Workflows = workflow.NewService(f.db)
	var err error
	_ = f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err = f.service.StartWorker(ctx, tx, f.connected, request)
		return err
	})
	var full *NoPlace
	if !errors.As(err, &full) || full.Reason != workflow.MachineFull || full.Full != (workflow.Full{}) {
		t.Fatalf("The start on the full machine was answered with %+v, %v.", full, err)
	}
}

// A start on another machine is refused for a choice that this machine does not have. The refusal names
// that machine, because the owner has to change its models or accounts and not those of the lead's machine.
func TestRefusalNamesTheMachineOfTheNewAgent(t *testing.T) {
	t.Parallel()
	f, builder, request := newRemoteWorker(t, 4, "")
	model := "no-such-model"
	request.ModelID = &model
	_, err := f.start(t, request)
	if err == nil || RefusedMachine(err, f.connected) != builder.machine {
		t.Fatalf("The refusal %v names the machine %s.", err, RefusedMachine(err, f.connected))
	}
}

const finishedMachine = "01930000-0000-7000-8000-000000000001"

// finishedAgent stores an idle agent whose run is over, with another stopped agent of the same run, and
// returns the service and a function that changes the rows.
func finishedAgent(t *testing.T, db *store.Store) (*Service, func([]string)) {
	t.Helper()
	service := NewService(db, nil, machines.NewRegistry(), awayLink{}, nil, nil, t.Context())
	service.Workflows = workflow.NewService(db)
	workflowtest.OtherWork(t, db)
	change := func(statements []string) {
		t.Helper()
		for _, statement := range statements {
			var bytes []any
			if strings.Contains(statement, "$1") {
				bytes = []any{make([]byte, 32)}
			}
			workflowtest.Exec(t, db, statement, bytes...)
		}
	}
	assignment := `INSERT INTO workflow_assignments (agent_id, run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body, step_id, attempt, folder_kept, assigned_at)
VALUES ('%s', 'run', 'main', 'starter', 'global', '', 1, $1, 'do', 1, true, '2026-01-01T00:00:00Z')`
	agent := `INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    last_turn, last_item_number, thread_revision, state_thread_revision, role, architecture_chat, started_by_agent_id, task, created_at)
VALUES ('%[1]s', 'project', '01930000-0000-7000-8000-000000000001', '%[1]s', 'claude', 1, '%[2]s', %[3]t, 'start-%[1]s', 'run', 1, 1, 1, 1, '%[4]s', false, %[5]s, %[6]s, '2026-01-01T00:00:00Z')`
	change([]string{
		"INSERT INTO machines (id, public_key, host_name, approval, state_revision, token_id) VALUES ('01930000-0000-7000-8000-000000000001', $1, 'Desk', 'waiting', 1, 'token')",
		"INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Example', 'main', true)",
		`INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, archived, deleted)
VALUES ('project', 'repo', 'folder', '01930000-0000-7000-8000-000000000001', 'agent', 'Project', 'Goal', false, false)`,
		fmt.Sprintf(agent, "agent", "idle", true, "lead", "NULL", "NULL"), fmt.Sprintf(agent, "other", "stopped", false, "builder", "'agent'", "'Do it.'"),
		"INSERT INTO workflow_copies (sha256, body) VALUES ($1, $1)",
		`INSERT INTO workflow_runs (id, project_id, number, workflow_id, workflow_scope, workflow_repository_id, workflow_version, workflow_sha256, state, started_at, ended_at, root_run_id)
VALUES ('run', 'project', 1, 'one', 'global', '', 1, $1, 'finished', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z', 'run'),
    ('next', 'project', 2, 'one', 'global', '', 1, $1, 'open', '2026-01-02T00:00:00Z', NULL, 'next')`,
		"INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, started_at) VALUES ('run', 'do', 1, 'done', '2026-01-01T00:00:00Z'), ('next', 'do', 1, 'working', '2026-01-02T00:00:00Z')",
		fmt.Sprintf(assignment, "agent"), fmt.Sprintf(assignment, "other"),
	})
	return service, change
}
