package projects

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// PausedAgent is the SQL condition that a pause covers the agent with this alias: the pause of its
// project, or the pause of the team that it leads or works in. An archived project has no pause.
func PausedAgent(agent string) string {
	return "(EXISTS (SELECT 1 FROM projects paused WHERE paused.id=" + agent + ".project_id AND NOT paused.archived AND NOT paused.deleted) AND " + PauseCovers(agent) + ")"
}

// PauseCovers checks the project and team pauses within an active project.
func PauseCovers(agent string) string {
	return strings.ReplaceAll(`EXISTS (SELECT 1 FROM project_pauses pause
    WHERE pause.project_id = @.project_id
        AND (pause.team_id = '' OR pause.team_id = @.id OR pause.team_id = @.started_by_agent_id AND @.role <> 'team_lead'))`, "@", agent)
}

// pauseCounts counts the agents that a pause stops, and those that have stopped. The agents of a team with a
// pause of its own belong to that one.
const pauseCounts = `
SELECT a.machine_id, count(*), count(CASE WHEN a.state IN ('failed', 'stopped') OR a.idle_release = 'released' THEN 1 END) FROM agents a
WHERE a.project_id = $1 AND a.start_id IS NOT NULL AND NOT a.writer_closed AND (a.state NOT IN ('failed', 'stopped') OR a.resume_mark IS NOT NULL OR a.sign_in_renewal = 'stopping')
    AND CASE WHEN $2 = '' THEN NOT EXISTS (SELECT 1 FROM project_pauses own WHERE own.project_id = a.project_id AND own.team_id IN (a.id, CASE WHEN a.role <> 'team_lead' THEN a.started_by_agent_id END))
        ELSE a.id = $2 OR a.started_by_agent_id = $2 AND a.role <> 'team_lead' END
GROUP BY a.machine_id ORDER BY a.machine_id`

