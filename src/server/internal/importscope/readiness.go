package importscope

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type rowReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// settled is the one rule for a part d of the discovery: it has its result, or the owner goes on
// without it. A part that errored, was interrupted or is blocked has no result.
const settled = `(d.waived OR d.state='reused' OR d.state=CASE WHEN d.part='architecture' THEN 'mapped' ELSE 'reported' END)`

// Discovery is what the discovery of an import has reached.
type Discovery struct {
	// Mapped reports that the architecture map is settled, and Settled that every part is.
	Mapped, Settled bool
}

// ReadDiscovery reads what the discovery of an import has reached. The scope choices of an import come
// after it: the lead's finding of a single product, the lead's questions, the owner's answers, Finish
// in Extras, the final draft and its approval, and the steps of the website all follow Settled.
func ReadDiscovery(ctx context.Context, q rowReader, project string) (d Discovery, err error) {
	err = q.QueryRow(ctx, `SELECT count(CASE WHEN d.part='architecture' THEN 1 END)=0, count(*)=0 FROM import_discovery d
 WHERE d.project_id=$1 AND NOT `+settled, project).Scan(&d.Mapped, &d.Settled)
	return d, err
}

// Finalize records that the lead finished the last step of the discovery. It changes nothing before every
// part is settled and the products are resolved, so an earlier draft or turn of the lead does not count.
func Finalize(ctx context.Context, tx *store.Tx, project string) error {
	tag, err := tx.Exec(ctx, `UPDATE projects SET import_finalized=true WHERE id=$1 AND NOT import_finalized
 AND NOT EXISTS(SELECT 1 FROM import_discovery d WHERE d.project_id=$1 AND NOT `+settled+`)
 AND (EXISTS(SELECT 1 FROM import_discovery WHERE project_id=$1 AND part='products' AND single_product)
  OR EXISTS(SELECT 1 FROM import_choices WHERE project_id=$1 AND kind='products'))`, project)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// Readiness is shared by the project snapshot, the lead's final draft and owner approval.
// Only the latest request for each choice counts. A cancelled question needs a replacement.
type Readiness struct {
	Direct, Confirmed, ExtrasPending, Waiting, EnvironmentPending bool
}

func (r Readiness) Ready() bool {
	return !r.Direct || r.Confirmed && !r.ExtrasPending && !r.Waiting && !r.EnvironmentPending
}

func Scope(ctx context.Context, q rowReader, project string) (Readiness, error) {
	var r Readiness
	var raw string
	err := q.QueryRow(ctx, "SELECT import_start_commit IS NOT NULL, import_scope_ready, import_extras FROM projects WHERE id=$1", project).Scan(&r.Direct, &r.Confirmed, &raw)
	r.ExtrasPending = raw == ""
	if err != nil || !r.Direct || r.ExtrasPending {
		return r, err
	}
	// Finish selects the preview paths. Only the environment answer authorizes
	// running the app, even when all of its dependencies are already present.
	extras, err := DecodeExtras(raw)
	if err != nil {
		return r, err
	}
	if len(NowPaths(extras, web.ImportPart_IMPORT_PART_INTERFACE)) > 0 {
		if err := q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM import_options
        WHERE project_id=$1 AND setup_policy IN ('prepare','manual','skip'))`, project).Scan(&r.EnvironmentPending); err != nil {
			return r, err
		}
	}
	d, err := ReadDiscovery(ctx, q, project)
	if err != nil || !d.Settled {
		r.Waiting = true
		return r, err
	}
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_choices c LEFT JOIN requests r ON r.project_id=c.project_id AND r.id=c.request_id
  WHERE c.project_id=$1 AND c.kind IN ('products','environment') AND (r.id IS NULL OR r.open OR r.outcome IS NULL OR r.outcome<>$2))`,
		project, int16(web.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&r.Waiting)
	return r, err
}

// Asked reports an open question of the import lead. Its answer can change the requirements.
func Asked(ctx context.Context, q rowReader, project string) (open bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM requests r JOIN projects p ON p.id=r.project_id
 WHERE p.id=$1 AND r.agent_id=p.lead_agent_id AND r.open AND r.kind='question')`, project).Scan(&open)
	return open, err
}

// NowPaths lists the components whose part the owner imports now.
func NowPaths(e *web.ImportExtras, part web.ImportPart) []string {
	var paths []string
	for _, c := range e.GetCells() {
		if c.Timing == web.ImportExtraChoice_TIMING_NOW && c.Part == part {
			paths = append(paths, c.Component)
		}
	}
	return paths
}

func samePaths(a, b []string) bool {
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// SaveExtras stores the owner's selection in Extras. It is the only write of the selection, because
// the owner permits launches and installations for the interface paths of one selection. Another
// selection of these paths, and a permission from before any selection, needs a new permission.
func SaveExtras(ctx context.Context, tx *store.Tx, project string, extras *web.ImportExtras) error {
	var raw string
	if err := tx.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1 FOR UPDATE", project).Scan(&raw); err != nil {
		return err
	}
	saved, err := DecodeExtras(raw)
	if err != nil {
		return err
	}
	encoded, err := protojson.MarshalOptions{UseEnumNumbers: true}.Marshal(extras)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$2 WHERE id=$1", project, string(encoded)); err != nil {
		return err
	}
	const ui = web.ImportPart_IMPORT_PART_INTERFACE
	now := NowPaths(extras, ui)
	if raw == "" || !samePaths(NowPaths(saved, ui), now) {
		// An open question asks about the former selection.
		var question string
		err := tx.QueryRow(ctx, `UPDATE requests SET open=false,outcome=$2,closed_at=transaction_timestamp() WHERE open AND project_id=$1
 AND id=(SELECT request_id FROM import_choices WHERE project_id=$1 AND kind='environment') RETURNING id`,
			project, int16(web.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN)).Scan(&question)
		if err == nil {
			err = tx.RecordOnce(store.ChangeRef{Topic: "requests", Key: question, Change: store.Saved})
		} else if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		if err != nil {
			return err
		}
		// Another selection ends a permission. A refusal stands until an interface is on Now again,
		// because nothing asks for a permission before that.
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='' WHERE project_id=$1 AND (setup_policy<>'skip' OR $2)", project, len(now) > 0); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM import_choices WHERE project_id=$1 AND kind='environment'
 AND NOT EXISTS(SELECT 1 FROM import_options WHERE project_id=$1 AND setup_policy='skip')`, project); err != nil {
			return err
		}
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}
