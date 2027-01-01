package agents

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A pause stops the agents of a project or of one team, and keeps for each the mark of an automatic
// resume, so their tasks, messages, checkouts and places stay as they do across a restart of the
// machine. No agent under a pause starts. The end of the pause starts the marked agents again.

const (
	// stopOwnerPaused attributes the stop of an agent under a pause.
	stopOwnerPaused = "paused"
	// pausedReason is the stored failure reason of an agent that a pause stopped. The website and the
	// leads see such an agent as stopped.
	pausedReason = "paused"
	pauseMessage = "LGTM Studio paused the project during your last turn, and resumed this conversation now. " +
		"Commands and tool calls that were running then were stopped. Check their effects, then continue the work where it stopped."
)

// heldByPause is the SQL condition that a pause keeps the ended agent with this alias from starting again.
func heldByPause(agent string) string {
	return "((" + agent + ".resume_mark IS NOT NULL OR " + agent + ".sign_in_renewal = 'stopping') AND " + projects.PausedAgent(agent) + ")"
}

// ContinuesAfterPause is the SQL condition that the work of the agent with this alias waits: a pause covers
// the agent, or the pause ended and the agent has not started again yet.
func ContinuesAfterPause(agent string) string {
	return "(" + agent + ".state = 'starting' OR " + pausePending(agent) + ")"
}

// ContinuesByItself is the SQL condition that Studio starts the agent with this alias again in its conversation:
// after a pause, a restart of its machine, a new runner program or a new secret of its sign-in.
func ContinuesByItself(agent string) string {
	return "(" + ContinuesAfterPause(agent) + " OR " + agent + ".state = 'failed' AND " + agent + ".resume_mark IS NOT NULL" +
		" OR coalesce(" + agent + ".sign_in_renewal = 'stopping',false))"
}

// pausePending covers the pause itself, its outstanding stop and a resume waiting for a place.
func pausePending(agent string) string {
	return "(" + projects.PausedAgent(agent) + " OR " + pauseContinuation(agent) + ")"
}

// pauseContinuation covers the stop and the automatic resume that follows it.
func pauseContinuation(agent string) string {
	return "(coalesce(" + agent + ".failure_reason = '" + pausedReason + "',false) AND " + agent + ".resume_mark IS NOT NULL" +
		" OR EXISTS (SELECT 1 FROM agent_stop_intents stop WHERE stop.machine_id = " + agent + ".machine_id AND stop.agent_id = " + agent + ".id AND stop.start_id = " + agent + ".start_id AND stop.owner_requested_by IN ('" + stopOwnerPaused + "','" + stopOwnerUpdate + "')))"
}

func awaitingPause(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	return matchesPause(ctx, tx, id, pausePending("a"))
}

func matchesPause(ctx context.Context, tx *store.Tx, id, condition string) (bool, error) {
	var waits bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id=$1 AND "+condition+")", id).Scan(&waits)
	return waits, err
}

// PauseAgents stops every agent that the pause of the project, or of one team, covers. The caller has
// not stored the pause yet, so record stores it. It runs after the machines and before the project's
// lock is released, which every start of an agent shares.
func (s *Service) PauseAgents(ctx context.Context, tx *store.Tx, projectID, teamID string, record func() error) error {
	locked, err := s.lockPausedMachines(ctx, tx, projectID, teamID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", projectID); err != nil {
		return err
	}
	if err := record(); err != nil {
		return err
	}
	// A start that came before the lock of the project can run on another machine.
	added, err := s.lockPausedMachines(ctx, tx, projectID, teamID)
	if err != nil {
		return err
	}
	for id, machine := range added {
		locked[id] = machine
	}
	// A release already stops the process and keeps the checkout. Do not
	// turn that stop into a restart that would replace the assignment.
	rows, err := tx.Query(ctx, `
SELECT a.id, a.start_id, a.state, a.machine_id FROM agents a
WHERE a.project_id = $1 AND a.state NOT IN ('failed', 'stopped') AND a.start_id IS NOT NULL AND NOT a.writer_closed
    AND (a.idle_release IS NULL OR a.idle_release = 'waking')
    AND `+projects.PausedAgent("a")+`
ORDER BY a.role NOT IN ('lead', 'team_lead'), a.id`, projectID)
	if err != nil {
		return err
	}
	type living struct{ ID, StartID, State, MachineID string }
	agents, err := pgx.CollectRows(rows, pgx.RowToStructByPos[living])
	if err != nil {
		return err
	}
	for _, a := range agents {
		machine, ok := locked[a.MachineID]
		if !ok {
			continue
		}
		if err := s.requestStop(ctx, tx, machine, actionLead{agentID: a.ID, startID: &a.StartID, state: a.State, keepCheckout: true, paused: true}); err != nil {
			return err
		}
	}
	return s.recordPauseChange(ctx, tx, projectID, teamID)
}

