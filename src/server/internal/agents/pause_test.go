package agents

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// read returns one value from the fixture's database.
func read[T any](t *testing.T, f *stoppedStartFixture, query string, args ...any) (value T) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error { return tx.QueryRow(ctx, query, args...).Scan(&value) })
	return value
}

func (f *stoppedStartFixture) pause(t *testing.T, team string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := projects.Pause(ctx, tx, f.service, f.project, team, "")
		return err
	})
}

func (f *stoppedStartFixture) resume(t *testing.T, team string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return projects.Resume(ctx, tx, f.service, f.project, team, "")
	})
}

// commands returns the commands of the machine that carry the wanted message, in their order.
func (f *stoppedStartFixture) commands(t *testing.T, want func(*linkv1.Command) bool) (found []*linkv1.Command) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, "SELECT payload FROM link_commands WHERE machine_id = $1 ORDER BY seq", f.machine)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var payload []byte
			command := new(linkv1.Command)
			if err := rows.Scan(&payload); err != nil {
				return err
			}
			if err := proto.Unmarshal(payload, command); err != nil {
				return err
			}
			if want(command) {
				found = append(found, command)
			}
		}
		return rows.Err()
	})
	return found
}

func (f *stoppedStartFixture) stopped(t *testing.T) (agents []string) {
	for _, command := range f.commands(t, func(c *linkv1.Command) bool { return c.GetStopAgent() != nil }) {
		agents = append(agents, command.GetStopAgent().GetAgentId())
	}
	slices.Sort(agents)
	return agents
}

// resumed returns the starts that continue a conversation.
func (f *stoppedStartFixture) resumed(t *testing.T) (agents []string) {
	for _, command := range f.commands(t, func(c *linkv1.Command) bool { return c.GetStartAgent().GetResumeSessionId() != "" }) {
		agents = append(agents, command.GetStartAgent().GetAgentId())
	}
	slices.Sort(agents)
	return agents
}

func (f *stoppedStartFixture) end(t *testing.T, agent reportLead, reason linkv1.AgentReportReason) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.machine, agent.ended(agent.run, reason))
	})
}

func (f *stoppedStartFixture) shown(t *testing.T, id string) (agent *v1.Agent) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) (err error) {
		agent, err = scanAgentCollectionRecord(tx.QueryRow(ctx, agentCollectionSelect+" WHERE a.id = $1", id))
		return err
	})
	return agent
}

