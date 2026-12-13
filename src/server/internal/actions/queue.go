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

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RunLoop runs the part's loop until the context ends. Each pass sends the next queued run of each
// free machine, starts the runs of triggers and of the nightly full run, reads the action files of
// places whose listing is old, and delivers the notices of ended runs. A failed pass is logged and
// the next pass tries again.
func (p *Part) RunLoop(ctx context.Context) {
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

// pass runs every duty of the loop once. Each duty runs even when an earlier one failed, and the
// first failure is returned.
func (p *Part) pass(ctx context.Context) error {
	var first error
	for _, duty := range []func(context.Context) error{
		p.dispatch, p.listAsked, p.refreshListings, p.fireMerges, p.fireSchedules, p.fireNightly, p.deliverNotices,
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

// dispatch sends each machine's oldest queued run when the machine has no run that was sent and is
// open. A machine runs one action at a time.
func (p *Part) dispatch(ctx context.Context) error {
	var machineIDs []string
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT machine_id FROM action_runs
WHERE (state = 1 AND NOT sent) OR (state <= 2 AND concurrency_group <> '' AND NOT cancel_sent)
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
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return p.sendNext(ctx, tx, machineID)
		}); err != nil {
			return err
		}
	}
	return nil
}

// sendNext stores RunAction for the machine's oldest queued run, in a write that holds the
// machine's lock. A machine that the server no longer knows errors every queued run of it.
func (p *Part) sendNext(ctx context.Context, tx *store.Tx, machineID string) error {
	if err := p.lock(ctx, tx, machineID); err != nil {
		return err
	}
	if err := p.cancelSuperseded(ctx, tx, machineID); err != nil {
		return err
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_runs WHERE machine_id = $1 AND sent AND state <= 2)`,
		machineID).Scan(&busy); err != nil || busy {
		return err
	}
	var r runRecord
	var folderID, eventName, repositoryName, remote, digest string
	var payload []byte
	var attempt int16
	err := tx.QueryRow(ctx, `
SELECT r.id, coalesce(r.project_id, ''), r.repository_id, r.checkout_path, r.commit, r.path, r.branch,
    r.event_name, r.event_payload, r.attempt, r.workflow_sha256,
    coalesce((SELECT f.id FROM repository_folders f WHERE f.repository_id = r.repository_id AND f.machine_id = r.machine_id
        ORDER BY (f.resolved_path = r.checkout_path) DESC, f.id LIMIT 1), ''),
    coalesce((SELECT name FROM repositories WHERE id = r.repository_id), ''),
    coalesce((SELECT remote FROM repositories WHERE id = r.repository_id), '')
FROM action_runs r
WHERE r.machine_id = $1 AND r.state = 1 AND NOT r.sent
  AND (r.concurrency_group = '' OR NOT EXISTS (
    SELECT FROM action_runs older WHERE older.repository_id = r.repository_id AND older.concurrency_group = r.concurrency_group
      AND older.state <= 2 AND (older.created_at, older.id) < (r.created_at, r.id)))
ORDER BY r.created_at, r.id LIMIT 1 FOR UPDATE`, machineID).Scan(
		&r.id, &r.place.projectID, &r.repositoryID, &r.checkoutPath, &r.commit, &r.path, &r.branch,
		&eventName, &payload, &attempt, &digest, &folderID, &repositoryName, &remote)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	r.place.repositoryID = r.repositoryID
	if r.place.projectID != "" {
		r.place.repositoryID = ""
	}
	ok, err := approved(ctx, tx, r.repositoryID, r.path, digest)
	if err != nil {
		return err
	}
	if !ok {
		return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, errApproval.Error(), nil)
	}
	// The run names its folder, which the machine checks before it makes the run's worktree (issue 1718).
	target, err := foldertarget.ForPath(ctx, tx, machineID, r.checkoutPath)
	if err != nil {
		return err
	}
	_, err = p.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: &linkv1.RunAction{
		RunId: r.id, WorkflowSha256: digest, CheckoutPath: r.checkoutPath, Commit: r.commit, File: r.path, Branch: r.branch,
		EventName: eventName, EventPayload: payload, FolderId: folderID, Attempt: uint32(attempt),
		Repository: runRepository(repositoryName, remote), FolderTarget: target,
	}}}, commandLife)
	if errors.Is(err, link.ErrUnknownMachine) {
		return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, sentenceMachineRemoved, nil)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE action_runs SET sent = true WHERE id = $1`, r.id); err != nil {
		return err
	}
	return recordRun(tx, r.place, r.id)
}

