package teams

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func discoveryRefusal(message string) error {
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: message}
}

// The assignment and worker start commit together. Architecture owns its own job.
func prepareDiscovery(ctx context.Context, tx *store.Tx, lead string, r *linkv1.StartWorkerRequest) (string, error) {
	if r.GetDiscoveryPart() == "" {
		if r.GetRole() == linkv1.WorkerRole_WORKER_ROLE_EXPLORER {
			return "", discoveryRefusal("An explorer needs a discovery_part during import Define.")
		}
		return "", nil
	}
	switch r.DiscoveryPart {
	case "products", "dependencies", "interface", "tests":
	default:
		return "", discoveryRefusal("Choose products, dependencies, interface or tests for import discovery.")
	}
	if r.GetRole() != linkv1.WorkerRole_WORKER_ROLE_EXPLORER || !r.GetInLeadCheckout() || !r.ReadOnlyBoundary ||
		webv1.PermissionLevel(r.GetPermissionLevel()) != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
		r.SprintId != nil || r.TaskId != nil || r.Branch != nil {
		return "", discoveryRefusal("Start a read-only explorer in the import lead's checkout without a task, sprint or branch.")
	}
	var project, state string
	err := tx.QueryRow(ctx, `SELECT d.project_id,d.state FROM import_discovery d JOIN projects p ON p.id=d.project_id
 JOIN project_stages s ON s.project_id=p.id
 WHERE p.lead_agent_id=$1 AND d.part=$2 AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived FOR UPDATE`, lead, r.DiscoveryPart).Scan(&project, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", discoveryRefusal("Use discovery_part only during Define on a new import project.")
	}
	if err != nil {
		return "", err
	}
	if state == "working" {
		return "", discoveryRefusal("This assignment is already running. Wait for its report.")
	}
	high := r.GetComplexity() == linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH
	if state == "reported" && !high {
		return "", discoveryRefusal("Reuse the existing report. Escalate only a specific unresolved question to high complexity.")
	}
	if high && state == "pending" || !high && r.GetComplexity() != linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM {
		return "", discoveryRefusal("Start discovery at medium complexity. Reserve high complexity for an unresolved assignment.")
	}
	return project, nil
}

func bindDiscovery(ctx context.Context, tx *store.Tx, project, part, worker string) error {
	_, err := tx.Exec(ctx, `UPDATE import_discovery SET state='working',worker_id=$3 WHERE project_id=$1 AND part=$2`, project, part, worker)
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// A worker can be stopped after reporting. Keep the report and ignore late
// events from an earlier worker after the assignment has been transferred.
func discoveryChanged(ctx context.Context, tx *store.Tx, change agents.WorkerChange, answer string) error {
	state := "interrupted"
	switch change.Kind {
	case agents.WorkerTurnEnded:
		if change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED && strings.TrimSpace(answer) != "" {
			state = "reported"
		}
	case agents.WorkerEnded:
	default:
		return nil
	}
	var project string
	err := tx.QueryRow(ctx, `UPDATE import_discovery SET state=$2 WHERE worker_id=$1 AND worker_id<>'' AND (state='working' OR (state='interrupted' AND $2='reported')) RETURNING project_id`, change.WorkerID, state).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// Serialize the lead's determination with importForm on the same project and stage.
// A later read-up without the flag cannot erase a settled decision.
func recordSingleProduct(ctx context.Context, tx *store.Tx, agent, machine string) error {
	var project string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages ps ON ps.project_id=p.id
        WHERE p.lead_agent_id=$1 AND p.machine_id=$2 AND p.kind='import' AND p.import_start_commit IS NOT NULL
        AND p.import_request_id IS NOT NULL AND NOT p.deleted AND NOT p.archived AND ps.phase_id='define'
        FOR UPDATE`, agent, machine).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return discoveryRefusal("Only the direct import lead can record a single product during Define.")
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE import_discovery SET single_product=true WHERE project_id=$1 AND part='products'
        AND NOT EXISTS (SELECT 1 FROM import_choices c LEFT JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
            WHERE c.project_id=$1 AND c.kind='products' AND (r.id IS NULL OR r.open OR r.outcome=$2))`, project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return discoveryRefusal("A single product requires the Products assignment without an open or answered Products question.")
	}
	// The single product replaces the cancelled choice for readiness and the project watch.
	// The closed request itself remains in Questions.
	if _, err := tx.Exec(ctx, "DELETE FROM import_choices WHERE project_id=$1 AND kind='products'", project); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}
