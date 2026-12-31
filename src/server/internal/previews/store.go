package previews

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// topic names the previews in the change feed. The scope is the place of the preview.
const topic = "previews"

// The limits of a preview, from the design of part 9.
const (
	maxNameBytes    = 64
	maxCommandBytes = 1024
	maxIdentifier   = 128
)

// The states of a preview as the table keeps them.
const (
	stateStopped  = "stopped"
	stateStarting = "starting"
	stateRunning  = "running"
	stateFailed   = "failed"
)

// The refusals of the part. Each is a domain error, so that it leaves a write unchanged.
var (
	errInvalid      = store.NewDomainError("The preview is not valid.")
	errOfferChanged = store.NewDomainError("The preview command changed since it was shown.")
	errName         = store.NewDomainError("The name must hold 1 to 64 bytes.")
	errCommand      = store.NewDomainError("The command must hold 1 to 1,024 bytes.")
	errPort         = store.NewDomainError("The port must be from 1 to 65535.")
	errNameTaken    = store.NewDomainError("Another preview has this name.")
	errNoPreview    = store.NewDomainError("The preview was not found.")
	errNoPlace      = store.NewDomainError("The project or repository was not found.")
	errNotConnected = store.NewDomainError("The machine is not connected.")
	errNotPermitted = store.NewDomainError("The owner's permission for this import does not cover this preview.")
	errNoCheckout   = store.NewDomainError("The machine has no checkout for this preview.")
	errNotRunning   = store.NewDomainError("The preview is not running.")
	errStopFirst    = store.NewDomainError("Stop the preview before changing its command, port or machine.")
)

// sentenceNotStarted is the error of a preview whose start the machine did not take.
const sentenceNotStarted = "The machine did not start the preview."

// place is the project or the repository of a preview. Exactly one is set.
type place struct {
	projectID, repositoryID string
}

func (p place) valid() bool {
	return (p.projectID == "") != (p.repositoryID == "") && validIdentifier(p.projectID+p.repositoryID)
}

// scope is the place's scope in the change feed.
func (p place) scope() string {
	if p.projectID != "" {
		return "project:" + p.projectID
	}
	return "repository:" + p.repositoryID
}

func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxIdentifier && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

func validText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// record is one row of the table.
type record struct {
	id          string
	place       place
	name        string
	command     string
	port        int
	machineID   string
	state       string
	error       string
	startedAt   *time.Time
	reason      lgtmv1.PreviewFailureReason
	sprint      string
	private     bool
	foundScript *string // Only the first launch carries the offer. Never persisted.
}

const recordColumns = `v.id, coalesce(v.project_id, ''), coalesce(v.repository_id, ''), v.name, v.command, v.port,
    v.machine_id, v.state, v.error, v.started_at,
 coalesce((SELECT failure_reason FROM import_preview_launches WHERE preview_id=v.id AND NOT superseded),0),
 coalesce((SELECT sprint_id FROM import_preview_launches WHERE preview_id=v.id),''),
 EXISTS(SELECT 1 FROM import_preview_launches WHERE preview_id=v.id AND builder_assignment IS NOT NULL)`

