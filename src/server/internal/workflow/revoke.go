package workflow

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// under joins every agent that still works or holds its folder to each definition d whose version it works
// under: the version of its profile, of its run's workflow, of the workflow of every run above, and of every
// profile that a run above keeps. A profile above that was revoked before the agent's run or the agent began
// does not count, because that run has nothing from it.
const under = `(WITH RECURSIVE line (agent_id, run_id) AS (
        SELECT a.id, w.run_id FROM agents a JOIN workflow_assignments w ON w.agent_id = a.id WHERE a.state NOT IN ('failed', 'stopped') OR a.holds_folder
        UNION ALL SELECT line.agent_id, r.parent_run_id FROM line JOIN workflow_runs r ON r.id = line.run_id WHERE r.parent_run_id IS NOT NULL
    ) SELECT agent_id, run_id FROM line) AS l JOIN agents a ON a.id = l.agent_id JOIN workflow_assignments w ON w.agent_id = a.id
LEFT JOIN workflow_runs r ON r.id = l.run_id LEFT JOIN workflow_runs own ON own.id = w.run_id
JOIN definitions d ON (d.kind = 'agent' AND d.scope = w.profile_scope AND d.repository_id = w.profile_repository_id AND d.id = w.profile_id AND d.version = w.profile_version)
    OR (d.kind = 'agent' AND l.run_id <> w.run_id AND (d.state <> 'revoked' OR d.revoked_at > own.started_at AND d.revoked_at >= a.created_at) AND EXISTS (SELECT 1 FROM workflow_run_agents p WHERE p.run_id = l.run_id
        AND d.scope = p.profile_scope AND d.repository_id = p.profile_repository_id AND d.id = p.profile_id AND d.version = p.profile_version))
    OR (d.kind = 'workflow' AND d.scope = r.workflow_scope AND d.repository_id = r.workflow_repository_id AND d.id = r.workflow_id AND d.version = r.workflow_version)`

// cutOff are the agents of the runs that ended because the step above went on without them. An agent that
// the owner started again after that stays for the owner.
const cutOff = `SELECT a.id FROM agents a JOIN workflow_assignments w ON w.agent_id = a.id JOIN workflow_runs r ON r.id = w.run_id
WHERE r.ended_above AND a.created_at <= r.ended_at AND (a.state NOT IN ('failed', 'stopped') OR a.holds_folder)`

// Revoked reports whether an agent lost its work from above: it works under a revoked version, or the step
// above its run went on without it.
func Revoked(ctx context.Context, q Querier, agentID string) (bool, error) {
	var revoked bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+under+" WHERE d.state = 'revoked' AND a.id = $1) OR EXISTS ("+cutOff+" AND a.id = $1)", agentID).Scan(&revoked)
	return revoked, err
}

// RevokedAgents returns every agent that lost its work from above, as Revoked says it, still works or
// holds its folder, and whose stop does not keep the checkout yet.
// The stop of a finished agent does not count, because its runner may refuse it.
// The stop of an agent is stored, so a machine that is away gets it when it connects.
func RevokedAgents(ctx context.Context, q RowsQuerier) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT a.id FROM agents a WHERE a.id IN (SELECT a.id FROM "+under+" WHERE d.state = 'revoked' UNION "+cutOff+`) AND NOT EXISTS (
    SELECT 1 FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id AND i.keep_checkout AND coalesce(i.owner_requested_by, '') <> 'finished')
ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// workingUnder counts the agents that work under each version of a definition, those of the runs that a
// step started included.
func workingUnder(ctx context.Context, q RowsQuerier, k definitionKey) (map[string]int, error) {
	return amounts(ctx, q, "SELECT CAST(d.version AS text), count(DISTINCT a.id) FROM "+under+
		" WHERE d.kind = $1 AND d.scope = $2 AND d.repository_id = $3 AND d.id = $4 GROUP BY d.version", k.kind, k.scope, k.repositoryID, k.id)
}

