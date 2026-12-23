package board

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// KeepRoleTexts makes every new sprint keep the texts of the roles, beside its copy of the
// workflow. Call it once, before the server serves.
func (b *Board) KeepRoleTexts() { b.keepsRoleTexts = true }

func (b *Board) keepRoleTexts(ctx context.Context, tx *store.Tx, sprintID string) error {
	if !b.keepsRoleTexts {
		return nil
	}
	texts, err := roles.ReadTexts(ctx, tx, webv1.AgentRole_AGENT_ROLE_UNSPECIFIED)
	if err != nil {
		return err
	}
	for _, role := range texts {
		text := role.GetShippedText()
		if role.Text != nil {
			text = role.GetText()
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sprint_role_texts (sprint_id, role, text) VALUES ($1, $2, $3)",
			sprintID, int32(role.GetRole()), text); err != nil {
			return err
		}
	}
	return nil
}

// SprintRoleText returns the sprint that a start serves and the text of the start's role that the
// sprint keeps. A task that the start receives or the agent holds decides first, then the sprint of
// the assignment. Any other start of the project serves its oldest unfinished sprint. The text is
// empty when the project has no such sprint, and then the start reads the current text.
func SprintRoleText(ctx context.Context, tx *store.Tx, start roles.SprintStart) (sprintID, text string, err error) {
	err = tx.QueryRow(ctx, `
SELECT s.id, coalesce((SELECT r.text FROM sprint_role_texts r WHERE r.sprint_id = s.id AND r.role = $5), '')
FROM sprints s
WHERE s.project_id = $1 AND s.id = coalesce(
    (SELECT t.sprint_id FROM tasks t WHERE t.id = $2),
    (SELECT t.sprint_id FROM tasks t JOIN sprints h ON h.id = t.sprint_id WHERE t.holder_agent_id = $3
     ORDER BY t.state = 'claimed' DESC, h.number DESC, t.number DESC LIMIT 1),
    (SELECT g.id FROM sprints g WHERE g.id = $4),
    (SELECT o.id FROM sprints o WHERE o.project_id = $1 AND o.lane <> $6 ORDER BY o.number LIMIT 1))`,
		start.ProjectID, start.TaskID, start.AgentID, start.SprintID, int32(start.Role), int32(webv1.SprintLane_SPRINT_LANE_DONE)).Scan(&sprintID, &text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return sprintID, text, err
}

// checkRoleText refuses a task of a sprint whose instructions for the worker's role differ from
// those that the worker started with. A worker that starts without a task reads the oldest open
// sprint, so its text is right for other tasks only when their sprint keeps the same one.
func (b *Board) checkRoleText(ctx context.Context, tx *store.Tx, task taskRow, workerID string) error {
	if !b.keepsRoleTexts {
		return nil
	}
	var differs bool
	err := tx.QueryRow(ctx, `
SELECT i.role_text <> k.text FROM role_instructions i JOIN sprint_role_texts k ON k.role = i.role
WHERE i.agent_id = $1 AND k.sprint_id = $2
    AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = $3 AND p.import_request_id IS NOT NULL)`,
		workerID, task.SprintID, task.ProjectID).Scan(&differs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || !differs {
		return err
	}
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, fmt.Sprintf(
		"Sprint %d keeps other instructions for this role than the worker started with. The lead starts a worker on task %s with start_worker and its task_id.",
		task.SprintNumber, task.label()))
}
