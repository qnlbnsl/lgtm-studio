package terminals

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// topic names the terminals in the change feed. The key of a change is the terminal's identifier.
const topic = "terminals"

// refreshKey is the key of a change that gives every watch of the terminals a new snapshot.
const refreshKey = "!refresh"

// The states of a terminal's record. See migrations/0001_terminals.sql.
const (
	stateStarting = "starting"
	stateOpen     = "open"
	stateClosing  = "closing"
	stateEnded    = "ended"
)

const (
	// maxTerminals is how many terminals a machine runs at once.
	maxTerminals = 8
	// maxNameBytes is the longest name of a terminal.
	maxNameBytes = 64
	// maxIdentifier is the longest identifier that a request may carry.
	maxIdentifier = 128
)

// record is a terminal's row.
type record struct {
	id            string
	name          string
	placeKind     string
	placeID       string
	checkoutKind  string
	checkoutID    string
	machineID     string
	folderLabel   string
	state         string
	openedAt      time.Time
	endedAt       *time.Time
	exitCode      *int32
	agentID       *string
	ownerRevision int64
}

const recordColumns = `id, name, place_kind, place_id, coalesce(checkout_kind, ''), coalesce(checkout_id, ''),
    machine_id, folder_label, state, opened_at, ended_at, exit_code, agent_id, owner_revision`

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func scanRecord(row pgx.Row) (record, error) {
	var r record
	err := row.Scan(&r.id, &r.name, &r.placeKind, &r.placeID, &r.checkoutKind, &r.checkoutID,
		&r.machineID, &r.folderLabel, &r.state, &r.openedAt, &r.endedAt, &r.exitCode, &r.agentID, &r.ownerRevision)
	return r, err
}

func readRecord(ctx context.Context, q querier, id string) (record, error) {
	return scanRecord(q.QueryRow(ctx, `SELECT `+recordColumns+` FROM terminals WHERE id = $1`, id))
}

