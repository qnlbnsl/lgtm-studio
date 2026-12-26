package actions

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// topic names the action runs in the change feed. The scope is the place of the run.
const topic = "action_runs"

// keptRuns is how many runs the server keeps for each project and each repository.
const keptRuns = 200

// The limits of the part, from the design of part 9.
const (
	maxIdentifier  = 128
	maxNameBytes   = 512
	maxReasonBytes = 512
)

// The starters of a run.
const (
	starterOwner   = "owner"
	starterAgent   = "agent"
	starterTrigger = "trigger"
)

// The refusals of the part. Each is a domain error, so that it leaves a write unchanged.
var (
	errInvalid     = store.NewDomainError("The request is not valid.")
	errPath        = store.NewDomainError("The action file is not valid.")
	errNoPlace     = store.NewDomainError("The project or repository was not found.")
	errNoCheckout  = store.NewDomainError("The project or repository has no checkout for actions.")
	errNoAction    = store.NewDomainError("The action file was not found.")
	errNoRun       = store.NewDomainError("The action run was not found.")
	errNoAgent     = store.NewDomainError("The agent has no checkout for actions.")
	errCommit      = store.NewDomainError("The commit is not valid.")
	errInternal    = errors.New("The server could not complete the request.")
	errNoHead      = errors.New("The machine did not name the head of the checkout.")
	errMachineCall = errors.New("The machine could not complete the call.")
)

// The fixed reasons of a run that the machine did not end itself.
const (
	sentenceNotTaken       = "The machine did not take the run."
	sentenceMachineRemoved = "The machine was removed."
	sentenceRestarted      = "The machine restarted during the run."
	sentenceCancelled      = "The owner cancelled the run."
)

// place is the project or the repository of a run. Exactly one is set.
type place struct {
	projectID, repositoryID string
}

func (p place) valid() bool {
	return (p.projectID == "") != (p.repositoryID == "") && validIdentifier(p.projectID+p.repositoryID)
}

// scope is the place's scope in the change feed and in the kept listings.
func (p place) scope() string {
	if p.projectID != "" {
		return "project:" + p.projectID
	}
	return "repository:" + p.repositoryID
}

func validIdentifier(id string) bool {
	return id != "" && validText(id, maxIdentifier)
}

// validText accepts valid UTF-8 of at most limit bytes without a zero byte.
func validText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// validActionPath accepts an action file directly in .github/workflows/ that ends in .yml or .yaml.
func validActionPath(p string) bool {
	return studioevents.Workflow(p)
}

