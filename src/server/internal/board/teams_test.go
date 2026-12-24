package board

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// teams reads the teams of a project as WatchTeams sends them.
func (f *fixture) teams(projectID string) []*webv1.Team {
	f.t.Helper()
	var teams []*webv1.Team
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		teams, err = f.board.listTeams(ctx, tx, projectID)
		return err
	}); err != nil {
		f.t.Fatalf("The teams could not be read: %v", err)
	}
	return teams
}

// Stage 1, part 3, sprint B: the records of teams. The project lead's team is named after the
// project and holds every sprint that no team lead's team holds. A team lead's team carries its assignment name,
// with the team lead's branch and its sprint, and the sprint shows its team. The project lead and
// its team leads share the Leads channel. The owner deletes a team only when its agents have ended
// and none of its tasks is queued or claimed; its channel is archived, and its sprint returns to
// the project lead's team.
func TestTeams(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("The stand-in columns could not be added", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN name text NOT NULL DEFAULT 'Parser';
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN created_at timestamptz NOT NULL DEFAULT transaction_timestamp();
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state, branch) VALUES
    ('team-1', 'p1', 'm1', 'Team lead 1', 'team_lead', 'lead-1', 'claude-code', 'opus', 'high', 'working', 'lgtm/team-1-abcdef'),
    ('builder-3', 'p1', 'm1', 'Builder 3', 'builder', 'team-1', 'claude-code', 'sonnet', 'medium', 'working', NULL)`)
		return err
	})
	one := f.plan(lead, "One").GetSprintId()
	two := f.plan(lead, "Two").GetSprintId()

	// A sprint of another project, or one that a living team lead leads, cannot get a team lead.
	other := f.plan("lead-2", "Elsewhere").GetSprintId()
	refused(f, "A sprint of another project", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SPRINT_UNKNOWN, func(ctx context.Context, tx *store.Tx) (bool, error) {
		return true, f.board.CheckTeamStart(ctx, tx, lead, other)
	})
	must(f, "The team lead's team", func(ctx context.Context, tx *store.Tx) (bool, error) {
		if err := f.board.CheckTeamStart(ctx, tx, lead, one); err != nil {
			return false, err
		}
		return true, f.board.StartTeam(ctx, tx, lead, "team-1", one, "Design system")
	})
	refused(f, "A sprint that a living team lead leads", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (bool, error) {
		return true, f.board.CheckTeamStart(ctx, tx, lead, one)
	})

	teams := f.teams("p1")
	if len(teams) != 2 {
		t.Fatalf("The project has the teams %v, want the project lead's team and Team 1.", teams)
	}
	project, team := teams[0], teams[1]
	if project.GetId() != lead || project.GetName() != "Parser" || project.GetLeadAgentId() != lead || project.Branch != nil ||
		!slices.Equal(project.GetSprintIds(), []string{two}) {
		t.Errorf("The project lead's team is %v, want the team named after the project with sprint 2.", project)
	}
	if team.GetId() != "team-1" || team.GetName() != "Design system" || team.GetLeadAgentId() != "team-1" ||
		team.GetBranch() != "lgtm/team-1-abcdef" || !slices.Equal(team.GetSprintIds(), []string{one}) || team.GetDeleted() {
		t.Errorf("The team lead's team is %v, want Design system on the team lead's branch with sprint 1.", team)
	}
	for _, sprint := range f.sprints("p1") {
		want := map[string]string{one: "team-1", two: lead}[sprint.GetId()]
		if sprint.GetTeamId() != want {
			t.Errorf("Sprint %s belongs to the team %q, want %q.", sprint.GetLabel(), sprint.GetTeamId(), want)
		}
	}

	// The project lead and the team lead share the Leads channel. The team lead's team channel
	// holds its builder, and the project lead's team channel does not hold the team lead.
	var channels []*webv1.Channel
	f.write("The channels could not be read", func(ctx context.Context, tx *store.Tx) error {
		if err := TeamChanged(ctx, tx, "builder-3"); err != nil {
			return err
		}
		if err := TeamChanged(ctx, tx, builder1); err != nil {
			return err
		}
		var err error
		channels, err = listChannels(ctx, tx, "c.project_id = $1", "p1")
		return err
	})
	members := map[webv1.ChannelKind]map[string][]string{}
	for _, c := range channels {
		if c.GetLeadAgentId() == "team-1" && c.Name != "Design system" {
			t.Errorf("the channel lost the team name: %s", c.Name)
		}
		if members[c.GetKind()] == nil {
			members[c.GetKind()] = map[string][]string{}
		}
		members[c.GetKind()][c.GetLeadAgentId()] = c.GetMemberAgentIds()
	}
	if got := members[webv1.ChannelKind_CHANNEL_KIND_LEADS][""]; !slices.Equal(got, []string{lead, "team-1"}) {
		t.Errorf("The Leads channel holds %v, want the project lead and the team lead.", got)
	}
	if got := members[webv1.ChannelKind_CHANNEL_KIND_TEAM]["team-1"]; !slices.Equal(got, []string{"team-1", "builder-3"}) {
		t.Errorf("Team 1's channel holds %v, want the team lead and its builder.", got)
	}
	if got := members[webv1.ChannelKind_CHANNEL_KIND_TEAM][lead]; slices.Contains(got, "team-1") {
		t.Errorf("The project lead's team channel holds %v, want no team lead.", got)
	}

	// The owner deletes a team only when its agents have ended and its tasks moved on.
	deleteTeam := func(teamID string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerDeleteTeam(ctx, tx, teamID)
		})
		return err
	}
	requireCode := func(err error, code connect.Code, what string) {
		t.Helper()
		var owner ownerError
		if !errors.As(err, &owner) || owner.code != code {
			t.Fatalf("%s returned %v, want %s.", what, err, code)
		}
	}
	requireCode(deleteTeam(lead), connect.CodeFailedPrecondition, "Deleting the project lead's team")
	requireCode(deleteTeam("team-9"), connect.CodeNotFound, "Deleting an unknown team")
	requireCode(deleteTeam("team-1"), connect.CodeFailedPrecondition, "Deleting a team whose agents work")
	// The team is deleted below while its agents still close their sessions.

	// An agent whose work is over holds no place in its team while it files its closing report. A
	// message that joins the turn of the report makes it work again.
	closing := func(what string, holds bool, sql string) {
		t.Helper()
		f.write(what, func(ctx context.Context, tx *store.Tx) error {
			for _, q := range strings.Split(sql, ";") {
				if _, err := tx.Exec(ctx, q); err != nil {
					return err
				}
			}
			var living bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM agents a WHERE a.started_by_agent_id='team-1' AND NOT "+closingAgent+")").Scan(&living); err != nil {
				return err
			}
			err := f.board.CheckTeamStart(ctx, tx, lead, one)
			var refusal *Refusal
			if living != holds || errors.As(err, &refusal) != holds {
				t.Fatalf("%s: a builder holds its team: %v, a new team lead was answered with %v.", what, living, err)
			}
			return nil
		})
	}
	closing("Agents in a turn", true, "UPDATE agents SET active_turn=4 WHERE id IN ('team-1','builder-3')")
	closing("Agents in the turn of their reports", false, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state,ask_turn,closes)
SELECT id,0,4,'p1','r1','asked',4,true FROM agents WHERE id IN ('team-1','builder-3')`)
	closing("Agents that received another message", true, "INSERT INTO thread_items (agent_id,number,turn,kind) SELECT id,5,4,'user' FROM agents WHERE id IN ('team-1','builder-3')")
	closing("Retired agents that are idle", false, `UPDATE agents SET state='idle',active_turn=NULL WHERE id IN ('team-1','builder-3');
INSERT INTO worker_retirements (agent_id) VALUES ('team-1'),('builder-3')`)

	tasks := f.add(one, build("Lexer", []string{"lexer.go"}))
	requireCode(deleteTeam("team-1"), connect.CodeFailedPrecondition, "Deleting a team with a queued task")
	must(f, "The queued task could not be dropped", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: tasks[0].GetTaskId(), Drop: true})
	})
	if err := deleteTeam("team-1"); err != nil {
		t.Fatalf("The team could not be deleted: %v", err)
	}
	teams = f.teams("p1")
	if !teams[1].GetDeleted() || !slices.Equal(teams[0].GetSprintIds(), []string{one, two}) {
		t.Errorf("After the deletion the teams are %v, want Team 1 deleted and both sprints with the project lead.", teams)
	}
	f.write("The channels could not be read", func(ctx context.Context, tx *store.Tx) error {
		var err error
		channels, err = listChannels(ctx, tx, "c.project_id = $1 AND c.lead_agent_id = 'team-1'", "p1")
		return err
	})
	if len(channels) != 1 || !channels[0].GetArchived() {
		t.Errorf("Team 1's channel is %v, want it archived.", channels)
	}
}

func TestReplacementTeamKeepsName(t *testing.T) {
	t.Parallel()
	if len(kindsOf("explorer")) != 0 {
		t.Fatal("explorers must not take board work")
	}
	f := newFixture(t)
	sprint := f.plan(lead, "Record previews").GetSprintId()
	f.write("start and replace the lead", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN name text NOT NULL DEFAULT 'Parser';
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN created_at timestamptz NOT NULL DEFAULT transaction_timestamp();
UPDATE agents SET role='team_lead' WHERE id='builder-1'`); err != nil {
			return err
		}
		if err := f.board.StartTeam(ctx, tx, lead, builder1, sprint, "Component demos"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET state='stopped' WHERE id='builder-1';
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state)
VALUES ('replacement', 'p1','m1','Team lead 2','team_lead','lead-1','claude-code','opus','high','working')`); err != nil {
			return err
		}
		return f.board.StartTeam(ctx, tx, lead, "replacement", sprint, "Something else")
	})
	for _, team := range f.teams("p1") {
		if team.Id == "replacement" && team.Name == "Component demos" && slices.Equal(team.SprintIds, []string{sprint}) {
			return
		}
	}
	t.Fatal("the replacement lost its team's name or sprint")
}