// listed reads the terminals that the list shows: every terminal that started, and the ended ones
// until they leave the list.
func listed(ctx context.Context, q querier) ([]record, error) {
	rows, err := q.Query(ctx, `SELECT `+recordColumns+` FROM terminals WHERE state <> 'starting' ORDER BY opened_at, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (record, error) { return scanRecord(row) })
}

// view is a record as the website sees it. A closing terminal shows as ended.
func (r record) view() *lgtmv1.Terminal {
	t := &lgtmv1.Terminal{
		Id: r.id, Name: r.name, RunnerId: r.machineID, FolderLabel: r.folderLabel,
		AgentId: r.agentID, OpenedAt: timestamppb.New(r.openedAt), ExitCode: r.exitCode, Place: &lgtmv1.TerminalPlace{},
	}
	switch r.placeKind {
	case "project":
		t.Place.Place = &lgtmv1.TerminalPlace_ProjectId{ProjectId: r.placeID}
	case "repository":
		t.Place.Place = &lgtmv1.TerminalPlace_RepositoryId{RepositoryId: r.placeID}
	default:
		t.Place.Place = &lgtmv1.TerminalPlace_RunnerId{RunnerId: r.placeID}
	}
	switch r.checkoutKind {
	case "agent":
		t.Place.Checkout = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: r.checkoutID}}
	case "folder":
		t.Place.Checkout = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: r.checkoutID}}
	}
	if r.state == stateOpen || r.state == stateStarting {
		t.State = lgtmv1.TerminalState_TERMINAL_STATE_OPEN
	} else {
		t.State = lgtmv1.TerminalState_TERMINAL_STATE_ENDED
	}
	return t
}

// place is where a new terminal runs, as the server found it in its records.
type place struct {
	kind         string
	id           string
	checkoutKind string
	checkoutID   string
	machineID    string
	// cwd is the absolute folder of the shell on the machine. Empty leaves the choice to the
	// machine, which uses its workspace folder or its home folder.
	cwd   string
	label string
}

// The checkouts of a project: an agent's worktree, read as the Checkouts part reads it.
const agentQuery = `
SELECT a.id, a.machine_id, a.name, coalesce(a.worktree_path, '') FROM agents a WHERE a.id = $1 AND a.project_id = $2`

const folderQuery = `
SELECT f.id, f.machine_id, r.name, f.resolved_path FROM repository_folders f JOIN repositories r ON r.id = f.repository_id AND NOT r.scratch`

// resolvePlace finds the machine and the folder of a terminal's place. A project's terminal runs
// in its lead's worktree unless the request names another checkout of the project, and in the
// project's main checkout when its lead has no worktree. A repository's runs in its main checkout.
// A machine's runs in the machine's workspace folder.
func resolvePlace(ctx context.Context, q querier, req *lgtmv1.TerminalPlace) (place, error) {
	checkout := req.GetCheckout()
	var p place
	scanCheckout := func(row pgx.Row, kind string) error {
		p.checkoutKind = kind
		return row.Scan(&p.checkoutID, &p.machineID, &p.label, &p.cwd)
	}
	switch where := req.GetPlace().(type) {
	case *lgtmv1.TerminalPlace_ProjectId:
		if !validIdentifier(where.ProjectId) {
			return place{}, errInvalid
		}
		p.kind, p.id = "project", where.ProjectId
		var folderID, leadID string
		err := q.QueryRow(ctx, `SELECT folder_id, lead_agent_id FROM projects WHERE id = $1 AND NOT deleted`, p.id).Scan(&folderID, &leadID)
		if errors.Is(err, pgx.ErrNoRows) {
			return place{}, errNoPlace
		}
		if err != nil {
			return place{}, err
		}
		switch ref := checkout.GetPlace().(type) {
		case nil:
			if checkout != nil {
				return place{}, errInvalid
			}
			err = scanCheckout(q.QueryRow(ctx, agentQuery, leadID, p.id), "agent")
			if err == nil && p.cwd == "" || errors.Is(err, pgx.ErrNoRows) {
				p = place{kind: p.kind, id: p.id}
				err = scanCheckout(q.QueryRow(ctx, folderQuery+` WHERE f.id = $1`, folderID), "folder")
			}
		case *lgtmv1.CheckoutRef_AgentId:
			err = scanCheckout(q.QueryRow(ctx, agentQuery, ref.AgentId, p.id), "agent")
		case *lgtmv1.CheckoutRef_FolderId:
			if ref.FolderId != folderID {
				return place{}, errNoCheckout
			}
			err = scanCheckout(q.QueryRow(ctx, folderQuery+` WHERE f.id = $1`, folderID), "folder")
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return place{}, errNoCheckout
		}
		if err != nil {
			return place{}, err
		}
	case *lgtmv1.TerminalPlace_RepositoryId:
		if !validIdentifier(where.RepositoryId) {
			return place{}, errInvalid
		}
		p.kind, p.id = "repository", where.RepositoryId
		var err error
		switch ref := checkout.GetPlace().(type) {
		case nil:
			if checkout != nil {
				return place{}, errInvalid
			}
			err = scanCheckout(q.QueryRow(ctx, folderQuery+` WHERE f.repository_id = $1 ORDER BY f.id LIMIT 1`, p.id), "folder")
		case *lgtmv1.CheckoutRef_FolderId:
			err = scanCheckout(q.QueryRow(ctx, folderQuery+` WHERE f.id = $1 AND f.repository_id = $2`, ref.FolderId, p.id), "folder")
		default:
			return place{}, errNoCheckout
		}
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, p.id).Scan(&exists); err != nil {
				return place{}, err
			}
			if !exists {
				return place{}, errNoPlace
			}
			return place{}, errNoCheckout
		}
		if err != nil {
			return place{}, err
		}
	case *lgtmv1.TerminalPlace_RunnerId:
		if !validIdentifier(where.RunnerId) || checkout != nil {
			return place{}, errInvalid
		}
		p.kind, p.id, p.machineID = "machine", where.RunnerId, where.RunnerId
		var facts []byte
		err := q.QueryRow(ctx, `SELECT coalesce(nullif(name, ''), host_name), facts FROM machines WHERE id = $1`, p.id).Scan(&p.label, &facts)
		if errors.Is(err, pgx.ErrNoRows) {
			return place{}, errNoPlace
		}
		if err != nil {
			return place{}, err
		}
		// The workspace folder is the machine's repository root when it reported one. Without it,
		// the machine chooses.
		var decoded linkv1.Facts
		if len(facts) > 0 && proto.Unmarshal(facts, &decoded) == nil && strings.HasPrefix(decoded.GetRepositoryRoot(), "/") {
			p.cwd = decoded.GetRepositoryRoot()
		}
	default:
		return place{}, errInvalid
	}
	if p.checkoutKind != "" && p.cwd == "" {
		return place{}, errNoCheckout
	}
	return p, nil
}

// insertTerminal stores a new terminal in the state starting. It refuses a machine that runs the
// most terminals already. A name that is empty becomes "Terminal {n}" with the lowest n that no
// terminal of the place uses.
func insertTerminal(ctx context.Context, tx *store.Tx, id, name string, p place, now time.Time) (record, error) {
	// One open at a time per machine, so that two opens cannot both take the eighth place.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('terminals ' || $1, 0))`, p.machineID); err != nil {
		return record{}, err
	}
	var running int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM terminals WHERE machine_id = $1 AND state <> 'ended'`, p.machineID).Scan(&running); err != nil {
		return record{}, err
	}
	if running >= maxTerminals {
		return record{}, errTooMany
	}
	if name == "" {
		rows, err := tx.Query(ctx, `SELECT name FROM terminals WHERE place_kind = $1 AND place_id = $2 AND state <> 'ended'`, p.kind, p.id)
		if err != nil {
			return record{}, err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return record{}, err
		}
		used := make(map[string]bool, len(names))
		for _, n := range names {
			used[n] = true
		}
		for n := 1; ; n++ {
			if candidate := "Terminal " + strconv.Itoa(n); !used[candidate] {
				name = candidate
				break
			}
		}
	}
	r := record{
		id: id, name: name, placeKind: p.kind, placeID: p.id, checkoutKind: p.checkoutKind, checkoutID: p.checkoutID,
		machineID: p.machineID, folderLabel: p.label, state: stateStarting, openedAt: now,
	}
	_, err := tx.Exec(ctx, `
INSERT INTO terminals (id, name, place_kind, place_id, checkout_kind, checkout_id, machine_id, folder_label, state, opened_at)
VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), $7, $8, 'starting', $9)`,
		r.id, r.name, r.placeKind, r.placeID, r.checkoutKind, r.checkoutID, r.machineID, r.folderLabel, r.openedAt)
	return r, err
}

// setState changes a terminal's state and records the change. An ended terminal stays ended.
func setState(ctx context.Context, tx *store.Tx, id, state string, exitCode *int32) (bool, error) {
	var tag string
	var err error
	if state == stateEnded {
		err = tx.QueryRow(ctx, `
UPDATE terminals SET state = 'ended', owner_revision = -abs(owner_revision), ended_at = now(), exit_code = coalesce($2, exit_code)
WHERE id = $1 AND state <> 'ended' RETURNING id`, id, exitCode).Scan(&tag)
	} else {
		err = tx.QueryRow(ctx, `UPDATE terminals SET state = $2 WHERE id = $1 AND state <> 'ended' RETURNING id`, id, state).Scan(&tag)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, tx.Record(store.ChangeRef{Topic: topic, Key: id, Change: store.Saved})
}

// validName checks a name: 1 to 64 bytes of text without control characters.
func validName(name string) bool {
	return name != "" && len(name) <= maxNameBytes && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl) &&
		strings.TrimSpace(name) == name
}

func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxIdentifier && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}
