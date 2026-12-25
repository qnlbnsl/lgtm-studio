package actions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// RunLoop runs the part's loop until the context ends. Each pass sends the next queued run of each
// free machine, starts the runs of triggers and of the nightly full run, reads the action files of
// places whose listing is old, and delivers the notices of ended runs. A failed pass is logged and
// the next pass tries again.
func (p *Part) RunLoop(ctx context.Context) {
	// Git calls can take seconds. Ordinary dispatch has its own independent loop.
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(p.limits.Tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := p.fireStudio(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "Studio delivery failed.", "error", err)
				}
			}
		}
	}()
	defer func() { <-done }()
	ticker := time.NewTicker(p.limits.Tick)
	defer ticker.Stop()
	for {
		if err := p.pass(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "A pass of the action runs failed.", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.wake:
		}
	}
}

// cancelUseless cancels the open runs that agents asked for and that their workflow run does not need any
// more, also when a machine works on them. Such a run keeps its place until the machine reports its end. It
// also sends each cancellation again that did not reach its machine.
func (p *Part) cancelUseless(ctx context.Context) error {
	type asked struct {
		ID, Machine, Agent string
		At                 time.Time
		Sent               bool
		Reason             string
	}
	var runs []asked
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT id, machine_id, coalesce(starter_agent_id, ''), created_at, sent, reason FROM action_runs
WHERE state <= 2 AND NOT cancel_sent AND (starter_agent_id IS NOT NULL OR sent AND reason <> '') ORDER BY machine_id, created_at, id`)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[asked])
		if err != nil {
			return err
		}
		for _, r := range all {
			cancel := r.Sent && r.Reason != ""
			if !cancel && p.workflows != nil && r.Agent != "" {
				reason, err := workflow.Useless(ctx, tx, workflow.Asked{AgentID: r.Agent, At: r.At, Sent: r.Sent})
				if err != nil {
					return err
				}
				cancel = reason != ""
			}
			if cancel {
				runs = append(runs, r)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, a := range runs {
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := p.lock(ctx, tx, a.Machine); err != nil {
				return err
			}
			r, err := readRunRecord(ctx, tx, a.ID, true)
			if err != nil {
				return err
			}
			reason := r.cancelled()
			if reason == "" {
				if p.workflows == nil || a.Agent == "" {
					return nil
				}
				if reason, err = p.workflows.StillUseless(ctx, tx, workflow.Asked{AgentID: a.Agent, At: a.At, Sent: r.sent}); err != nil || reason == "" {
					return err
				}
			}
			return p.cancelRun(ctx, tx, r, reason)
		}); err != nil {
			return err
		}
	}
	return nil
}

// pass runs every duty of the loop once. Each duty runs even when an earlier one failed, and the
// first failure is returned.
func (p *Part) pass(ctx context.Context) error {
	var first error
	for _, duty := range []func(context.Context) error{
		p.cancelUseless, p.dispatch, p.listAsked, p.refreshListings, p.fireMerges, p.fireSchedules, p.fireNightly, p.deliverNotices,
	} {
		if err := duty(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// kick wakes the loop. A write that queued or ended a run calls it; the loop's next pass reads the
// committed state, and its tick catches a kick that came before the commit.
func (p *Part) kick() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// dispatch sends ordinary runs independently of any pending Git checks.
// Both workers lock the machine and allow one open command at a time.
func (p *Part) dispatch(ctx context.Context) error {
	var machineIDs []string
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT machine_id FROM action_runs
WHERE (state = 1 AND NOT sent AND subscription_id='') OR (state <= 2 AND concurrency_group <> '' AND NOT cancel_sent)
ORDER BY machine_id`)
		if err != nil {
			return err
		}
		machineIDs, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return err
	}
	for _, machineID := range machineIDs {
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return p.sendNext(ctx, tx, machineID, studioCheck{}) }); err != nil {
			return err
		}
	}
	return nil
}

type studioCheck struct {
	id     string
	source studioFolder
	main   *lgtmv1.RepositoryInventory
}