// ReadPause returns the pause of a project, or of one team when teamID is not empty, or nil.
func ReadPause(ctx context.Context, q machines.Querier, projectID, teamID string) (*webv1.AgentPause, error) {
	var at time.Time
	pause := new(webv1.AgentPause)
	err := q.QueryRow(ctx, "SELECT paused_at, by_agent_id FROM project_pauses WHERE project_id = $1 AND team_id = $2", projectID, teamID).Scan(&at, &pause.ByAgentId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pause.PausedAt = timestamppb.New(at)
	rows, err := q.Query(ctx, pauseCounts, projectID, teamID)
	if err != nil {
		return nil, err
	}
	var machine string
	var agents, stopped uint32
	_, err = pgx.ForEachRow(rows, []any{&machine, &agents, &stopped}, func() error {
		pause.Agents += agents
		pause.Stopped += stopped
		if stopped < agents {
			pause.RunnerIds = append(pause.RunnerIds, machine)
		}
		return nil
	})
	return pause, err
}

// attachPauseAndStall reads the pause, the stall notice and the waits of a project.
func attachPauseAndStall(ctx context.Context, tx *store.ReadTx, p *webv1.Project) error {
	var err error
	if p.Pause, err = ReadPause(ctx, tx, p.Id, ""); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT sprint_id, NULLIF(task_id, ''), reason, for_sprint_id, NULLIF(for_task_id, ''), by_agent_id, since
FROM work_waits WHERE project_id = $1 ORDER BY since, sprint_id, task_id`, p.Id)
	if err != nil {
		return err
	}
	if p.Waits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.WorkWait, error) {
		wait, since := new(webv1.WorkWait), time.Time{}
		err := row.Scan(&wait.SprintId, &wait.TaskId, &wait.Reason, &wait.ForSprintId, &wait.ForTaskId, &wait.ByAgentId, &since)
		wait.Since = timestamppb.New(since)
		return wait, err
	}); err != nil || p.Pause != nil {
		return err
	}
	stall, announced := new(webv1.ProjectStall), time.Time{}
	if err := tx.QueryRow(ctx, "SELECT id, announced_at FROM project_stalls WHERE project_id = $1", p.Id).Scan(&stall.Id, &announced); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	stall.AnnouncedAt = timestamppb.New(announced)
	rows, err = tx.Query(ctx, `SELECT work_key, kind, title, trim(CASE WHEN cause = 1 THEN way || ' ' || body ELSE body || ' ' || way END), task_id, sprint_id, agent_id, machine_id, since, cause, action, action_agent_id, revision
FROM stalled_work WHERE project_id = $1 ORDER BY since, work_key`, p.Id)
	if err != nil {
		return err
	}
	stall.Work, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.StalledWork, error) {
		work, since := new(webv1.StalledWork), time.Time{}
		err := row.Scan(&work.Id, &work.Kind, &work.Title, &work.Text, &work.TaskId, &work.SprintId, &work.AgentId, &work.RunnerId, &since, &work.Cause, &work.Action, &work.ActionAgentId, &work.Revision)
		work.Since = timestamppb.New(since)
		return work, err
	})
	if len(stall.Work) > 0 {
		p.Stall = stall
	}
	return err
}

var (
	errTeamMissing     = store.NewDomainError("The team was not found.")
	errProjectArchived = store.NewDomainError("The project is archived.")
	// ErrPaused refuses the start of an agent of a paused project or team.
	ErrPaused = store.NewDomainError("The project is paused.")
	// ErrPausedByOwner refuses a lead that ends a pause which a person set.
	ErrPausedByOwner = store.NewDomainError("The owner paused this team.")
)

// Pause stops the agents of a project, or of one team of it, until Resume. byAgent is the lead that
// asked for it, or empty for a person. A pause that exists keeps its time, and it becomes the person's.
func Pause(ctx context.Context, tx *store.Tx, agents AgentLifecycle, projectID, teamID, byAgent string) (*webv1.AgentPause, error) {
	if err := checkPauseTarget(ctx, tx, projectID, teamID, true); err != nil {
		return nil, err
	}
	var by *string
	if byAgent != "" {
		by = &byAgent
	}
	if err := agents.PauseAgents(ctx, tx, projectID, teamID, func() error {
		_, err := tx.Exec(ctx, `
INSERT INTO project_pauses (project_id, team_id, paused_at, by_agent_id) VALUES ($1, $2, transaction_timestamp(), $3)
ON CONFLICT (project_id, team_id) DO UPDATE SET by_agent_id = CASE WHEN excluded.by_agent_id IS NOT NULL THEN project_pauses.by_agent_id END`,
			projectID, teamID, by)
		return err
	}); err != nil {
		return nil, err
	}
	return ReadPause(ctx, tx, projectID, teamID)
}

// Resume ends the pause of a project, or of one team of it, and starts the agents that it stopped. A
// lead ends only a pause that a lead set.
func Resume(ctx context.Context, tx *store.Tx, agents AgentLifecycle, projectID, teamID, byAgent string) error {
	if err := checkPauseTarget(ctx, tx, projectID, teamID, false); err != nil {
		return err
	}
	return agents.ResumePausedAgents(ctx, tx, projectID, teamID, func() error {
		if byAgent != "" {
			if pause, err := ReadPause(ctx, tx, projectID, teamID); err != nil {
				return err
			} else if pause != nil && pause.ByAgentId == nil {
				return ErrPausedByOwner
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM project_pauses WHERE project_id = $1 AND team_id = $2", projectID, teamID)
		return err
	})
}

func checkPauseTarget(ctx context.Context, tx *store.Tx, projectID, teamID string, active bool) error {
	var archived, team bool
	err := tx.QueryRow(ctx, `
SELECT archived, $2 = '' OR lead_agent_id = $2 OR EXISTS (SELECT 1 FROM teams t WHERE t.id = $2 AND t.project_id = projects.id AND NOT t.deleted)
FROM projects WHERE id = $1 AND NOT deleted`, projectID, teamID).Scan(&archived, &team)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errProjectMissing
	case err != nil:
		return err
	case !team:
		return errTeamMissing
	case archived && active:
		return errProjectArchived
	}
	return nil
}

// PauseProject stops every agent of a project, or of one team of it, in one keyed write.
func (s *Service) PauseProject(ctx context.Context, req *connect.Request[webv1.PauseProjectRequest]) (*connect.Response[webv1.PauseProjectResponse], error) {
	response := new(webv1.PauseProjectResponse)
	if err := s.changePause(ctx, req.Header(), lgtmv1connect.ProjectServicePauseProjectProcedure, req.Msg.GetProjectId(), req.Msg.TeamId, response,
		func(ctx context.Context, tx *store.Tx, teamID string) (err error) {
			response.Pause, err = Pause(ctx, tx, s.agents, req.Msg.ProjectId, teamID, "")
			return err
		}); err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// ResumeProject starts the agents again that the pause of a project, or of one team of it, stopped.
func (s *Service) ResumeProject(ctx context.Context, req *connect.Request[webv1.ResumeProjectRequest]) (*connect.Response[webv1.ResumeProjectResponse], error) {
	response := new(webv1.ResumeProjectResponse)
	if err := s.changePause(ctx, req.Header(), lgtmv1connect.ProjectServiceResumeProjectProcedure, req.Msg.GetProjectId(), req.Msg.TeamId, response,
		func(ctx context.Context, tx *store.Tx, teamID string) error {
			return Resume(ctx, tx, s.agents, req.Msg.ProjectId, teamID, "")
		}); err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// ActOnStalledWork carries out the action of a piece of work of a stall notice.
func (s *Service) ActOnStalledWork(ctx context.Context, req *connect.Request[webv1.ActOnStalledWorkRequest]) (*connect.Response[webv1.ActOnStalledWorkResponse], error) {
	msg := req.Msg
	if !projectID.MatchString(msg.GetProjectId()) || !projectID.MatchString(msg.GetStallId()) || msg.GetWorkId() == "" || len(msg.GetWorkId()) > 128 {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceActOnStalledWorkProcedure, msg.ProjectId, msg.StallId, msg.WorkId, msg.Action.String(), msg.Revision)
	if err != nil {
		return nil, err
	}
	response, err := s.agents.ActOnStall(ctx, receipt, msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) changePause(ctx context.Context, header http.Header, procedure, id string, team *string, response proto.Message, change func(context.Context, *store.Tx, string) error) error {
	teamID := ""
	if team != nil {
		teamID = *team
	}
	if !projectID.MatchString(id) || team != nil && !projectID.MatchString(teamID) {
		return projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(header, procedure, id, teamID)
	if err != nil {
		return err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := change(ctx, tx, teamID); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if err != nil {
		return projectSettingsError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return projectError(connect.CodeInternal, messageProjectInternal)
	}
	return nil
}

// LeadPaused keeps queued starts waiting through a pause and the subsequent automatic resume.
// The project's lock makes the answer hold until the write ends.
func LeadPaused(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var paused bool
	if _, err := tx.Exec(ctx, "SELECT p.id FROM projects p JOIN agents a ON a.project_id = p.id WHERE a.id = $1 FOR SHARE OF p", agentID); err != nil {
		return false, err
	}
	err := tx.QueryRow(ctx, "SELECT a.resume_mark IS NOT NULL OR "+PausedAgent("a")+" FROM agents a WHERE a.id = $1", agentID).Scan(&paused)
	return paused, err
}
