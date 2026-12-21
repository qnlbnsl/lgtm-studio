package previews

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// No command, output, checkout path, URL or browser text enters these sentences.
func failureSentence(reason web.PreviewFailureReason, port int) string {
	switch reason {
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT:
		return "The import worktree is unavailable on the repository machine."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES:
		return "Studio could not prepare the preview dependencies."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_TOOLS:
		return "The repository machine lacks the development tools selected for this preview."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SANDBOX:
		return "The repository machine could not start the isolated preview environment."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE:
		return fmt.Sprintf("Another process is using preview port %d.", port)
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED:
		return "The preview command ended unexpectedly."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_TIMEOUT:
		return fmt.Sprintf("The preview did not serve a web page on port %d within two minutes.", port)
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED:
		return "The repository machine is disconnected."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_UNAVAILABLE:
		return "Managed previews are unavailable on this server."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED:
		return "The sample-data preview stopped."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DOCUMENT:
		return "The browser could not load the preview page."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT:
		return "The browser could not load a script required by the preview."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STYLESHEET:
		return "The browser could not load a stylesheet required by the preview."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_RUNTIME:
		return "The preview encountered an error while running in the browser."
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_BROWSER:
		return "Studio could not inspect the preview in its isolated browser."
	default:
		return "The repository machine could not start the preview command."
	}
}

func (r record) importFailure() *web.ImportPreviewFailure {
	if r.reason == 0 {
		return nil
	}
	return &web.ImportPreviewFailure{PreviewId: r.id, SprintId: r.sprint, Reason: r.reason, Sentence: failureSentence(r.reason, r.port)}
}

// ImportFailure returns one unresolved prerequisite at a time. A failed owner-defined
// preview must never pause an import. A skipped interface has no runtime prerequisite.
func ImportFailure(ctx context.Context, q querier, project string) (*web.ImportPreviewFailure, error) {
	var r record
	err := q.QueryRow(ctx, `SELECT v.id,v.port,b.failure_reason,coalesce(b.sprint_id,'')
 FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 JOIN import_options o ON o.project_id=v.project_id
 WHERE v.project_id=$1 AND o.setup_policy IN ('prepare','manual')
 AND NOT b.superseded AND b.failure_reason<>0 ORDER BY v.id LIMIT 1`, project).Scan(&r.id, &r.port, &r.reason, &r.sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.importFailure(), nil
}

// RecordImportPage rechecks ownership after the browser call. Only a successful
// check of the same route can clear a load failure. Keep the first failure until
// recovery so another route cannot silently replace or dismiss it.
func RecordImportPage(ctx context.Context, tx *store.Tx, id, agent string, expected Launch, route string, reason web.PreviewFailureReason) (*web.ImportPreviewFailure, error) {
	r, err := readRecord(ctx, tx, id, true)
	if err != nil {
		return nil, err
	}
	current, err := ImportLaunch(ctx, tx, id, agent)
	if err != nil {
		return nil, err
	}
	if current != expected {
		return nil, pgx.ErrNoRows
	}
	if r.reason == 0 && reason == 0 {
		return nil, nil
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(route)))
	result, err := tx.Exec(ctx, `UPDATE import_preview_launches SET failure_reason=$1,failed_route=CASE WHEN $1=0 THEN '' ELSE $2 END
 WHERE preview_id=$3 AND launch_id=$4 AND NOT superseded AND (failed_route='' OR failed_route=$2)`, int32(reason), hash, id, expected.ID)
	if err != nil {
		return nil, err
	}
	if result.RowsAffected() == 0 {
		return r.importFailure(), nil
	}
	r.reason = reason
	return r.importFailure(), saved(tx, r)
}

// A corrected command or port needs a new name. Retire a failed launch only
// when its replacement answers, and only within the same assignment.
func supersedeFailed(ctx context.Context, tx *store.Tx, r record) error {
	rows, err := tx.Query(ctx, `UPDATE import_preview_launches SET superseded=true
 WHERE NOT superseded AND preview_id IN (
 SELECT old.preview_id FROM import_preview_launches old
 JOIN previews v ON v.id=old.preview_id
 JOIN import_preview_launches replacement ON replacement.preview_id=$1
 WHERE old.preview_id<>$1 AND v.project_id=$2 AND v.state IN ('failed','stopped')
 AND old.agent_id=replacement.agent_id AND old.checkout=replacement.checkout
 AND coalesce(old.sprint_id,'')=coalesce(replacement.sprint_id,''))
 RETURNING preview_id`, r.id, r.place.projectID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if err := saved(tx, record{id: id, place: r.place}); err != nil {
			return err
		}
	}
	return rows.Err()
}