// Select a bounded set of individual runs. A failed approval read defers
// only that run. sendNext rechecks its identity under the machine lock.
func (s *studioPass) dispatchStudio(ctx context.Context) error {
	type queued struct{ ID, Machine, Branch, Folder, Source, Checkout string }
	var runs []queued
	err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT r.id,r.machine_id,r.branch,coalesce(f.id,''),coalesce(f.machine_id,''),coalesce(f.resolved_path,'')
 FROM action_runs r LEFT JOIN studio_action_triggers t ON t.id=r.subscription_id
 LEFT JOIN repository_folders f ON f.id=t.folder_id
 WHERE r.state=1 AND NOT r.sent AND r.subscription_id<>'' AND r.studio_retry_at<=$1
 ORDER BY r.studio_retry_at,r.created_at,r.id LIMIT $2`, s.limits.Now().UnixMilli(), studioBatch)
		if err != nil {
			return err
		}
		runs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[queued])
		return err
	})
	if err != nil {
		return err
	}
	for _, r := range runs {
		check := studioCheck{id: r.ID, source: studioFolder{r.Folder, r.Source, r.Checkout}}
		if r.Source != "" && s.machines != nil && s.machines.Online(r.Machine) {
			check.main = s.main(ctx, check.source, r.Branch)
		}
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if r.Source == "" || check.main != nil {
				if err := s.sendNext(ctx, tx, r.Machine, check); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, "UPDATE action_runs SET studio_retry_at=$2 WHERE id=$1 AND state=1 AND NOT sent", r.ID, s.limits.Now().Add(2*time.Second).UnixMilli())
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// sendNext stores RunAction for the machine's oldest queued run whose agent has room for it in its
// workflow run, in a write that holds the machine's lock. A machine that the server no longer knows errors
// every queued run of it.
func (p *Part) sendNext(ctx context.Context, tx *store.Tx, machineID string, check studioCheck) error {
	if err := p.lock(ctx, tx, machineID); err != nil {
		return err
	}
	if check.id == "" {
		if err := p.cancelSuperseded(ctx, tx, machineID, ""); err != nil {
			return err
		}
	}
	limited := []string{}
	for {
		id, err := p.sendOne(ctx, tx, machineID, check, limited)
		if err != nil || id == "" {
			return err
		}
		limited = append(limited, id)
	}
}

// sendOne is sendNext for the oldest run that is not in limited. It returns the run when a limit of the
// agent's workflow run holds it back.
func (p *Part) sendOne(ctx context.Context, tx *store.Tx, machineID string, check studioCheck, limited []string) (heldBack string, err error) {
	var r runRecord
	var folderID, eventName, repositoryName, remote, digest, subscription, agentID string
	var payload []byte
	var attempt int16
	var askedAt time.Time
	err = tx.QueryRow(ctx, `
SELECT r.id, coalesce(r.project_id, ''), r.repository_id, r.checkout_path, r.commit, r.path, r.branch, coalesce(r.starter_agent_id, ''),
    r.event_name, r.event_payload, r.attempt, r.workflow_sha256, r.subscription_id,
    coalesce((SELECT f.id FROM repository_folders f WHERE f.repository_id = r.repository_id AND f.machine_id = r.machine_id
        ORDER BY (f.resolved_path = r.checkout_path) DESC, f.id LIMIT 1), ''),
    coalesce((SELECT name FROM repositories WHERE id = r.repository_id), ''),
    coalesce((SELECT remote FROM repositories WHERE id = r.repository_id), ''), r.created_at
FROM action_runs r
WHERE r.machine_id = $1 AND r.state = 1 AND NOT r.sent
 AND (($2='' AND r.subscription_id='') OR r.id=$2) AND r.id <> ALL($3)
  AND (r.concurrency_group = '' OR (r.cancel_in_progress AND r.id=$2) OR NOT EXISTS (
    SELECT FROM action_runs older WHERE older.repository_id = r.repository_id AND older.concurrency_group = r.concurrency_group
      AND older.state <= 2 AND (older.sent OR older.subscription_id='') AND (older.created_at, older.id) < (r.created_at, r.id)))
ORDER BY r.created_at, r.id LIMIT 1 FOR UPDATE`, machineID, check.id, limited).Scan(
		&r.id, &r.place.projectID, &r.repositoryID, &r.checkoutPath, &r.commit, &r.path, &r.branch, &agentID,
		&eventName, &payload, &attempt, &digest, &subscription, &folderID, &repositoryName, &remote, &askedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	r.place.repositoryID = r.repositoryID
	if r.place.projectID != "" {
		r.place.repositoryID = ""
	}
	ok, err := approved(ctx, tx, r.repositoryID, r.path, digest)
	if err != nil {
		return "", err
	}
	var setupObject, studioEvent string
	var source studioFolder
	if ok && subscription != "" {
		var fresh bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM action_runs r JOIN action_triggers e ON e.key=r.studio_event_key WHERE r.id=$1 AND e.handled_at>$2)`, r.id, p.limits.Now().Add(-triggerHorizon)).Scan(&fresh); err != nil {
			return "", err
		}
		if !fresh {
			return "", p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_SKIPPED, studioLifetime, nil)
		}
		err := tx.QueryRow(ctx, `SELECT t.setup_object,t.event,f.id,f.machine_id,f.resolved_path
 FROM studio_action_triggers t JOIN repository_folders f ON f.id=t.folder_id AND f.repository_id=t.repository_id
 JOIN repositories repo ON repo.id=t.repository_id AND repo.main_branch=t.branch
 WHERE t.id=$1`, subscription).Scan(&setupObject, &studioEvent, &source.ID, &source.Machine, &source.Checkout)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if setupObject != "" {
			if check.source != source || check.main == nil {
				return "", nil
			}
			if !studioevents.Matches(check.main, setupObject, studioEvent, r.path, digest) {
				if mappingPresent(check.main, setupObject, studioEvent, r.path) {
					return "", nil
				}
				if _, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE id=$1", subscription); err != nil {
					return "", err
				}
				setupObject = ""
			}
		}
		if setupObject == "" {
			return "", p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, "The Studio trigger was withdrawn.", nil)
		}
	}
	if !ok {
		return "", p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, errApproval.Error(), nil)
	}
	// A Studio run can supersede another run only after verification.
	if check.id != "" {
		if err := p.cancelSuperseded(ctx, tx, machineID, r.id); err != nil {
			return "", err
		}
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_runs WHERE machine_id = $1 AND sent AND state <= 2)`, machineID).Scan(&busy); err != nil || busy {
		return "", err
	}
	work := workflow.Work{Resource: workflow.ResourceAction, Holder: r.id, AgentID: agentID}
	if p.workflows != nil && agentID != "" {
		if reason, err := p.workflows.StillUseless(ctx, tx, workflow.Asked{AgentID: agentID, At: askedAt}); err != nil {
			return "", err
		} else if reason != "" {
			return "", p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_CANCELLED, reason, nil)
		}
		reason, err := p.workflows.RoomForWork(ctx, tx, work)
		if err != nil {
			return "", err
		}
		if reason != "" {
			tag, err := tx.Exec(ctx, `UPDATE action_runs SET reason = $2 WHERE id = $1 AND reason <> $2`, r.id, clip(reason, maxReasonBytes))
			if err != nil || tag.RowsAffected() == 0 {
				return r.id, err
			}
			return r.id, recordRun(tx, r.place, r.id)
		}
	}
	// The run names its folder, which the machine checks before it makes the run's worktree (issue 1718).
	target, err := foldertarget.ForPath(ctx, tx, machineID, r.checkoutPath)
	if err != nil {
		return "", err
	}
	_, err = p.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: &linkv1.RunAction{
		RunId: r.id, WorkflowSha256: digest, StudioSetupObject: setupObject, StudioSetupElsewhere: subscription != "" && source.ID != folderID,
		CheckoutPath: r.checkoutPath, Commit: r.commit, File: r.path, Branch: r.branch,
		EventName: eventName, EventPayload: payload, FolderId: folderID, Attempt: uint32(attempt),
		Repository: runRepository(repositoryName, remote), FolderTarget: target,
	}}}, commandLife)
	if errors.Is(err, link.ErrUnknownMachine) {
		return "", p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, sentenceMachineRemoved, nil)
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE action_runs SET sent = true, reason = '' WHERE id = $1`, r.id); err != nil {
		return "", err
	}
	if p.workflows != nil && agentID != "" {
		if err := p.workflows.HoldWork(ctx, tx, work); err != nil {
			return "", err
		}
	}
	return "", recordRun(tx, r.place, r.id)
}

