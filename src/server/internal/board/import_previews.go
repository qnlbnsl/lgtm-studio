package board

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ErrNoPreviewDecision says that no refusal of previews stands against the owner's selection.
var ErrNoPreviewDecision = store.NewDomainError("No interface choice of this import waits for a decision.")

func nowInterface(extras *web.ImportExtras) []*web.ImportExtraChoice {
	return slices.DeleteFunc(slices.Clone(extras.GetCells()), func(c *web.ImportExtraChoice) bool {
		return c.Part != web.ImportPart_IMPORT_PART_INTERFACE || c.Timing != web.ImportExtraChoice_TIMING_NOW
	})
}

func previewsRefused(ctx context.Context, q querier, project string) (refused bool, err error) {
	err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_options WHERE project_id=$1 AND setup_policy='skip')", project).Scan(&refused)
	return refused, err
}

// PreviewDecisionOpen reports whether the owner refused previews and still has interface cells on Now, which only
// the owner can settle.
func PreviewDecisionOpen(ctx context.Context, q querier, project string) (bool, error) {
	refused, err := previewsRefused(ctx, q, project)
	if err != nil || !refused {
		return false, err
	}
	var raw string
	if err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1", project).Scan(&raw); err != nil {
		return false, err
	}
	extras, err := importscope.DecodeExtras(raw)
	return len(nowInterface(extras)) > 0, err
}

// ReconsiderPreviews saves the owner's decision after a refusal of previews: the interface cells
// move to later, or the owner selects again. Moving them to later is no permission, so the refusal
// stands. Cells on Now need a new permission. The caller has checked that only interface timings differ.
// It returns whether the Import lead works on the import and has to hear about the decision.
func ReconsiderPreviews(ctx context.Context, tx *store.Tx, id string, choice *web.ImportExtras) (bool, error) {
	var raw, phase string
	var status int32
	var data []byte
	var agreed, ending bool
	err := tx.QueryRow(ctx, `SELECT p.import_extras,p.import_status,p.import_session,s.phase_id,s.end_result_agreed,p.import_end_requested
 FROM projects p JOIN project_stages s ON s.project_id=p.id WHERE p.id=$1 AND p.kind='import' FOR UPDATE`, id).Scan(&raw, &status, &data, &phase, &agreed, &ending)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNoPreviewDecision
	}
	if err != nil {
		return false, err
	}
	saved, err := importscope.DecodeExtras(raw)
	if err != nil {
		return false, err
	}
	refused, err := previewsRefused(ctx, tx, id)
	if err != nil {
		return false, err
	}
	now := nowInterface(choice)
	// The delivery in flight holds the former selection, and an ending import reports it.
	if !refused || ending || len(nowInterface(saved)) == 0 && len(now) == 0 || phase == "publishing" || web.ImportStatus(status) == web.ImportStatus_IMPORT_STATUS_COMPLETE {
		return false, ErrNoPreviewDecision
	}
	if err = importscope.SaveExtras(ctx, tx, id, choice); err != nil {
		return false, err
	}
	// Another final draft follows the decision. Cells on Now end the refusal, also when the owner
	// selects the same cells again, which SaveExtras reads as the same selection.
	if _, err = tx.Exec(ctx, "UPDATE projects SET import_scope_ready=false WHERE id=$1", id); err != nil {
		return false, err
	}
	if len(now) > 0 {
		if _, err = tx.Exec(ctx, "UPDATE import_options SET setup_policy='' WHERE project_id=$1", id); err != nil {
			return false, err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM import_choices WHERE project_id=$1 AND kind='environment'", id); err != nil {
			return false, err
		}
	}

	session := new(link.ImportSession)
	if err = proto.Unmarshal(data, session); err != nil {
		return false, err
	}
	if session.Archived {
		// The lead ended. Its next start takes up exactly what the new selection leaves open.
		left := session.GetRemaining()
		if left == nil {
			left = new(link.ImportRemainder)
			session.Remaining = left
		}
		left.Cells = append(slices.DeleteFunc(left.Cells, func(c *web.ImportExtraChoice) bool { return c.Part == web.ImportPart_IMPORT_PART_INTERFACE }), now...)
		next := web.ImportStatus(status)
		if next == web.ImportStatus_IMPORT_STATUS_PARTIAL && !left.Architecture && !left.Delivery && len(left.Cells) == 0 {
			next = web.ImportStatus_IMPORT_STATUS_COMPLETE
		}
		return false, saveSession(ctx, tx, id, next, session)
	}
	if len(now) > 0 && agreed && (phase == "delivery" || phase == "handover") {
		if err = returnToImport(ctx, tx, id); err != nil {
			return false, err
		}
	}
	return true, nil
}

// returnToImport moves an approved import from its last stages back to the work on its parts.
// The next delivery starts where the last one ended and writes a setup of its own.
func returnToImport(ctx context.Context, tx *store.Tx, id string) error {
	tag, err := tx.Exec(ctx, `UPDATE project_stages SET phase_id='import',phase_entered_at=transaction_timestamp(),delivery_problem=''
 WHERE project_id=$1 AND phase_id IN ('delivery','handover') AND end_result_agreed`, id)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	// The runner accepts only a base that the import branch contains. GitHub made the merge commit,
	// so the machine fetches it, and the lead integrates it before the next verification.
	var merged string
	err = tx.QueryRow(ctx, `SELECT m.github_merge_commit FROM project_merges m JOIN import_github_delivery d ON d.project_id=m.project_id
 WHERE m.project_id=$1 AND m.state='merged' AND d.verified_commit<>'' AND m.published_head=d.verified_commit AND m.github_merge_commit<>''`, id).Scan(&merged)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if merged != "" {
		if _, err = tx.Exec(ctx, "UPDATE project_merges SET delivery_phase='fetch',delivery_error='',delivery_next=transaction_timestamp() WHERE project_id=$1", id); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, "UPDATE import_local_delivery SET base_commit=coalesce(nullif(delivered_commit,''),base_commit),delivered_commit='' WHERE project_id=$1", id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE import_github_delivery SET base_commit=coalesce(nullif($2,''),base_commit),
 previous_basic=coalesce(nullif(verified_commit,''),previous_basic),verified_commit='' WHERE project_id=$1`, id, merged); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE import_options SET refresh_base=coalesce(nullif($2,''),refresh_base),
 previous_source=coalesce(nullif(verified_source,''),previous_source) WHERE project_id=$1`, id, merged); err != nil {
		return err
	}
	return recordStage(tx, id)
}