// team returns the fixture's lead as it runs, a builder that holds the build task in the middle of its
// turn, and a builder that a person stopped before.
func (f *stoppedStartFixture) team(t *testing.T) (lead, builder reportLead, stopped string) {
	t.Helper()
	f.service.WorkerBoard = board.New(f.db, f.service.registry, workflow.NewService(f.db))
	owner := f.started(t, f.builder(t))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		machine, err := f.service.registry.Lock(ctx, tx, f.machine)
		if err != nil {
			return err
		}
		return f.service.stopByOwner(ctx, tx, machine, actionLead{agentID: owner.agent, startID: &owner.start, state: "working"})
	})
	f.end(t, owner, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
	f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", owner.agent)
	builder = f.started(t, f.builder(t))
	f.exec(t, "UPDATE tasks SET state='claimed', holder_agent_id=$1 WHERE id='build'", builder.agent)
	f.exec(t, `UPDATE agents SET session_id='scripted-session', harness=b.harness, model_id=b.model_id, effort_id='medium', sign_in_id=b.sign_in_id,
    sign_in_revision=b.sign_in_revision FROM (SELECT * FROM agents WHERE id=$2) b WHERE agents.id=$1`, f.lead, builder.agent)
	return reportLead{
		machine: f.machine, agent: f.lead, start: read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", f.lead),
		run: read[string](t, f, "SELECT run_id FROM agents WHERE id=$1", f.lead),
	}, builder, owner.agent
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

// One action stops every agent of a project in the middle of its turn, and the other starts exactly these
// agents with their conversations (issue 2797).
func TestProjectPause(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, builder, person := f.team(t)
		var told []string
		f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
			if change.Kind == WorkerEnded {
				told = append(told, change.WorkerID)
			}
			return nil
		})
		var continued []string
		f.service.AfterPause = func(_ context.Context, _ *store.Tx, agentID, from, to string) error {
			if from != map[string]string{lead.agent: lead.start, builder.agent: builder.start}[agentID] || to == from {
				t.Errorf("The start %q continues %q of the agent %s.", to, from, agentID)
			}
			continued = append(continued, agentID)
			return nil
		}
		f.pause(t, "")
		f.pause(t, "")
		same(t, "The pause stopped", f.stopped(t), person, lead.agent, builder.agent)
		counts := func(agents, stopped uint32, machines ...string) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				pause, err := projects.ReadPause(ctx, tx, f.project, "")
				if err == nil && (pause.Agents != agents || pause.Stopped != stopped || !slices.Equal(pause.RunnerIds, machines)) {
					t.Fatalf("The pause counts %v, want %d of %d agents stopped and the machines %v.", pause, stopped, agents, machines)
				}
				return err
			})
		}
		counts(2, 0, f.machine)
		if _, err := f.start(t, v1.AgentRole_AGENT_ROLE_BUILDER, "build"); !errors.Is(err, projects.ErrPaused) {
			t.Fatalf("A worker started under a pause: %v", err)
		}

		// The builder's end arrives as the restart of its runner, and the lead's as the stop.
		f.end(t, lead, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		counts(2, 1, f.machine)
		f.end(t, builder, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED)
		counts(2, 2)
		for _, id := range []string{lead.agent, builder.agent} {
			if a := f.shown(t, id); a.State != v1.AgentState_AGENT_STATE_STOPPED || a.Failure != nil || !a.Paused || a.CanResume || a.Finished {
				t.Fatalf("The paused agent is shown as %v.", a)
			}
		}
		if a := f.shown(t, person); a.State != v1.AgentState_AGENT_STATE_STOPPED || a.Paused {
			t.Fatalf("The agent that a person stopped is shown as %v.", a)
		}
		if holder := read[string](t, f, "SELECT coalesce(holder_agent_id, '') FROM tasks WHERE id='build'"); holder != builder.agent {
			t.Fatalf("The pause took the task from its builder: %q", holder)
		}

		// Neither a sweep nor a new runner or server starts an agent of a paused project.
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.machine, PreviousRunID: lead.run, RunID: recordsID(t), FirstEventNumber: 1}); err != nil {
				return err
			}
			return f.service.AgentStartsApplied(ctx, tx, f.machine, &linkv1.AgentStarts{})
		})
		if err := f.service.Sweep(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		same(t, "Started under the pause", f.resumed(t))

		f.resume(t, "")
		f.resume(t, "")
		same(t, "The end of the pause started", f.resumed(t), lead.agent, builder.agent)
		same(t, "The end of the pause handed over the work of", continued, lead.agent, builder.agent)
		if a := f.shown(t, person); a.State != v1.AgentState_AGENT_STATE_STOPPED {
			t.Fatalf("The end of the pause started the agent that a person stopped: %v", a)
		}
		if len(told) != 0 {
			t.Fatalf("The lead heard of paused workers: %v", told)
		}
	})
}

// A pause that ends before its stops did starts the agents when they end, and drops a stop that no
// command carries.
func TestProjectPauseEndsBeforeItsStops(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, builder, _ := f.team(t)
		f.pause(t, "")
		f.exec(t, "UPDATE agent_stop_intents SET command_id=NULL WHERE agent_id=$1", lead.agent)
		f.resume(t, "")
		if n := read[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id=$1", lead.agent); n != 0 {
			t.Fatal("The stop that never left stayed after the pause.")
		}
		same(t, "Started before the end", f.resumed(t))
		f.end(t, builder, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		same(t, "Started at the end", f.resumed(t), builder.agent)
	})
}

// A stop by a person during a pause is final.
func TestPersonStopsAPausedAgent(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, builder, _ := f.team(t)
		f.pause(t, "")
		f.end(t, builder, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			machine, err := f.service.registry.Lock(ctx, tx, f.machine)
			if err != nil {
				return err
			}
			// One agent has ended, and the stop of the other is still on its way.
			for id, state := range map[string]string{builder.agent: "failed", lead.agent: "working"} {
				start := map[string]string{builder.agent: builder.start, lead.agent: lead.start}[id]
				if err := f.service.stopByOwner(ctx, tx, machine, actionLead{agentID: id, startID: &start, state: state}); err != nil {
					return err
				}
			}
			return nil
		})
		f.end(t, lead, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.resume(t, "")
		same(t, "Started after a person's stop", f.resumed(t))
		for _, id := range []string{lead.agent, builder.agent} {
			if a := f.shown(t, id); a.State != v1.AgentState_AGENT_STATE_STOPPED || a.Paused {
				t.Fatalf("The agent that a person stopped is shown as %v.", a)
			}
		}
	})
}