// cancelSuperseded processes older runs under each affected machine's lock.
func (p *Part) cancelSuperseded(ctx context.Context, tx *store.Tx, machineID, checked string) error {
	rows, err := tx.Query(ctx, `
SELECT prior.id FROM action_runs prior
WHERE prior.machine_id = $1 AND prior.state <= 2 AND NOT prior.cancel_sent AND prior.concurrency_group <> ''
  AND EXISTS (SELECT FROM action_runs later WHERE later.repository_id = prior.repository_id
    AND later.concurrency_group = prior.concurrency_group AND later.cancel_in_progress AND (later.subscription_id='' OR later.sent OR later.id=$2)
    AND (later.created_at, later.id) > (prior.created_at, prior.id))
ORDER BY prior.created_at, prior.id`, machineID, checked)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		r, err := readRunRecord(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !open(r.state) {
			continue
		}
		if err := p.cancelRun(ctx, tx, r, "A newer run replaced this run in its concurrency group."); err != nil {
			return err
		}
	}
	return nil
}

// refreshListings reads the action files of each place whose listing is older than Refresh and
// whose machine is connected: every project that is not archived or deleted and has a lead with a
// worktree, and every repository with a main checkout.
func (p *Part) refreshListings(ctx context.Context) error {
	if p.machines == nil {
		return nil
	}
	now := p.limits.Now()
	if !p.nextRefresh.IsZero() && now.Before(p.nextRefresh) {
		return nil
	}
	p.nextRefresh = now.Add(p.limits.Refresh / 4)
	var places []place
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT p.id, '' FROM projects p JOIN agents a ON a.id = p.lead_agent_id
WHERE NOT p.archived AND NOT p.deleted AND a.worktree_path IS NOT NULL
AND NOT EXISTS (SELECT FROM action_listings l WHERE l.scope = 'project:' || p.id AND l.listed_at > $1)
UNION ALL
SELECT '', r.id FROM repositories r
WHERE NOT r.scratch AND EXISTS (SELECT FROM repository_folders f WHERE f.repository_id = r.id)
AND NOT EXISTS (SELECT FROM action_listings l WHERE l.scope = 'repository:' || r.id AND l.listed_at > $1)`,
			now.Add(-p.limits.Refresh))
		if err != nil {
			return err
		}
		places, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (place, error) {
			var pl place
			err := row.Scan(&pl.projectID, &pl.repositoryID)
			return pl, err
		})
		return err
	})
	if err != nil {
		return err
	}
	for _, pl := range places {
		if _, err := p.listPlace(ctx, pl); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// listPlace reads the action files of a place from its machine and keeps them for the triggers.
func (p *Part) listPlace(ctx context.Context, pl place) ([]*linkv1.ActionFile, error) {
	var where target
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		where, err = resolvePlace(ctx, tx, pl)
		return err
	})
	if err != nil {
		return nil, err
	}
	files, err := p.callListActions(ctx, where)
	if err != nil {
		return nil, err
	}
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return keepListing(ctx, tx, pl, files, p.limits.Now())
	})
	return files, err
}

// The keys of handled triggers.
func mergeKey(projectID, commit string) string { return "push:" + projectID + ":" + commit }
func waitingKey(projectID string, at time.Time) string {
	return "pull_request:" + projectID + ":" + strconv.FormatInt(at.UnixMicro(), 10)
}
func scheduleKey(scope, path string, minute time.Time) string {
	return "schedule:" + scope + ":" + path + ":" + strconv.FormatInt(minute.Unix()/60, 10)
}
func nightlyKey(projectID string, day time.Time) string {
	return "nightly:" + projectID + ":" + day.Format(time.DateOnly)
}

// triggerHorizon is how far back the loop looks for merges whose triggers it has not handled.
const triggerHorizon = 24 * time.Hour

// fireMerges starts the runs of the triggers of merges. A merge that waits for the owner starts
// the project's actions whose pull_request trigger names the merge target, on the head of the
// lead's worktree. A merge that was made starts the repository's actions whose push trigger names
// the target, on the merge commit. Each merge is handled once; a merge whose machine is not
// connected is handled on a later pass.
func (p *Part) fireMerges(ctx context.Context) error {
	type merge struct {
		ProjectID, RepositoryID, Target, State, Commit string
		RequestedAt                                    time.Time
	}
	var merges []merge
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT m.project_id, p.repository_id, m.target, m.state, coalesce(m.merge_commit, ''), m.requested_at
FROM project_merges m JOIN projects p ON p.id = m.project_id
WHERE (m.state = 'waiting' AND m.requested_at > $1) OR (m.state = 'merged' AND m.merge_commit IS NOT NULL AND m.merged_at > $1)
ORDER BY m.requested_at, m.project_id`, p.limits.Now().Add(-triggerHorizon))
		if err != nil {
			return err
		}
		merges, err = pgx.CollectRows(rows, pgx.RowToStructByPos[merge])
		return err
	})
	if err != nil {
		return err
	}
	for _, m := range merges {
		key, pl, kind := waitingKey(m.ProjectID, m.RequestedAt), place{projectID: m.ProjectID}, "pull_request"
		if m.State == "merged" {
			key, pl, kind = mergeKey(m.ProjectID, m.Commit), place{repositoryID: m.RepositoryID}, "push"
		}
		if err := p.fireOnce(ctx, key, pl, kind, m.Target, m.Commit); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// fireOnce starts the runs of one trigger unless its key was handled. The commit is the head of the
// place's checkout when it is empty. A failure leaves the key unhandled, so a later pass tries again.
func (p *Part) fireOnce(ctx context.Context, key string, pl place, kind, branch, commit string) error {
	handled, err := p.handled(ctx, key)
	if err != nil || handled {
		return err
	}
	files, err := p.cachedFiles(ctx, pl)
	if err != nil {
		return err
	}
	type chosenFile struct {
		cachedFile
		pullRequestTypes []string
	}
	var chosen []chosenFile
	for _, file := range files {
		tr := parseTriggers(file.triggerLines)
		switch kind {
		case "push":
			if tr.push == nil || !tr.push.matches(branch) {
				continue
			}
		case "pull_request":
			if tr.pullRequest == nil || !tr.pullRequest.matches(branch) {
				continue
			}
		}
		chosen = append(chosen, chosenFile{file, tr.pullRequestTypes})
	}
	var where target
	if len(chosen) > 0 {
		if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			where, err = resolvePlace(ctx, tx, pl)
			return err
		}); err != nil {
			return err
		}
		if commit == "" {
			if commit, err = p.head(ctx, where); err != nil {
				return err
			}
		}
		if kind == "push" {
			// A push names the branch that got the commit.
			where.branch = branch
		}
	}
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO action_triggers (key, event_commit) VALUES ($1, $2) ON CONFLICT DO NOTHING`, key, commit)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		var pullAction string
		if kind == "pull_request" && len(chosen) > 0 {
			pullAction, err = nextPullAction(ctx, tx, pl.projectID, key, commit)
			if err != nil {
				return err
			}
		}
		for _, file := range chosen {
			if kind == "pull_request" && len(file.pullRequestTypes) > 0 && !slices.Contains(file.pullRequestTypes, pullAction) {
				continue
			}
			if _, err := createRun(ctx, tx, newRun{
				where: where, path: file.path, name: file.name, commit: commit, starter: starterTrigger, trigger: kind,
				baseBranch: branch, pullAction: pullAction,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && len(chosen) > 0 {
		p.kick()
	}
	return err
}

func (p *Part) handled(ctx context.Context, key string) (bool, error) {
	var handled bool
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_triggers WHERE key = $1)`, key).Scan(&handled)
	})
	return handled, err
}