func scanRecord(row pgx.Row, extra ...any) (record, error) {
	var r record
	err := row.Scan(append([]any{&r.id, &r.place.projectID, &r.place.repositoryID, &r.name, &r.command, &r.port,
		&r.machineID, &r.state, &r.error, &r.startedAt, &r.reason, &r.sprint, &r.private}, extra...)...)
	return r, err
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// readRecord reads one preview, and locks its row inside a write.
func readRecord(ctx context.Context, q querier, id string, lock bool) (record, error) {
	if !validIdentifier(id) {
		return record{}, errInvalid
	}
	sql := `SELECT ` + recordColumns + ` FROM previews v WHERE v.id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	r, err := scanRecord(q.QueryRow(ctx, sql, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return record{}, errNoPreview
	}
	return r, err
}

func publicRecord(ctx context.Context, q querier, id string, lock bool) (record, error) {
	r, err := readRecord(ctx, q, id, lock)
	if err == nil && r.private {
		return record{}, errNoPreview
	}
	return r, err
}

const publicOnly = ` AND NOT EXISTS (SELECT 1 FROM import_preview_launches b WHERE b.preview_id=v.id AND b.builder_assignment IS NOT NULL)`

// listColumns adds the machine's name and the checkout's branch to a record.
const listColumns = recordColumns + `,
    coalesce((SELECT coalesce(nullif(m.name, ''), m.host_name) FROM machines m WHERE m.id = v.machine_id), ''),
    coalesce(CASE WHEN v.project_id IS NOT NULL THEN
        (SELECT a.branch FROM projects p JOIN agents a ON a.id = p.lead_agent_id WHERE p.id = v.project_id)
    ELSE (SELECT r.main_branch FROM repositories r WHERE r.id = v.repository_id) END, '')`

// readList reads the previews of one place, by name.
func readList(ctx context.Context, q querier, p place) ([]*lgtmv1.Preview, error) {
	return orderedList(ctx, q, p, "v.name, v.id")
}

func orderedList(ctx context.Context, q querier, p place, order string) ([]*lgtmv1.Preview, error) {
	column, id := "project_id", p.projectID
	if p.repositoryID != "" {
		column, id = "repository_id", p.repositoryID
	}
	rows, err := q.Query(ctx, `SELECT `+listColumns+` FROM previews v WHERE v.`+column+` = $1`+publicOnly+` ORDER BY `+order, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*lgtmv1.Preview, error) {
		var machineName, branch string
		r, err := scanRecord(row, &machineName, &branch)
		if err != nil {
			return nil, err
		}
		return r.view(machineName, branch), nil
	})
}

// readOne reads one preview as the website receives it.
func readOne(ctx context.Context, q querier, id string) (*lgtmv1.Preview, error) {
	var machineName, branch string
	r, err := scanRecord(q.QueryRow(ctx, `SELECT `+listColumns+` FROM previews v WHERE v.id = $1`+publicOnly, id), &machineName, &branch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoPreview
	}
	if err != nil {
		return nil, err
	}
	return r.view(machineName, branch), nil
}

func (r record) view(machineName, branch string) *lgtmv1.Preview {
	preview := &lgtmv1.Preview{
		Id: r.id, ProjectId: r.place.projectID, RepositoryId: r.place.repositoryID, Name: r.name, Command: r.command, UseRunningSite: r.command == "",
		Port: uint32(r.port), RunnerId: r.machineID, RunnerName: machineName, Branch: branch,
		State: publicState(r.state), Error: r.error, ImportFailure: r.importFailure(),
	}
	if r.startedAt != nil {
		preview.StartedAt = timestamppb.New(*r.startedAt)
	}
	return preview
}

func publicState(state string) lgtmv1.PreviewState {
	switch state {
	case stateStarting:
		return lgtmv1.PreviewState_PREVIEW_STATE_STARTING
	case stateRunning:
		return lgtmv1.PreviewState_PREVIEW_STATE_RUNNING
	case stateFailed:
		return lgtmv1.PreviewState_PREVIEW_STATE_FAILED
	default:
		return lgtmv1.PreviewState_PREVIEW_STATE_STOPPED
	}
}

// reportedState is the table's state of a machine's report.
func reportedState(state linkv1.PreviewRunState) string {
	switch state {
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING:
		return stateStarting
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING:
		return stateRunning
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED:
		return stateFailed
	default:
		return stateStopped
	}
}

// active reports whether a preview's command may run on its machine.
func active(state string) bool { return state == stateStarting || state == stateRunning }

// placeExists reports whether a project or a repository exists.
func placeExists(ctx context.Context, q querier, p place) (bool, error) {
	var exists bool
	sql := `SELECT EXISTS (SELECT FROM projects WHERE id = $1)`
	id := p.projectID
	if p.repositoryID != "" {
		sql, id = `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, p.repositoryID
	}
	err := q.QueryRow(ctx, sql, id).Scan(&exists)
	return exists, err
}

