package actions

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (p *Part) TaskCompleted(ctx context.Context, tx *store.Tx, task, commit string) error {
	var project string
	var number int
	if err := tx.QueryRow(ctx, "SELECT project_id,last_event_number FROM tasks WHERE id=$1", task).Scan(&project, &number); err != nil {
		return err
	}
	return p.studioEvent(ctx, tx, project, studioevents.TaskCompleted, task+":"+strconv.Itoa(number), commit)
}

func (p *Part) ReviewFinished(ctx context.Context, tx *store.Tx, project, series string, round int) error {
	return p.studioEvent(ctx, tx, project, studioevents.ReviewFinished, series+":"+strconv.Itoa(round), "")
}

func (p *Part) MergeFinished(ctx context.Context, tx *store.Tx, project, commit string) error {
	return p.studioEvent(ctx, tx, project, studioevents.MergeFinished, commit, commit)
}

// Record the delivery and its runs in the transaction that produced the
// event. Nothing scans old history on startup, approval or recovery. A YAML
// repository_dispatch listener by itself grants no local authorization.
func (p *Part) studioEvent(ctx context.Context, tx *store.Tx, project, event, identity, commit string) error {
	key := event + ":" + project + ":" + identity
	tag, err := tx.Exec(ctx, `INSERT INTO action_triggers(key,event_commit) VALUES($1,$2) ON CONFLICT DO NOTHING`, key, commit)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT t.id,t.repository_id,t.branch,t.revision,t.path,t.workflow_sha256,f.machine_id,f.resolved_path
 FROM studio_action_triggers t
 JOIN projects p ON p.repository_id=t.repository_id
 JOIN repositories r ON r.id=t.repository_id AND r.main_branch=t.branch
 JOIN repository_folders f ON f.id=t.folder_id AND f.repository_id=t.repository_id
 JOIN action_approvals a ON a.repository_id=t.repository_id AND a.path=t.path AND a.workflow_sha256=t.workflow_sha256
 WHERE p.id=$1 AND t.event=$2 ORDER BY t.path FOR UPDATE`, project, event)
	if err != nil {
		return err
	}
	type mapping struct{ ID, Repo, Branch, Revision, Path, Digest, Machine, Checkout string }
	matches, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mapping])
	if err != nil {
		return err
	}
	for _, m := range matches {
		where := target{place: place{repositoryID: m.Repo}, repositoryID: m.Repo, branch: m.Branch, machineID: m.Machine, checkoutPath: m.Checkout}
		// A review need not have a Git commit. In that case run the exact
		// checkout the owner reviewed, never a moving feature branch.
		revision := commit
		if revision == "" {
			revision = m.Revision
		}
		if _, err := createRun(ctx, tx, newRun{where: where, path: m.Path, commit: revision, starter: starterTrigger, trigger: "repository_dispatch",
			studioEvent: event, subscriptionID: m.ID, studioDigest: m.Digest}); err != nil {
			return err
		}
	}
	if len(matches) > 0 {
		tx.AfterCommit(p.kick)
	}
	return nil
}