// cachedFiles returns the kept action files of a place, and lists them first when the place has no
// listing yet.
func (p *Part) cachedFiles(ctx context.Context, pl place) ([]cachedFile, error) {
	var files []cachedFile
	var listed bool
	read := func() error {
		return p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_listings WHERE scope = $1)`, pl.scope()).Scan(&listed); err != nil {
				return err
			}
			var err error
			files, err = readCachedFiles(ctx, tx, pl.scope())
			return err
		})
	}
	if err := read(); err != nil {
		return nil, err
	}
	if !listed {
		if _, err := p.listPlace(ctx, pl); err != nil {
			return nil, err
		}
		if err := read(); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// fireSchedules starts the runs of the kept action files whose schedule matches the current minute
// of the server's clock, in Coordinated Universal Time as GitHub reads a cron line.
func (p *Part) fireSchedules(ctx context.Context) error {
	minute := p.limits.Now().UTC().Truncate(time.Minute)
	type scheduled struct {
		Scope, Path string
		Lines       []string
	}
	var all []scheduled
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT scope, path, trigger_lines FROM action_files
WHERE EXISTS (SELECT FROM unnest(trigger_lines) line WHERE line LIKE '%cron%') ORDER BY scope, path`)
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, pgx.RowToStructByPos[scheduled])
		return err
	})
	if err != nil {
		return err
	}
	for _, s := range all {
		due := false
		for _, spec := range parseTriggers(s.Lines).schedules {
			due = due || spec.matches(minute)
		}
		pl, ok := placeOfScope(s.Scope)
		if !due || !ok {
			continue
		}
		if err := p.fireFile(ctx, scheduleKey(s.Scope, s.Path, minute), pl, s.Path, "schedule"); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// fireFile starts one action file of a place once for a key, on the head of the place's checkout.
func (p *Part) fireFile(ctx context.Context, key string, pl place, path, kind string) error {
	handled, err := p.handled(ctx, key)
	if err != nil || handled {
		return err
	}
	var where target
	var file cachedFile
	err = p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if where, err = resolvePlace(ctx, tx, pl); err != nil {
			return err
		}
		file, err = readCachedFile(ctx, tx, pl.scope(), path)
		return err
	})
	if err != nil {
		return err
	}
	commit, err := p.head(ctx, where)
	if err != nil {
		return err
	}
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO action_triggers (key) VALUES ($1) ON CONFLICT DO NOTHING`, key)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = createRun(ctx, tx, newRun{where: where, path: file.path, name: file.name, commit: commit,
			starter: starterTrigger, trigger: kind})
		return err
	})
	if err == nil {
		p.kick()
	}
	return err
}

// fireNightly starts the nightly full run of each project that has it on and names its full run,
// once each night after NightlyHour of the server's local time. A project whose branch's head is
// the commit of its newest full run on that branch has not changed, and runs nothing that night.
func (p *Part) fireNightly(ctx context.Context) error {
	now := p.limits.Now().In(p.limits.Location)
	if now.Hour() < p.limits.NightlyHour {
		return nil
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	type project struct{ ID, Path string }
	var projects []project
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT id, full_run_action FROM projects
WHERE nightly_full_run AND full_run_action IS NOT NULL AND NOT archived AND NOT deleted ORDER BY id`)
		if err != nil {
			return err
		}
		projects, err = pgx.CollectRows(rows, pgx.RowToStructByPos[project])
		return err
	})
	if err != nil {
		return err
	}
	for _, pr := range projects {
		if err := p.fireNight(ctx, nightlyKey(pr.ID, day), pr.ID, pr.Path); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

func (p *Part) fireNight(ctx context.Context, key, projectID, path string) error {
	handled, err := p.handled(ctx, key)
	if err != nil || handled {
		return err
	}
	pl := place{projectID: projectID}
	var where target
	var last string
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if where, err = resolvePlace(ctx, tx, pl); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
SELECT commit FROM action_runs WHERE project_id = $1 AND role = 2 AND branch = $2
ORDER BY created_at DESC, id DESC LIMIT 1`, projectID, where.branch).Scan(&last)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	commit, err := p.head(ctx, where)
	if err != nil {
		return err
	}
	name := path
	if files, err := p.cachedFiles(ctx, pl); err == nil {
		for _, file := range files {
			if file.path == path {
				name = file.name
			}
		}
	}
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO action_triggers (key) VALUES ($1) ON CONFLICT DO NOTHING`, key)
		if err != nil || tag.RowsAffected() == 0 || commit == last {
			return err
		}
		_, err = createRun(ctx, tx, newRun{where: where, path: path, name: name, commit: commit,
			starter: starterTrigger, trigger: "nightly"})
		return err
	})
	if err == nil && commit != last {
		p.kick()
	}
	return err
}