// validCommit accepts a full object name of Git.
func validCommit(commit string) bool {
	if len(commit) != 40 && len(commit) != 64 {
		return false
	}
	for _, c := range commit {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// target is where the runs of a place work: the machine and the checkout, the branch that a run
// names, and the project's check and full run.
type target struct {
	place        place
	repositoryID string
	machineID    string
	checkoutPath string
	branch       string
	// mergeTarget is the project's merge target, and empty for a repository.
	mergeTarget   string
	checkAction   *string
	fullRunAction *string
}

// resolvePlace finds the worktree of a project's lead or the checkout of the repository's active
// project. A repository without an active project uses its first attached folder.
func resolvePlace(ctx context.Context, q querier, pl place) (target, error) {
	if !pl.valid() {
		return target{}, errInvalid
	}
	t := target{place: pl}
	if pl.projectID != "" {
		var machineID, worktree *string
		err := q.QueryRow(ctx, `
SELECT p.repository_id, a.machine_id, a.worktree_path, coalesce(a.branch, ''), coalesce(p.merge_target, ''),
    p.check_action, p.full_run_action
FROM projects p LEFT JOIN agents a ON a.id = p.lead_agent_id WHERE p.id = $1 AND NOT p.deleted`, pl.projectID).Scan(
			&t.repositoryID, &machineID, &worktree, &t.branch, &t.mergeTarget, &t.checkAction, &t.fullRunAction)
		if errors.Is(err, pgx.ErrNoRows) {
			return target{}, errNoPlace
		}
		if err != nil {
			return target{}, err
		}
		if machineID == nil || worktree == nil || *worktree == "" {
			return target{}, errNoCheckout
		}
		t.machineID, t.checkoutPath = *machineID, *worktree
		return t, nil
	}
	var machineID, folder *string
	err := q.QueryRow(ctx, `
SELECT r.id, r.main_branch, f.machine_id, f.resolved_path FROM repositories r
LEFT JOIN projects p ON p.repository_id = r.id AND p.kind = 'repository' AND NOT p.archived AND NOT p.deleted
LEFT JOIN repository_folders f ON f.repository_id = r.id AND (
    (f.id = p.folder_id AND f.machine_id = p.machine_id)
    OR (p.id IS NULL AND f.id = (SELECT id FROM repository_folders WHERE repository_id = r.id ORDER BY id LIMIT 1))
)
WHERE r.id = $1`, pl.repositoryID).Scan(&t.repositoryID, &t.branch, &machineID, &folder)
	if errors.Is(err, pgx.ErrNoRows) {
		return target{}, errNoPlace
	}
	if err != nil {
		return target{}, err
	}
	if machineID == nil || folder == nil {
		return target{}, errNoCheckout
	}
	t.machineID, t.checkoutPath = *machineID, *folder
	return t, nil
}

// resolveSharedAgentCheckout follows the folder of a repository lead or a worker without its
// own worktree. A worker in its lead's checkout uses the lead's worktree on the same machine.
func resolveSharedAgentCheckout(ctx context.Context, q querier, agentID string, where *target) error {
	var kind string
	err := q.QueryRow(ctx, `
SELECT p.kind, coalesce(nullif(leader.worktree_path, ''), f.resolved_path),
    CASE WHEN nullif(leader.worktree_path, '') IS NOT NULL THEN coalesce(leader.branch, '') ELSE r.main_branch END
FROM agents a
JOIN projects p ON p.id = a.project_id AND NOT p.deleted
JOIN repositories r ON r.id = p.repository_id
JOIN repository_folders f
    ON f.id = coalesce(a.checkout_folder_id, p.folder_id) AND f.machine_id = a.machine_id AND f.repository_id = r.id
LEFT JOIN agents leader ON leader.id = a.started_by_agent_id AND leader.project_id = a.project_id
    AND leader.machine_id = a.machine_id AND coalesce(leader.checkout_folder_id, p.folder_id) = f.id
WHERE a.id = $1`, agentID).Scan(&kind, &where.checkoutPath, &where.branch)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && where.checkoutPath == "") {
		return errNoAgent
	}
	if err == nil && kind == "repository" {
		where.place = place{repositoryID: where.repositoryID}
	}
	return err
}

// role is the role of an action file for a project: its check or its full run.
func (t target) role(path string) lgtmv1.ActionRole {
	switch {
	case t.place.projectID == "":
		return lgtmv1.ActionRole_ACTION_ROLE_UNSPECIFIED
	case t.fullRunAction != nil && *t.fullRunAction == path:
		return lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN
	case t.checkAction != nil && *t.checkAction == path:
		return lgtmv1.ActionRole_ACTION_ROLE_CHECK
	}
	return lgtmv1.ActionRole_ACTION_ROLE_UNSPECIFIED
}

// newRun is a run to store.
type newRun struct {
	where          target
	path, name     string
	commit         string
	starter        string
	starterAgentID string
	trigger        string
	baseBranch     string
	pullAction     string
	studioEvent    string
	subscriptionID string
	studioEventKey string
	studioDigest   string
	inputs         map[string]any
}

// createRun stores a queued run, keeps the newest runs of its place, and records the changes.
func createRun(ctx context.Context, tx *store.Tx, r newRun) (string, error) {
	if !validCommit(r.commit) {
		return "", errCommit
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	name := clip(r.name, maxNameBytes)
	if name == "" || !validText(name, maxNameBytes) {
		name = strings.TrimSuffix(path.Base(r.path), path.Ext(r.path))
	}
	r.name = name
	var options workflowOptions
	file, err := readCachedFile(ctx, tx, r.where.place.scope(), r.path)
	switch {
	case err == nil:
		options = file.options
	case !errors.Is(err, errNoAction):
		return "", err
	}
	if r.subscriptionID != "" {
		// A listing of another branch must not change the selected file.
		if options.WorkflowSHA256 != r.studioDigest {
			options = workflowOptions{WorkflowSHA256: r.studioDigest}
		} else if file.name != "" {
			name = file.name
			r.name = name
		}
	}
	ok, err := approved(ctx, tx, r.where.repositoryID, r.path, options.WorkflowSHA256)
	if err != nil {
		return "", err
	}
	if !ok {
		// Ignore just this automatic trigger. Other approved workflows for the
		// same merge must still run, and approval must not replay old events.
		if r.starter == starterTrigger {
			return "", nil
		}
		return "", errApproval
	}
	action := actionContext(r, options)
	payload, err := json.Marshal(action.payload)
	if err != nil {
		return "", err
	}
	group := strings.ToLower(strings.TrimSpace(interpolateWorkflow(options.ConcurrencyGroup, action.values)))
	cancel := strings.EqualFold(strings.TrimSpace(interpolateWorkflow(options.CancelInProgress, action.values)), "true")
	displayName := strings.TrimSpace(interpolateWorkflow(options.RunName, action.values))
	if displayName == "" || !validText(displayName, 1024) {
		displayName = name
	}
	var projectID, agentID *string
	if r.where.place.projectID != "" {
		projectID = &r.where.place.projectID
	}
	if r.starter == starterAgent {
		agentID = &r.starterAgentID
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role,
    starter, starter_agent_id, trigger, event_name, event_payload, workflow_name, concurrency_group, cancel_in_progress, workflow_sha256, subscription_id, studio_event_key)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)`,
		id, projectID, r.where.repositoryID, r.path, clip(displayName, maxNameBytes), r.commit, clip(r.where.branch, 255), r.where.machineID,
		r.where.checkoutPath, int16(r.where.role(r.path)), r.starter, agentID, r.trigger, action.eventName, payload, name,
		clip(group, maxNameBytes), cancel, options.WorkflowSHA256, r.subscriptionID, r.studioEventKey); err != nil {
		return "", err
	}
	if err := recordRun(tx, r.where.place, id); err != nil {
		return "", err
	}
	return id, pruneRuns(ctx, tx, r.where.place)
}

// pruneRuns removes the ended runs of a place beyond the newest 200.
func pruneRuns(ctx context.Context, tx *store.Tx, pl place) error {
	condition, id := `project_id = $1`, pl.projectID
	if pl.projectID == "" {
		condition, id = `repository_id = $1 AND project_id IS NULL`, pl.repositoryID
	}
	rows, err := tx.Query(ctx, `
DELETE FROM action_runs WHERE id IN (
    SELECT id FROM action_runs WHERE `+condition+` ORDER BY created_at DESC, id DESC OFFSET $2)
AND state >= 3 RETURNING id`, id, keptRuns)
	if err != nil {
		return err
	}
	removed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, runID := range removed {
		if err := tx.Record(store.ChangeRef{Topic: topic, Scope: pl.scope(), Key: runID, Change: store.Removed}); err != nil {
			return err
		}
	}
	return nil
}

// recordRun records a changed run in the feed.
func recordRun(tx *store.Tx, pl place, id string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Scope: pl.scope(), Key: id, Change: store.Saved})
}

// runRecord is the part of a run's row that the writes of the part need.
type runRecord struct {
	id, repositoryID string
	place            place
	machineID        string
	checkoutPath     string
	commit, path     string
	branch           string
	state            lgtmv1.RunState
	sent, cancelSent bool
	// reason of a run that a machine has is the reason of its cancellation, and is empty otherwise.
	reason string
}

// readRunRecord reads one run, and locks its row inside a write.
func readRunRecord(ctx context.Context, q querier, id string, lock bool) (runRecord, error) {
	if !validIdentifier(id) {
		return runRecord{}, errInvalid
	}
	sql := `
SELECT id, coalesce(project_id, ''), repository_id, machine_id, checkout_path, commit, path, branch, state, sent, cancel_sent, reason
FROM action_runs WHERE id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	var r runRecord
	var state int16
	err := q.QueryRow(ctx, sql, id).Scan(&r.id, &r.place.projectID, &r.repositoryID, &r.machineID, &r.checkoutPath,
		&r.commit, &r.path, &r.branch, &state, &r.sent, &r.cancelSent, &r.reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return runRecord{}, errNoRun
	}
	if err != nil {
		return runRecord{}, err
	}
	r.state = lgtmv1.RunState(state)
	if r.place.projectID == "" {
		r.place.repositoryID = r.repositoryID
	}
	return r, nil
}

// cancelled returns why a run that a machine has was cancelled, or an empty text.
func (r runRecord) cancelled() string {
	if !r.sent {
		return ""
	}
	return r.reason
}

func open(state lgtmv1.RunState) bool {
	return state == lgtmv1.RunState_RUN_STATE_QUEUED || state == lgtmv1.RunState_RUN_STATE_RUNNING
}

// endRun ends an open run with an outcome. A step that never started is skipped, and a step that
// runs takes the run's outcome. The end waits to reach the agent of an agent's run and the lead of
// a nightly run.
func (p *Part) endRun(ctx context.Context, tx *store.Tx, id string, outcome lgtmv1.RunState, reason string, tests *lgtmv1.TestCounts) error {
	r, err := readRunRecord(ctx, tx, id, true)
	if err != nil || !open(r.state) {
		return err
	}
	var encoded []byte
	if tests != nil {
		if encoded, err = proto.Marshal(tests); err != nil {
			return err
		}
	}
	var trigger string
	if err := tx.QueryRow(ctx, `
UPDATE action_runs SET state = $2, reason = $3, tests = $4, ended_at = clock_timestamp(),
    notice_pending = (starter = 'agent' OR trigger = 'nightly')
WHERE id = $1 RETURNING trigger`, id, int16(outcome), clip(reason, maxReasonBytes), encoded).Scan(&trigger); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE action_run_steps SET state = CASE WHEN state = 1 THEN 7 ELSE $2::smallint END, ended_at = clock_timestamp()
WHERE run_id = $1 AND state <= 2`, id, int16(outcome)); err != nil {
		return err
	}
	if trigger == "nightly" && r.place.projectID != "" && p.nightlyNotification != nil {
		if err := p.nightlyNotification(ctx, tx, id, r.place.projectID, outcome); err != nil {
			return err
		}
	}
	return recordRun(tx, r.place, id)
}

// runFilter selects runs: the newest of a place, or one run.
type runFilter struct {
	place place
	runID string
	limit int
}

const runColumns = `id, coalesce(project_id, ''), repository_id, path, name, commit, branch, state, reason, created_at,
    started_at, ended_at, tests, machine_id, role, attempt, retry_of`

// readRuns reads runs with their jobs and steps, newest first.
func readRuns(ctx context.Context, q querier, filter runFilter) ([]*lgtmv1.ActionRun, error) {
	var rows pgx.Rows
	var err error
	switch {
	case filter.runID != "":
		rows, err = q.Query(ctx, `SELECT `+runColumns+` FROM action_runs WHERE id = $1`, filter.runID)
	case filter.place.projectID != "":
		rows, err = q.Query(ctx, `SELECT `+runColumns+` FROM action_runs WHERE project_id = $1
ORDER BY created_at DESC, id DESC LIMIT $2`, filter.place.projectID, filter.limit)
	default:
		rows, err = q.Query(ctx, `SELECT `+runColumns+` FROM action_runs WHERE repository_id = $1 AND project_id IS NULL
ORDER BY created_at DESC, id DESC LIMIT $2`, filter.place.repositoryID, filter.limit)
	}
	if err != nil {
		return nil, err
	}
	runs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*lgtmv1.ActionRun, error) {
		run := &lgtmv1.ActionRun{}
		var state, role, attempt int16
		var created time.Time
		var started, ended *time.Time
		var tests []byte
		if err := row.Scan(&run.Id, &run.ProjectId, &run.RepositoryId, &run.Path, &run.Name, &run.Commit, &run.Branch,
			&state, &run.Reason, &created, &started, &ended, &tests, &run.RunnerId, &role, &attempt, &run.RetryOfRunId); err != nil {
			return nil, err
		}
		run.State = lgtmv1.RunState(state)
		run.Role = lgtmv1.ActionRole(role)
		run.Attempt = uint32(attempt)
		run.CreatedAt = timestamppb.New(created)
		if started != nil {
			run.StartedAt = timestamppb.New(*started)
		}
		if ended != nil {
			run.EndedAt = timestamppb.New(*ended)
		}
		if tests != nil {
			run.Tests = &lgtmv1.TestCounts{}
			if err := proto.Unmarshal(tests, run.Tests); err != nil {
				return nil, err
			}
		}
		return run, nil
	})
	if err != nil || len(runs) == 0 {
		return runs, err
	}
	return runs, readJobs(ctx, q, runs)
}

// readJobs reads the jobs and steps of runs. A job's state follows from its steps.
func readJobs(ctx context.Context, q querier, runs []*lgtmv1.ActionRun) error {
	byID := make(map[string]*lgtmv1.ActionRun, len(runs))
	ids := make([]string, 0, len(runs))
	for _, run := range runs {
		byID[run.GetId()] = run
		ids = append(ids, run.GetId())
	}
	rows, err := q.Query(ctx, `SELECT run_id, id, name FROM action_run_jobs WHERE run_id = ANY($1) ORDER BY run_id, job`, ids)
	if err != nil {
		return err
	}
	type jobRow struct{ RunID, ID, Name string }
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[jobRow])
	if err != nil {
		return err
	}
	for _, j := range jobs {
		run := byID[j.RunID]
		run.Jobs = append(run.Jobs, &lgtmv1.RunJob{Id: j.ID, Name: j.Name})
	}
	rows, err = q.Query(ctx, `
SELECT run_id, job, name, state, exit_code, started_at, ended_at FROM action_run_steps
WHERE run_id = ANY($1) ORDER BY run_id, job, step`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var runID, name string
		var job int32
		var state int16
		var exit *int32
		var started, ended *time.Time
		if err := rows.Scan(&runID, &job, &name, &state, &exit, &started, &ended); err != nil {
			return err
		}
		run := byID[runID]
		if int(job) >= len(run.Jobs) {
			continue
		}
		step := &lgtmv1.RunStep{Name: name, State: lgtmv1.RunState(state), ExitCode: exit}
		if started != nil {
			step.StartedAt = timestamppb.New(*started)
		}
		if ended != nil {
			step.EndedAt = timestamppb.New(*ended)
		}
		run.Jobs[job].Steps = append(run.Jobs[job].Steps, step)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, run := range runs {
		for _, job := range run.Jobs {
			job.State = jobState(job.GetSteps(), run.GetState())
		}
	}
	return nil
}

// jobState is the state of a job from its steps: queued before any step starts, running while one
// runs or some are left. An interrupted step marks its job cancelled when the run was cancelled.
// A job without steps has the run's state.
func jobState(steps []*lgtmv1.RunStep, run lgtmv1.RunState) lgtmv1.RunState {
	if len(steps) == 0 {
		return run
	}
	queued, ended, skipped := 0, 0, 0
	interrupted := false
	worst := lgtmv1.RunState_RUN_STATE_PASSED
	for _, step := range steps {
		switch state := step.GetState(); state {
		case lgtmv1.RunState_RUN_STATE_QUEUED:
			queued++
		case lgtmv1.RunState_RUN_STATE_RUNNING:
		default:
			ended++
			interrupted = interrupted || state == lgtmv1.RunState_RUN_STATE_CANCELLED
			switch state {
			case lgtmv1.RunState_RUN_STATE_SKIPPED:
				skipped++
			case lgtmv1.RunState_RUN_STATE_FAILED:
				worst = lgtmv1.RunState_RUN_STATE_FAILED
			case lgtmv1.RunState_RUN_STATE_ERRORED, lgtmv1.RunState_RUN_STATE_CANCELLED:
				if worst != lgtmv1.RunState_RUN_STATE_FAILED {
					worst = state
				}
			}
		}
	}
	switch {
	case queued == len(steps):
		return lgtmv1.RunState_RUN_STATE_QUEUED
	case ended < len(steps):
		return lgtmv1.RunState_RUN_STATE_RUNNING
	case interrupted && run == lgtmv1.RunState_RUN_STATE_CANCELLED:
		return lgtmv1.RunState_RUN_STATE_CANCELLED
	case skipped == len(steps):
		return lgtmv1.RunState_RUN_STATE_SKIPPED
	}
	return worst
}

// cachedFile is an action file of a place as its checkout last listed it.
type cachedFile struct {
	path, name   string
	triggerLines []string
	options      workflowOptions
}

func readCachedFiles(ctx context.Context, q querier, scope string) ([]cachedFile, error) {
	rows, err := q.Query(ctx, `SELECT path, name, trigger_lines, workflow_options FROM action_files WHERE scope = $1 ORDER BY path`, scope)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cachedFile, error) {
		var f cachedFile
		var options []byte
		err := row.Scan(&f.path, &f.name, &f.triggerLines, &options)
		if err == nil && len(options) != 0 {
			err = json.Unmarshal(options, &f.options)
		}
		return f, err
	})
}

func readCachedFile(ctx context.Context, q querier, scope, filePath string) (cachedFile, error) {
	f := cachedFile{path: filePath}
	var options []byte
	err := q.QueryRow(ctx, `SELECT name, trigger_lines, workflow_options FROM action_files WHERE scope = $1 AND path = $2`, scope, filePath).Scan(
		&f.name, &f.triggerLines, &options)
	if errors.Is(err, pgx.ErrNoRows) {
		return cachedFile{}, errNoAction
	}
	if err == nil && len(options) != 0 {
		err = json.Unmarshal(options, &f.options)
	}
	return f, err
}

// keepListing replaces the kept action files of a place with a new listing. A file whose path is
// not an action file's is left out.
func keepListing(ctx context.Context, tx *store.Tx, pl place, files []*linkv1.ActionFile, at time.Time) error {
	scope := pl.scope()
	if _, err := tx.Exec(ctx, `DELETE FROM action_files WHERE scope = $1`, scope); err != nil {
		return err
	}
	for _, file := range files {
		if !validActionPath(file.GetPath()) {
			continue
		}
		lines := append([]string{}, file.GetTriggerLines()...)
		if len(lines) > 32 {
			lines = lines[:32]
		}
		clean := validText(file.GetName(), maxNameBytes)
		for _, line := range lines {
			clean = clean && validText(line, maxNameBytes)
		}
		if !clean {
			// PostgreSQL keeps only valid text, so a file with another line is not kept.
			continue
		}
		options, err := json.Marshal(fileOptions(file))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO action_files (scope, path, name, trigger_lines, workflow_options) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
			scope, file.GetPath(), clip(file.GetName(), maxNameBytes), lines, options); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
INSERT INTO action_listings (scope, listed_at) VALUES ($1, $2) ON CONFLICT (scope) DO UPDATE SET listed_at = EXCLUDED.listed_at`,
		scope, at)
	return err
}

// clip keeps at most limit bytes of a text, cut at a character's start.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