// ResumePausedAgents starts the agents that a pause stopped and that no other pause covers. The caller
// removes the pause in clear. An agent whose stop did not reach its machine yet simply goes on, and an agent
// that still ends starts when its end arrives.
func (s *Service) ResumePausedAgents(ctx context.Context, tx *store.Tx, projectID, teamID string, clear func() error) error {
	locked, err := s.lockPausedMachines(ctx, tx, projectID, teamID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", projectID); err != nil {
		return err
	}
	if err := clear(); err != nil {
		return err
	}
	ids := make([]string, 0, len(locked))
	for id := range locked {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := s.dropPauseStops(ctx, tx, id); err != nil {
			return err
		}
		held, err := s.actionMachineHeld(ctx, tx, locked[id])
		if err != nil {
			return err
		}
		if held {
			if err := s.resumeMarkedAgentsWhenReady(ctx, tx, id); err != nil {
				return err
			}
		}
	}
	return s.recordPauseChange(ctx, tx, projectID, teamID)
}

// PauseTeams pauses or resumes the team of the team lead workerID, or every open team of the project
// lead when workerID is empty, and returns the names of the teams that it changed. Without a name it leaves
// out a team that the owner paused.
func (s *Service) PauseTeams(ctx context.Context, tx *store.Tx, leadID, workerID string, resume bool) ([]string, error) {
	var projectID, role string
	if err := tx.QueryRow(ctx, "SELECT project_id, role FROM agents WHERE id = $1", leadID).Scan(&projectID, &role); err != nil {
		return nil, err
	}
	if role != "lead" {
		return nil, &WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, Sentence: "Only the project lead pauses a team."}
	}
	// Every machine is locked before the project, because a start locks them in that order.
	if _, err := s.lockPausedMachines(ctx, tx, projectID, ""); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
SELECT a.id, t.name, p.project_id IS NOT NULL, p.project_id IS NOT NULL AND p.by_agent_id IS NULL
FROM agents a JOIN teams t ON t.id = a.id AND NOT t.deleted LEFT JOIN project_pauses p ON p.project_id = a.project_id AND p.team_id = a.id
WHERE a.started_by_agent_id = $1 AND a.role = 'team_lead' AND ($2 = '' OR a.id = $2)
    AND (p.project_id IS NOT NULL OR NOT coalesce(a.state = 'stopped' AND a.finished_start = a.start_id, false))
ORDER BY t.name, a.id`, leadID, workerID)
	if err != nil {
		return nil, err
	}
	type team struct {
		ID, Name       string
		Paused, Owners bool
	}
	teams, err := pgx.CollectRows(rows, pgx.RowToStructByPos[team])
	if err != nil {
		return nil, err
	}
	if workerID != "" && len(teams) == 0 {
		return nil, &WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, Sentence: "You have no open team with this lead."}
	}
	var changed []string
	for _, t := range teams {
		switch {
		case t.Owners && workerID != "" && resume:
			return nil, &WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: projects.ErrPausedByOwner.Error()}
		case workerID == "" && (t.Owners || t.Paused != resume):
			continue
		case resume:
			err = projects.Resume(ctx, tx, s, projectID, t.ID, leadID)
		default:
			_, err = projects.Pause(ctx, tx, s, projectID, t.ID, leadID)
		}
		if err != nil {
			return nil, err
		}
		changed = append(changed, t.Name)
	}
	return changed, nil
}

// lockPausedMachines locks, in their order, the machines of the agents that a pause changes. A removed
// machine has no agent that runs.
func (s *Service) lockPausedMachines(ctx context.Context, tx *store.Tx, projectID, teamID string) (map[string]machines.Machine, error) {
	rows, err := tx.Query(ctx, `
SELECT DISTINCT machine_id FROM agents WHERE project_id = $1 AND ($2 = '' OR id = $2 OR started_by_agent_id = $2 AND role <> 'team_lead')
    AND (state NOT IN ('failed', 'stopped') OR holds_folder OR resume_mark IS NOT NULL OR sign_in_renewal = 'stopping')
ORDER BY machine_id`, projectID, teamID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	locked := make(map[string]machines.Machine, len(ids))
	for _, id := range ids {
		machine, err := s.registry.Lock(ctx, tx, id)
		if errors.Is(err, machines.ErrNoMachine) {
			continue
		}
		if err != nil {
			return nil, err
		}
		locked[id] = machine
	}
	return locked, nil
}

// dropPauseStops forgets the stops of ended pauses that no command carries, so their agents go on. A
// stop on its way is carried out, and the end of its start starts the agent again. The caller holds the
// machine's lock.
func (s *Service) dropPauseStops(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
SELECT i.agent_id, i.start_id FROM agent_stop_intents i JOIN agents a ON a.id = i.agent_id AND a.start_id = i.start_id
WHERE i.machine_id = $1 AND i.command_id IS NULL AND i.owner_requested_by = $2 AND a.state NOT IN ('failed', 'stopped')
    AND NOT `+projects.PausedAgent("a")+`
ORDER BY i.agent_id`, machineID, stopOwnerPaused)
	if err != nil {
		return err
	}
	stops, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
	if err != nil {
		return err
	}
	for _, stop := range stops {
		if err := s.deleteStopIntent(ctx, tx, machineID, stop.AgentID, stop.StartID); err != nil {
			return err
		}
		if err := recordLeadReference(tx, false, "agents", "", stop.AgentID); err != nil {
			return err
		}
	}
	return nil
}