// triggers are the events of an action file that LGTM Studio follows.
type triggers struct {
	push, pullRequest  *branchFilter
	pullRequestTypes   []string
	workflowRuns       []string
	workflowRunTypes   []string
	workflowRunFilter  *branchFilter
	schedules          []cronSpec
	dispatch           bool
	repositoryDispatch bool
}

// parseTriggers reads the lines under `on:` of an action file: an event name, a list of names, or
// a mapping of events. Of the filters it reads branches and branches-ignore; a push filtered only by
// tags matches no branch. Paths filters are not read, so they match every change.
func parseTriggers(lines []string) triggers {
	var tr triggers
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &doc); err != nil || len(doc.Content) != 1 {
		return tr
	}
	on := doc.Content[0]
	if on.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(on.Content); i += 2 {
			if key := on.Content[i]; key.Kind == yaml.ScalarNode {
				tr.add(key.Value, on.Content[i+1])
			}
		}
	} else {
		for _, event := range triggerItems(on) {
			tr.add(event, nil)
		}
	}
	return tr
}

func (tr *triggers) add(event string, filters *yaml.Node) {
	filters = triggerValue(filters)
	switch event {
	case "push":
		tr.push = parseFilter(filters)
	case "pull_request":
		tr.pullRequest = parseFilter(filters)
		tr.pullRequestTypes = triggerItems(triggerField(filters, "types"))
	case "workflow_run":
		tr.workflowRuns = triggerItems(triggerField(filters, "workflows"))
		tr.workflowRunTypes = triggerItems(triggerField(filters, "types"))
		tr.workflowRunFilter = parseFilter(filters)
	case "schedule":
		if filters != nil && filters.Kind == yaml.SequenceNode {
			for _, entry := range filters.Content {
				cron := triggerField(entry, "cron")
				if cron == nil || cron.Kind != yaml.ScalarNode {
					continue
				}
				if spec, ok := parseCron(cron.Value); ok {
					tr.schedules = append(tr.schedules, spec)
				}
			}
		}
	case "repository_dispatch":
		// GitHub type filters do not authorize or restrict local Studio mappings.
		tr.repositoryDispatch = true
	case "workflow_dispatch":
		tr.dispatch = true
	}
}