// An agent that a pause stopped before its start was confirmed ends as stopped in an archived project.
func TestArchivedProjectStopsAnAgentPausedBeforeItsStart(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, builder, _ := f.team(t)
		f.pause(t, "")
		f.end(t, builder, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.exec(t, "UPDATE agents SET failure_before_start = true WHERE id = $1", builder.agent)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.refuseAutomaticResume(ctx, tx, builder.agent, errResumeArchived)
		})
		if a := f.shown(t, builder.agent); a.State != v1.AgentState_AGENT_STATE_STOPPED || a.Paused {
			t.Fatalf("The paused agent is shown as %v.", a)
		}
	})
}

// asTeam makes a worker the lead of a team that holds the fixture's sprint.
func (f *stoppedStartFixture) asTeam(t *testing.T, worker string) {
	t.Helper()
	f.exec(t, "UPDATE agents SET role='team_lead',name='Team '||id,branch='team',worktree_path='worktrees/team' WHERE id=$1", worker)
	f.exec(t, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,1,'Parser',$3)", worker, f.project, []string{"sprint"})
}

// The project lead pauses its own teams and starts them again. The pause of a person stays.
func TestLeadPausesItsTeams(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, team, person := f.team(t)
		f.asTeam(t, team.agent)
		call := func(caller, team string, resume bool, want ...string) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				names, err := f.service.PauseTeams(ctx, tx, caller, team, resume)
				if err == nil && !slices.Equal(names, want) {
					t.Fatalf("The call changed %v, want %v.", names, want)
				}
				return err
			})
		}
		refused := func(caller, team string, resume bool, want linkv1.ToolRefusalKind) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var refusal *WorkerRefusal
				if _, err := f.service.PauseTeams(ctx, tx, caller, team, resume); !errors.As(err, &refusal) || refusal.Kind != want {
					t.Fatalf("The call gave %v, want the refusal %s.", err, want)
				}
				return nil
			})
		}
		refused(team.agent, "", false, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
		refused(lead.agent, person, false, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER)
		call(lead.agent, "", false, "Parser")
		call(lead.agent, "", false)
		same(t, "The lead's pause stopped", f.stopped(t), person, team.agent)
		f.end(t, team, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		call(lead.agent, team.agent, true, "Parser")
		same(t, "The lead's pause ended for", f.resumed(t), team.agent)

		f.pause(t, team.agent)
		refused(lead.agent, team.agent, true, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)
		call(lead.agent, "", true)
	})
}

// A team that ends after its work is finished, and one that ends before it is stopped.
func TestFinishedTeam(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		for _, done := range []bool{false, true} {
			team := f.started(t, f.builder(t))
			f.asTeam(t, team.agent)
			if done {
				f.exec(t, "UPDATE tasks SET state='done'")
			}
			f.service.WorkerBoard = board.New(f.db, f.service.registry, workflow.NewService(f.db))
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.StopWorker(ctx, tx, f.machine, f.lead, team.agent)
			})
			f.end(t, team, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
			if a := f.shown(t, team.agent); a.State != v1.AgentState_AGENT_STATE_STOPPED || a.Finished != done {
				t.Fatalf("The team whose work is done %t is shown as %v.", done, a)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				workers, err := f.service.ListWorkers(ctx, tx, f.lead)
				i := slices.IndexFunc(workers, func(w Worker) bool { return w.ID == team.agent })
				if err == nil && (i < 0 || workers[i].Finished != done || workers[i].Paused) {
					t.Fatalf("The lead sees the team whose work is done %t as %v.", done, workers)
				}
				return err
			})
			if done {
				f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", team.agent)
				f.write(t, func(ctx context.Context, tx *store.Tx) error { return board.WorkerChanged(ctx, tx, team.agent, false) })
				if f.shown(t, team.agent).Finished {
					t.Fatal("A reopened task left the team finished.")
				}
			}
			f.exec(t, "DELETE FROM teams WHERE id=$1", team.agent)
			f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", team.agent)
		}
	})
}

func TestWorkerCrashAfterAcknowledgement(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		worker := f.builder(t)
		var changes []WorkerChange
		f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, c WorkerChange) error {
			changes = append(changes, c)
			return nil
		})
		f.write(t, func(ctx context.Context, tx *store.Tx) error { return ExpectWorkerStart(ctx, tx, worker, "queue") })
		f.end(t, f.started(t, worker), linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED)
		if len(changes) != 2 || changes[0].Kind != WorkerStarted || changes[0].RequestedStart != worker.StartID || changes[1].Kind != WorkerEnded || changes[1].RequestedStart != "" {
			t.Fatalf("Crash reported as a second start result: %v", changes)
		}
	})
}