// cancelSuperseded processes older runs under each affected machine's lock.
func (p *Part) cancelSuperseded(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
SELECT prior.id FROM action_runs prior
WHERE prior.machine_id = $1 AND prior.state <= 2 AND NOT prior.cancel_sent AND prior.concurrency_group <> ''
  AND EXISTS (SELECT FROM action_runs later WHERE later.repository_id = prior.repository_id
    AND later.concurrency_group = prior.concurrency_group AND later.cancel_in_progress
    AND (later.created_at, later.id) > (prior.created_at, prior.id))
ORDER BY prior.created_at, prior.id`, machineID)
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
WHERE EXISTS (SELECT FROM repository_folders f WHERE f.repository_id = r.id)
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
	var chosen []cachedFile
	for _, file := range files {
		tr := parseTriggers(file.triggerLines)
		switch kind {
		case "push":
			if tr.push != nil && tr.push.matches(branch) {
				chosen = append(chosen, file)
			}
		case "pull_request":
			if tr.pullRequest != nil && tr.pullRequest.matches(branch) {
				chosen = append(chosen, file)
			}
		default:
			chosen = append(chosen, file)
		}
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
			if kind == "pull_request" {
				types := parseTriggers(file.triggerLines).pullRequestTypes
				if len(types) > 0 && !slices.Contains(types, pullAction) {
					continue
				}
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
	push, pullRequest *branchFilter
	pullRequestTypes  []string
	workflowRuns      []string
	workflowRunTypes  []string
	workflowRunFilter *branchFilter
	schedules         []cronSpec
	dispatch          bool
}

// triggerLine is one line under `on:`, without its comment.
type triggerLine struct {
	indent int
	text   string
}

// parseTriggers reads the lines under `on:` of an action file: an event name, a list of names, or
// a mapping of events. Of the filters it reads branches and branches-ignore; a push filtered only by
// tags matches no branch. Paths filters are not read, so they match every change.
func parseTriggers(lines []string) triggers {
	var tr triggers
	var all []triggerLine
	for _, raw := range lines {
		text := stripComment(strings.ReplaceAll(raw, "\t", "    "))
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			continue
		}
		all = append(all, triggerLine{indent: len(text) - len(strings.TrimLeft(text, " ")), text: trimmed})
	}
	if len(all) == 0 {
		return tr
	}
	base := all[0].indent
	for _, l := range all {
		base = min(base, l.indent)
	}
	for i := 0; i < len(all); i++ {
		if all[i].indent != base {
			continue
		}
		end := i + 1
		for end < len(all) && all[end].indent > base {
			end++
		}
		children := all[i+1 : end]
		text := strings.TrimSpace(strings.TrimPrefix(all[i].text, "-"))
		if strings.HasPrefix(text, "[") {
			for _, event := range flowList(text) {
				tr.add(event, nil)
			}
			continue
		}
		key, _, found := strings.Cut(text, ":")
		if !found {
			tr.add(unquote(text), nil)
			continue
		}
		tr.add(unquote(key), children)
		i = end - 1
	}
	return tr
}

func (tr *triggers) add(event string, children []triggerLine) {
	switch event {
	case "push":
		tr.push = parseFilter(children)
	case "pull_request":
		tr.pullRequest = parseFilter(children)
		tr.pullRequestTypes = triggerItems(children, "types")
	case "workflow_run":
		tr.workflowRuns = triggerItems(children, "workflows")
		tr.workflowRunTypes = triggerItems(children, "types")
		tr.workflowRunFilter = parseFilter(children)
	case "schedule":
		for _, l := range children {
			text := strings.TrimSpace(strings.TrimPrefix(l.text, "-"))
			if key, value, ok := strings.Cut(text, ":"); ok && strings.TrimSpace(key) == "cron" {
				if spec, ok := parseCron(unquote(value)); ok {
					tr.schedules = append(tr.schedules, spec)
				}
			}
		}
	case "workflow_dispatch":
		tr.dispatch = true
	}
}

func triggerItems(children []triggerLine, field string) []string {
	for i, child := range children {
		key, value, found := strings.Cut(child.text, ":")
		if !found || strings.TrimSpace(key) != field {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, "[") {
			return flowList(value)
		}
		if value != "" {
			return []string{unquote(value)}
		}
		var list []string
		for _, next := range children[i+1:] {
			if next.indent < child.indent || !strings.HasPrefix(next.text, "-") {
				break
			}
			list = append(list, unquote(strings.TrimPrefix(next.text, "-")))
		}
		return list
	}
	return nil
}

// branchFilter is the branches filter of a push or a pull_request.
type branchFilter struct {
	include []string
	ignore  []string
	// none is true when only tags filter the event, so that no branch matches.
	none bool
}

// parseFilter reads branches, branches-ignore and the presence of tags under an event.
func parseFilter(children []triggerLine) *branchFilter {
	filter := &branchFilter{}
	tags := false
	branches := false
	for i := 0; i < len(children); i++ {
		key, value, found := strings.Cut(children[i].text, ":")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		var items []string
		if value = strings.TrimSpace(value); value != "" {
			if strings.HasPrefix(value, "[") {
				items = flowList(value)
			} else {
				items = []string{unquote(value)}
			}
		} else {
			keyIndent := children[i].indent
			for i+1 < len(children) && children[i+1].indent > keyIndent {
				i++
				items = append(items, unquote(strings.TrimPrefix(children[i].text, "-")))
			}
		}
		switch key {
		case "branches":
			filter.include, branches = items, true
		case "branches-ignore":
			filter.ignore, branches = items, true
		case "tags", "tags-ignore":
			tags = true
		}
	}
	filter.none = tags && !branches
	return filter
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

// stripComment removes a comment that starts with # at the line's start or after a space, outside
// quotes.
func stripComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#' && (i == 0 || line[i-1] == ' '):
			return line[:i]
		}
	}
	return line
}

// unquote trims a scalar and the quotes around it.
func unquote(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
		return value[1 : len(value)-1]
	}
	return value
}

// flowList reads a list such as [a, 'b'].
func flowList(value string) []string {
	value = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "["), "]")
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = unquote(item); item != "" {
			items = append(items, item)
		}
	}
	return items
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
