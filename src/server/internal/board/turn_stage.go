package board

import (
	"context"
)

// TurnStage returns the workflow stage that a turn of the agent begins in: the phase of the sprint
// whose task the agent holds, its claimed task first, or else the phase of the agent's project. It
// is empty when neither is known. The Usage part counts the turn's tokens under it
// (docs/specs/2026-12-01-account-usage-design.md, "How Usage counts work and findings").
func TurnStage(ctx context.Context, q querier, agentID string) (string, error) {
	var stage string
	err := q.QueryRow(ctx, `
SELECT coalesce(
    (SELECT s.phase_id FROM tasks t JOIN sprints s ON s.id = t.sprint_id
     WHERE t.holder_agent_id = $1
     ORDER BY t.state = 'claimed' DESC, s.number DESC, t.number DESC LIMIT 1),
    (SELECT ps.phase_id FROM agents a JOIN project_stages ps ON ps.project_id = a.project_id WHERE a.id = $1),
    '')`, agentID).Scan(&stage)
	return stage, err
}