// defaultMachine is the machine of a new preview without one: the machine of the project's lead,
// or of the repository's first main checkout.
func defaultMachine(ctx context.Context, q querier, p place) (string, error) {
	var machineID string
	var err error
	if p.projectID != "" {
		err = q.QueryRow(ctx, `
SELECT a.machine_id FROM projects p JOIN agents a ON a.id = p.lead_agent_id WHERE p.id = $1`, p.projectID).Scan(&machineID)
	} else {
		err = q.QueryRow(ctx, `
SELECT machine_id FROM repository_folders WHERE repository_id = $1 ORDER BY id LIMIT 1`, p.repositoryID).Scan(&machineID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoCheckout
	}
	return machineID, err
}

// checkoutPath is the folder in which a preview runs on its machine: the worktree of the project's
// lead, or the repository's main checkout on that machine.
func checkoutPath(ctx context.Context, q querier, r record) (string, error) {
	var path string
	var err error
	if r.place.projectID != "" {
		err = q.QueryRow(ctx, `
SELECT coalesce(a.worktree_path, '') FROM projects p JOIN agents a ON a.id = p.lead_agent_id
WHERE p.id = $1 AND a.machine_id = $2`, r.place.projectID, r.machineID).Scan(&path)
	} else {
		err = q.QueryRow(ctx, `
SELECT resolved_path FROM repository_folders WHERE repository_id = $1 AND machine_id = $2 ORDER BY id LIMIT 1`,
			r.place.repositoryID, r.machineID).Scan(&path)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && path == "") {
		return "", errNoCheckout
	}
	return path, err
}

// insertRecord adds a preview. A name that the place already has is refused.
func insertRecord(ctx context.Context, tx *store.Tx, r record) error {
	_, err := tx.Exec(ctx, `
INSERT INTO previews (id, project_id, repository_id, name, command, port, machine_id, save_order)
VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), $4, $5, $6, $7,
 (SELECT coalesce(max(save_order), 0) + 1 FROM previews WHERE project_id = $2 OR repository_id = $3))`,
		r.id, r.place.projectID, r.place.repositoryID, r.name, r.command, r.port, r.machineID)
	return nameTaken(err)
}

// updateDefinition changes a preview's name, command, port and machine.
func updateDefinition(ctx context.Context, tx *store.Tx, r record) error {
	if _, err := tx.Exec(ctx, "DELETE FROM import_preview_launches WHERE preview_id=$1", r.id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE previews SET name = $2, command = $3, port = $4, machine_id = $5 WHERE id = $1`,
		r.id, r.name, r.command, r.port, r.machineID)
	return nameTaken(err)
}

func nameTaken(err error) error {
	var dbErr *store.Error
	if errors.As(err, &dbErr) && dbErr.SQLState == "23505" &&
		(dbErr.Constraint == "previews_project_name" || dbErr.Constraint == "previews_repository_name") {
		return errNameTaken
	}
	return err
}

// setState stores a preview's state and records the change.
func setState(ctx context.Context, tx *store.Tx, r record, state, failure string, reason lgtmv1.PreviewFailureReason, started bool) error {
	sql := `UPDATE previews SET state = $2, error = $3 WHERE id = $1`
	if started {
		sql = `UPDATE previews SET state = $2, error = $3, started_at = transaction_timestamp() WHERE id = $1`
	}
	if _, err := tx.Exec(ctx, sql, r.id, state, failure); err != nil {
		return err
	}
	if state == stateStopped {
		reason = lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED
	}
	if state == stateRunning && !r.private {
		if err := supersedeFailed(ctx, tx, r); err != nil {
			return err
		}
	}
	// Queuing a retry is not proof of recovery. Keep the blocker until the
	// runner observes a web response. A duplicate running event must not
	// erase a browser observation made after that response.
	if _, err := tx.Exec(ctx, `UPDATE import_preview_launches
 SET failure_reason=CASE WHEN $3 THEN failure_reason ELSE $2 END,
 superseded=CASE WHEN $4 THEN false ELSE superseded END
 WHERE preview_id=$1`, r.id, int32(reason), state == stateStarting, started); err != nil {
		return err
	}
	return saved(tx, r)
}

// saved records a changed preview in the feed.
func saved(tx *store.Tx, r record) error {
	if r.private {
		return nil
	}
	return tx.Record(store.ChangeRef{Topic: topic, Scope: r.place.scope(), Key: r.id, Change: store.Saved})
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