// A declaration alone supplies no dispatch type. Unsupported listeners on
// a mixed workflow do not prevent a separate, supported manual run.
func manualAvailable(options workflowOptions, lines []string) bool {
	tr := parseTriggers(lines)
	hasManual := tr.dispatch || tr.push != nil || tr.pullRequest != nil || len(tr.schedules) > 0
	if options.ManualEvent == "repository_dispatch" || tr.repositoryDispatch && !hasManual {
		return false
	}
	for _, key := range options.Unsupported {
		if !strings.HasPrefix(key, "on.") || !hasManual {
			return false
		}
	}
	return true
}

// triggerField returns a field directly under an event.
func triggerField(filters *yaml.Node, field string) *yaml.Node {
	if filters == nil || filters.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(filters.Content); i += 2 {
		if key := filters.Content[i]; key.Kind == yaml.ScalarNode && key.Value == field {
			return triggerValue(filters.Content[i+1])
		}
	}
	return nil
}

func triggerValue(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

func triggerItems(node *yaml.Node) []string {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.ScalarNode && node.Tag != "!!null" && node.Value != "" {
		return []string{node.Value}
	}
	var list []string
	if node.Kind == yaml.SequenceNode {
		for _, item := range node.Content {
			if item := triggerValue(item); item != nil && item.Kind == yaml.ScalarNode && item.Tag != "!!null" && item.Value != "" {
				list = append(list, item.Value)
			}
		}
	}
	return list
}

// branchFilter is the branches filter of a push or a pull_request.
type branchFilter struct {
	include []string
	ignore  []string
	// none is true when only tags filter the event, so that no branch matches.
	none bool
}

// parseFilter reads branches, branches-ignore and the presence of tags under an event.
func parseFilter(filters *yaml.Node) *branchFilter {
	branches := triggerField(filters, "branches")
	ignore := triggerField(filters, "branches-ignore")
	tags := triggerField(filters, "tags") != nil || triggerField(filters, "tags-ignore") != nil
	return &branchFilter{
		include: triggerItems(branches),
		ignore:  triggerItems(ignore),
		none:    tags && branches == nil && ignore == nil,
	}
}

// matches reports whether the filter lets a branch start the event. In branches a later pattern
// wins, and a pattern that starts with ! leaves a branch out.
func (f *branchFilter) matches(branch string) bool {
	switch {
	case f.none:
		return false
	case len(f.include) > 0:
		matched := false
		for _, pattern := range f.include {
			if negated, ok := strings.CutPrefix(pattern, "!"); ok {
				if globMatch(negated, branch) {
					matched = false
				}
			} else if globMatch(pattern, branch) {
				matched = true
			}
		}
		return matched
	case len(f.ignore) > 0:
		for _, pattern := range f.ignore {
			if globMatch(pattern, branch) {
				return false
			}
		}
	}
	return true
}

// globMatch matches a branch to a pattern of GitHub's filters: * matches any characters but /, and
// ** matches any characters. Other characters match themselves.
func globMatch(pattern, name string) bool {
	for pattern != "" {
		if strings.HasPrefix(pattern, "**") {
			rest := strings.TrimLeft(pattern, "*")
			for i := 0; i <= len(name); i++ {
				if globMatch(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if pattern[0] == '*' {
			rest := pattern[1:]
			for i := 0; ; i++ {
				if globMatch(rest, name[i:]) {
					return true
				}
				if i == len(name) || name[i] == '/' {
					return false
				}
			}
		}
		if name == "" || pattern[0] != name[0] {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	return name == ""
}

// cronSpec is one cron line of a schedule: minute, hour, day of the month, month and day of the week.
type cronSpec struct {
	minute, hour, day, month, weekday uint64
	// anyDay and anyWeekday are true for a field of *.
	anyDay, anyWeekday bool
}

var (
	monthNames   = []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	weekdayNames = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

// parseCron reads the five fields of a cron line. Each field holds *, a number, a range, a list or
// a step; a month and a day of the week may be named.
func parseCron(line string) (cronSpec, bool) {
	fields := strings.Fields(line)
	if len(fields) != 5 {
		return cronSpec{}, false
	}
	var spec cronSpec
	var ok [5]bool
	spec.minute, ok[0] = cronField(fields[0], 0, 59, nil)
	spec.hour, ok[1] = cronField(fields[1], 0, 23, nil)
	spec.day, ok[2] = cronField(fields[2], 1, 31, nil)
	spec.month, ok[3] = cronField(fields[3], 1, 12, monthNames)
	spec.weekday, ok[4] = cronField(fields[4], 0, 7, weekdayNames)
	if spec.weekday&(1<<7) != 0 {
		// 7 is Sunday too.
		spec.weekday |= 1
	}
	spec.anyDay, spec.anyWeekday = fields[2] == "*", fields[4] == "*"
	return spec, ok[0] && ok[1] && ok[2] && ok[3] && ok[4]
}

func cronField(field string, low, high int, names []string) (uint64, bool) {
	var bits uint64
	for _, item := range strings.Split(field, ",") {
		rangePart, stepPart, stepped := strings.Cut(item, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepPart)
			if err != nil || n < 1 {
				return 0, false
			}
			step = n
		}
		from, to := low, high
		if rangePart != "*" {
			first, last, isRange := strings.Cut(rangePart, "-")
			var ok bool
			if from, ok = cronValue(first, low, high, names); !ok {
				return 0, false
			}
			to = from
			if isRange {
				if to, ok = cronValue(last, low, high, names); !ok || to < from {
					return 0, false
				}
			} else if stepped {
				to = high
			}
		}
		for v := from; v <= to; v += step {
			bits |= 1 << v
		}
	}
	return bits, true
}

func cronValue(text string, low, high int, names []string) (int, bool) {
	for i, name := range names {
		if strings.EqualFold(text, name) {
			return i + low, true
		}
	}
	n, err := strconv.Atoi(text)
	return n, err == nil && n >= low && n <= high
}

// matches reports whether a minute of Coordinated Universal Time matches the line. When both the day
// of the month and the day of the week are set, either of them matches, as in cron.
func (s cronSpec) matches(t time.Time) bool {
	t = t.UTC()
	if s.minute&(1<<t.Minute()) == 0 || s.hour&(1<<t.Hour()) == 0 || s.month&(1<<int(t.Month())) == 0 {
		return false
	}
	day := s.day&(1<<t.Day()) != 0
	weekday := s.weekday&(1<<int(t.Weekday())) != 0
	if s.anyDay || s.anyWeekday {
		return day && weekday
	}
	return day || weekday
}

// placeOfScope reads a place from its scope in the change feed.
func placeOfScope(scope string) (place, bool) {
	if id, ok := strings.CutPrefix(scope, "project:"); ok && validIdentifier(id) {
		return place{projectID: id}, true
	}
	if id, ok := strings.CutPrefix(scope, "repository:"); ok && validIdentifier(id) {
		return place{repositoryID: id}, true
	}
	return place{}, false
}

// summary is the one line of a run's end that its agent or its lead reads.
func summary(r *lgtmv1.ActionRun) string {
	outcome := strings.ToLower(strings.TrimPrefix(r.GetState().String(), "RUN_STATE_"))
	commit := r.GetCommit()
	if len(commit) > 12 {
		commit = commit[:12]
	}
	line := fmt.Sprintf("The action run %s of %s on %s at %s %s.", r.GetName(), r.GetPath(), r.GetBranch(), commit, outcome)
	if tests := r.GetTests(); tests != nil {
		line += fmt.Sprintf(" Tests: %d passed, %d failed, %d skipped.", tests.GetPassed(), tests.GetFailed(), tests.GetSkipped())
	}
	if reason := r.GetReason(); reason != "" {
		line += " " + reason
	}
	return line
}