// recordPauseChange publishes the project, the paused team and the ended agents, whose shown state the pause changes.
func (s *Service) recordPauseChange(ctx context.Context, tx *store.Tx, projectID, teamID string) error {
	for _, change := range []store.ChangeRef{
		{Topic: "projects", Key: projectID, Change: store.Saved},
		{Topic: "teams", Scope: projectID, Key: teamID, Change: store.Saved},
	} {
		if change.Key == "" {
			continue
		}
		if err := tx.RecordOnce(change); err != nil {
			return err
		}
	}
	return recordFinalLeads(ctx, tx, `
SELECT a.id FROM agents a WHERE a.project_id = $1 AND (a.state IN ('stopped', 'failed') OR a.idle_release IN ('releasing', 'released')) ORDER BY a.id`, projectID)
}

// recordPauseCount publishes the pauses that cover an agent that ended, because each one counts its stopped agents.
func recordPauseCount(ctx context.Context, tx *store.Tx, agentID string) error {
	rows, err := tx.Query(ctx, `SELECT u.project_id, u.team_id FROM project_pauses u JOIN agents a ON a.project_id = u.project_id
WHERE a.id = $1 AND (u.team_id IN ('', a.id) OR u.team_id = a.started_by_agent_id AND a.role <> 'team_lead') ORDER BY u.team_id`, agentID)
	if err != nil {
		return err
	}
	type pause struct{ Project, Team string }
	pauses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pause])
	if err != nil {
		return err
	}
	for _, p := range pauses {
		change := store.ChangeRef{Topic: "projects", Key: p.Project, Change: store.Saved}
		if p.Team != "" {
			change = store.ChangeRef{Topic: "teams", Scope: p.Project, Key: p.Team, Change: store.Saved}
		}
		if err := tx.RecordOnce(change); err != nil {
			return err
		}
	}
	return nil
}

// agentPaused reports whether a pause covers the agent.
func agentPaused(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var paused bool
	err := tx.QueryRow(ctx, "SELECT "+projects.PausedAgent("a")+" FROM agents a WHERE a.id = $1", agentID).Scan(&paused)
	return paused, err
}

// startsPaused reports whether a pause holds back a new agent of the lead. The project's lock makes the
// answer hold until the write ends. A new team lead is in no team that exists.
func startsPaused(ctx context.Context, tx *store.Tx, projectID, leadID string, teamLead bool) (bool, error) {
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR SHARE", projectID); err != nil {
		return false, err
	}
	var paused bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM project_pauses WHERE project_id = $1 AND (team_id = '' OR team_id = $2 AND NOT $3::boolean))", projectID, leadID, teamLead).Scan(&paused)
	return paused, err
}

// A pause and a harness update both keep the conversation for an automatic resume.
func (i *stopIntent) paused() bool {
	return i.updating() || i != nil && i.ownerRequestedBy != nil && *i.ownerRequestedBy == stopOwnerPaused
}

// PauseStopping distinguishes an outstanding pause from a permanent stop.
func PauseStopping(ctx context.Context, tx *store.Tx, machine, agent, start string) (bool, error) {
	i, err := readStopIntent(ctx, tx, machine, agent, start)
	return i.paused(), err
}

// endsPaused reports whether a start that failed under the stop of a pause would have gone on without it.
func endsPaused(reason string) bool {
	switch reason {
	case "start_timed_out", "start_not_delivered", "start_interrupted", "machine_restarted", "runner_restarted", "runner_updated", "process_not_reported":
		return true
	}
	return false
}

// stopPausedAgent keeps an agent stopped that a pause had stopped, and reports whether it was one.
func (s *Service) stopPausedAgent(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var turn int64
	var held bool
	err := tx.QueryRow(ctx, "SELECT last_turn, holds_folder FROM agents a WHERE id = $1 AND resume_mark IS NOT NULL AND "+pausePending("a"), agentID).Scan(&turn, &held)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !held {
		if err := releasePauseHold(ctx, tx, agentID); err != nil {
			return true, err
		}
	}
	return true, s.finishLeadState(ctx, tx, agentID, "stopped", "", false, held, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
}

// releasePauseHold removes only the reservation of the stopped start. The
// resume takes its new hold in this same write, or rolls the release back.
func releasePauseHold(ctx context.Context, tx *store.Tx, agent string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM folder_holds WHERE agent_id=$1 AND start_id=(SELECT start_id FROM agents WHERE id=$1 AND NOT holds_folder AND failure_reason='paused')`, agent)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordLeadFolderNeighbours(ctx, tx, agent)
}
