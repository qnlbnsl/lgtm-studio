package agents

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func pooledRole(role string) bool {
	return role == "builder" || role == "reviewer" || role == "test_writer"
}

// Names are team-local positions. The agent ID, session and assignment IDs
// continue to identify the work even after the position has been released.
func workerLabel(ctx context.Context, tx *store.Tx, project, parent, role, label, preferred string) (string, error) {
	if !pooledRole(role) {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM agents WHERE project_id=$1 AND role=$2", project, role).Scan(&n); err != nil {
			return "", err
		}
		return label + " " + strconv.Itoa(n+1), nil
	}
	// An import keeps reviewer names across all its teams and attempts.
	// Starts already hold the project machine lock. Taking the project row
	// here would reverse the discovery decision's project and settings locks.
	query := `SELECT name FROM agents WHERE started_by_agent_id=$1 AND role=$2 AND state NOT IN ('stopped','failed')`
	if role == "reviewer" {
		var importing bool
		if err := tx.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id=$1", project).Scan(&importing); err != nil {
			return "", err
		}
		if importing {
			if preferred != "" {
				return preferred, nil
			}
			query = "SELECT name FROM agents WHERE project_id=$1 AND role=$2"
			parent = project
		}
	}
	rows, err := tx.Query(ctx, query, parent, role)
	if err != nil {
		return "", err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(names))
	for _, name := range names {
		used[name] = true
	}
	if preferred != "" && !used[preferred] {
		return preferred, nil
	}
	for n := 1; ; n++ {
		name := label + " " + strconv.Itoa(n)
		if !used[name] {
			return name, nil
		}
	}
}

// The board nominates a prior reviewer. Resolve the current workflow's model,
// vendor, permissions and machine first. Never re-open a private checkout at
// an earlier commit to review a newly submitted change.
func (s *Service) reopenReviewer(ctx context.Context, tx *store.Tx, machine string, r WorkerStart, w StartedWorker, launch workerLaunch, capacity bool) (StartedWorker, error) {
	id := r.PreviousReviewer
	var state string
	err := tx.QueryRow(ctx, `SELECT state,name,start_id FROM agents a
 WHERE id=$1 AND started_by_agent_id=$2 AND project_id=$3 AND machine_id=$4
 AND role='reviewer' AND permission_level=$5
 AND (($11 AND branch IS NULL) OR (NOT $11 AND branch IS NOT NULL AND state='stopped' AND worktree_path IS NULL))
 AND state IN ('idle','stopped') AND session_id IS NOT NULL AND start_id IS NOT NULL
 AND harness=$6 AND coalesce(model_id,'')=$7 AND coalesce(effort_id,'')=$8
 AND coalesce(sign_in_id,'')=$9 AND run_mode=$10 AND NOT chat_retired
 AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id=a.id)
 AND NOT EXISTS (SELECT FROM agent_stop_intents WHERE agent_id=a.id)
 FOR UPDATE`, id, r.LeadID, w.ProjectID, machine, r.PermissionLevel, launch.Harness, launch.Model, launch.Effort, launch.SignInID, modeACP, r.InLeadCheckout).Scan(&state, &w.Name, &w.StartID)
	if errors.Is(err, pgx.ErrNoRows) {
		return StartedWorker{}, nil
	}
	if err != nil {
		return StartedWorker{}, err
	}
	newID := w.ID
	w.ID = id
	if state == "idle" {
		if r.TaskID == "" {
			return StartedWorker{}, nil
		}
		w.Continuing = true
		return w, nil
	}
	if !capacity {
		return StartedWorker{}, nil
	}
	// A private review starts on a new branch at the submitted revision.
	// Roll back even the branch reservation on a failed resume.
	err = tx.Savepoint(ctx, func(child *store.Tx) error {
		req := resumeRequest{message: r.Task, reviewLead: r.LeadID, modelRetry: w.Resolution}
		if !r.InLeadCheckout {
			branch := serverBranch(w.Name, newID)
			w.Branch = &branch
			req.reviewStartPoint = r.Review.StartPoint
		}
		if _, e := child.Exec(ctx, "UPDATE agents SET task=$2,branch=$3 WHERE id=$1", id, r.Task, w.Branch); e != nil {
			return e
		}
		_, e := s.resumeLocked(ctx, child, machine, id, req)
		return e
	})
	if automaticResumeRefused(err) {
		return StartedWorker{}, nil
	}
	if err != nil {
		return StartedWorker{}, err
	}
	err = tx.QueryRow(ctx, "SELECT name,start_id FROM agents WHERE id=$1", id).Scan(&w.Name, &w.StartID)
	return w, err
}
