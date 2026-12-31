package previews

import (
	"context"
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
		return "The import worktree is unavailable on the repository machine, or it lacks the commit that the import covers."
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
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_RUNNER_UPDATE:
		return "The runner on this machine needs an update to prepare packages for the selected app."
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

// The Import lead sees one unresolved prerequisite at a time, including
// launches made in Define before a sprint existed.
func ImportFailure(ctx context.Context, q querier, project string) (*web.ImportPreviewFailure, error) {
	return importFailure(ctx, q, project, "", "")
}

// SprintFailure limits board moves and review to the launch for this sprint.
func SprintFailure(ctx context.Context, q querier, project, sprint string) (*web.ImportPreviewFailure, error) {
	return importFailure(ctx, q, project, sprint, "")
}

// AssignmentFailure checks writes against the caller's current assignments.
// A launch without a sprint belongs only to the lead who started it.
func AssignmentFailure(ctx context.Context, q querier, project, agent string) (*web.ImportPreviewFailure, error) {
	return importFailure(ctx, q, project, "", agent)
}

func importFailure(ctx context.Context, q querier, project, sprint, agent string) (*web.ImportPreviewFailure, error) {
	var r record
	err := q.QueryRow(ctx, `SELECT v.id,v.port,b.failure_reason,coalesce(b.sprint_id,'')
 FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 JOIN import_options o ON o.project_id=v.project_id
 LEFT JOIN sprints sp ON sp.id=b.sprint_id AND sp.project_id=v.project_id
 WHERE v.project_id=$1 AND o.setup_policy IN ('prepare','manual')
 AND b.builder_assignment IS NULL AND NOT b.superseded AND b.failure_reason<>0
 AND (coalesce(b.sprint_id,'')='' OR sp.phase_id<>'done')
 AND ($2='' OR b.sprint_id=$2)
 AND ($3='' OR (coalesce(b.sprint_id,'')='' AND b.agent_id=$3)
      OR EXISTS (SELECT 1 FROM teams t WHERE t.id=$3 AND t.project_id=v.project_id
                 AND NOT t.deleted AND sp.id=ANY(t.sprint_ids)))
 ORDER BY v.id LIMIT 1`, project, sprint, agent).Scan(&r.id, &r.port, &r.reason, &r.sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.importFailure(), nil
}

// Recheck ownership after the browser call. A successful load on any
// route of this launch clears a page failure.
func RecordImportPage(ctx context.Context, tx *store.Tx, id, agent string, expected Launch, reason web.PreviewFailureReason) (*web.ImportPreviewFailure, error) {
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
	// An inspection outage tells the caller nothing about the application.
	// Report it for this call without setting or clearing a load failure.
	if reason == web.PreviewFailureReason_PREVIEW_FAILURE_REASON_BROWSER {
		r.reason = reason
		return r.importFailure(), nil
	}
	if r.reason == reason {
		return r.importFailure(), nil
	}
	result, err := tx.Exec(ctx, `UPDATE import_preview_launches SET failure_reason=$1
 WHERE preview_id=$2 AND launch_id=$3 AND NOT superseded`, int32(reason), id, expected.ID)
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
// A former team's running preview can still carry an inaccessible page failure.
// A launch without a sprint stays tied to the original lead and checkout.
func supersedeFailed(ctx context.Context, tx *store.Tx, r record) error {
	rows, err := tx.Query(ctx, `UPDATE import_preview_launches SET superseded=true
 WHERE NOT superseded AND preview_id IN (
 SELECT old.preview_id FROM import_preview_launches old
 JOIN previews v ON v.id=old.preview_id
 JOIN import_preview_launches replacement ON replacement.preview_id=$1 AND NOT replacement.superseded AND NOT replacement.owner_started
 WHERE old.builder_assignment IS NULL AND old.preview_id<>$1 AND v.project_id=$2
 AND (v.state IN ('failed','stopped')
      OR (v.state='running' AND old.failure_reason<>0 AND old.agent_id<>replacement.agent_id))
 AND coalesce(old.sprint_id,'')=coalesce(replacement.sprint_id,'')
 AND (coalesce(old.sprint_id,'')<>'' OR (old.agent_id=replacement.agent_id AND old.checkout=replacement.checkout)))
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