// revokeRuns ends what the open runs do under a version that was revoked: their waiting starts are
// cancelled, and their steps are blocked. Every run below ends, because its authority rests on the workflow
// and on every profile of the runs above it. When the workflow of a run that a step started is revoked, that
// run has no owner to choose another one, so it ends too and blocks the step. The agents are stopped by their
// own list, RevokedAgents.
func (s *Service) revokeRuns(ctx context.Context, tx *store.Tx, k definitionKey, version uint32, name string) error {
	rows, err := tx.Query(ctx, `
SELECT r.id, coalesce(a.place, '') FROM workflow_runs r LEFT JOIN workflow_run_agents a ON a.run_id = r.id
    AND $1 = 'agent' AND a.profile_scope = $2 AND a.profile_repository_id = $3 AND a.profile_id = $4 AND a.profile_version = $5
WHERE r.state = 'open' AND ($1 = 'workflow' AND r.workflow_scope = $2 AND r.workflow_repository_id = $3 AND r.workflow_id = $4 AND r.workflow_version = $5
    OR a.place IS NOT NULL)
ORDER BY r.id`, k.kind, k.scope, k.repositoryID, k.id, int32(version))
	if err != nil {
		return err
	}
	places := map[string][]string{}
	var runs []string
	for rows.Next() {
		var id, place string
		if err := rows.Scan(&id, &place); err != nil {
			rows.Close()
			return err
		}
		if places[id] == nil {
			runs = append(runs, id)
		}
		places[id] = append(places[id], place)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range runs {
		if err := lockRun(ctx, tx, id); err != nil {
			return err
		}
		r, _, err := readRun(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.state != "open" {
			// It ended with a run above it.
			continue
		}
		reason := revokedSentence(k.kind, strconv.FormatUint(uint64(version), 10), name, r.parentRun != "")
		below := reason
		if k.kind == "agent" {
			below = "The owner revoked version " + strconv.FormatUint(uint64(version), 10) + " of the profile " + name +
				", and the workflow of this step relied on it. The owner can begin the step again without that profile."
		}
		if err := s.endBelow(ctx, tx, id, "", below, true); err != nil {
			return err
		}
		if k.kind == "workflow" && r.parentRun != "" {
			if err := s.endRun(ctx, tx, r, "stopped", reason); err != nil {
				return err
			}
			continue
		}
		affected := func(place string) bool { return k.kind == "workflow" || slices.Contains(places[id], place) }
		waiting, err := Waiting(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, w := range waiting {
			_, _, isStep := w.StepOf()
			var lead string
			if !isStep {
				if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT place FROM workflow_assignments WHERE agent_id = $1), '')", w.LeadID).Scan(&lead); err != nil {
					return err
				}
			}
			if affected(w.Place) || !isStep && affected(lead) {
				if err := s.EndWaiting(ctx, tx, w, "cancelled", reason, ""); err != nil {
					return err
				}
				if !affected(lead) {
					if err := s.cancelNotice(ctx, tx, w, "", reason); err != nil {
						return err
					}
				}
			}
		}
		for _, step := range r.workflow.GetSteps() {
			why := reason
			if step.GetWorkflow() != "" {
				why = below
			} else if !affected(step.GetAgent()) {
				continue
			}
			if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'blocked', result = $3 WHERE run_id = $1 AND step_id = $2 AND state IN ('working', 'decision')", id, step.GetId(), why); err != nil {
				return err
			}
		}
		if err := record(tx, r.projectID); err != nil {
			return err
		}
	}
	return nil
}

// revokedSentence says what the owner revoked, and what the owner can do for the run that kept it. A run
// that a step started gets another version when that step begins again.
func revokedSentence(kind, version, name string, below bool) string {
	what, again := "profile", "choose the workflow of the project again."
	if kind == "workflow" {
		what = "workflow"
	}
	if below {
		again = "begin the step of the workflow above again."
	}
	return "The owner revoked version " + version + " of the " + what + " " + name + ". The owner can approve another version and " + again
}

// grantDiagnostics names the starts that the owner's grants of a project hold back. A grant only
// takes away: it never lets an agent do what the workflow or its profile does not allow.
func grantDiagnostics(ctx context.Context, q Querier, w *webv1.Workflow, projectID string) ([]*webv1.WorkflowDiagnostic, error) {
	var plan, start int32
	var planned, started bool
	if err := q.QueryRow(ctx, "SELECT lead_may_plan, lead_may_plan_granted, lead_may_start, lead_may_start_granted FROM projects WHERE id = $1", projectID).
		Scan(&plan, &planned, &start, &started); err != nil {
		return nil, err
	}
	held := func(setting int32, granted bool) string {
		switch webv1.LeadGrantSetting(setting) {
		case webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED:
			return "does not allow it"
		case webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK:
			if !granted {
				return "asks for a request first"
			}
		}
		return ""
	}
	var list []*webv1.WorkflowDiagnostic
	for _, place := range w.GetAgents() {
		var teams, workers []string
		for _, id := range place.GetStarts() {
			if len(Place(w, id).GetStarts()) > 0 {
				teams = append(teams, id)
			} else {
				workers = append(workers, id)
			}
		}
		for _, held := range []struct {
			names []string
			word  string
			grant string
		}{{teams, held(plan, planned), "to plan"}, {workers, held(start, started), "to start work"}} {
			if len(held.names) == 0 || held.word == "" {
				continue
			}
			list = append(list, &webv1.WorkflowDiagnostic{Agent: place.GetId(), ProfileId: place.GetProfile(), Action: "start_worker",
				Target: strings.Join(held.names, ", "), Resolver: resolverOwner,
				Sentence: "The workflow lets the agent " + place.GetId() + " start " + strings.Join(held.names, ", ") + ", and the owner's grant " + held.grant + " " +
					held.word + ". The owner can change the grant in the project's settings."})
		}
	}
	return list, nil
}

// revokedDiagnostics names what a run can no longer do because the owner revoked a version it keeps.
func revokedDiagnostics(r run, agents map[string]*webv1.WorkflowRunAgent) []*webv1.WorkflowDiagnostic {
	var list []*webv1.WorkflowDiagnostic
	if r.revoked != "" {
		list = append(list, &webv1.WorkflowDiagnostic{Action: "workflow", Target: r.workflowID, Resolver: resolverOwner, Sentence: r.revoked})
	}
	for _, place := range r.workflow.GetAgents() {
		if a := agents[place.GetId()]; a.GetRevoked() {
			list = append(list, &webv1.WorkflowDiagnostic{Agent: place.GetId(), ProfileId: place.GetProfile(), Action: "profile", Target: place.GetProfile(),
				Resolver: resolverOwner, Sentence: revokedSentence("agent", strconv.FormatUint(uint64(a.GetProfileVersion()), 10), a.GetProfileName(), r.parentRun != "")})
		}
	}
	return list
}
