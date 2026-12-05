package board

import (
	"context"
)

// TurnStage returns the workflow stage that a turn of the agent begins in. The opening turn of a
// project lead's first start begins in the phase that FirstStartQueued recorded when the start was
// queued (issue 1894). Any other turn begins in the phase of the sprint whose task the agent holds,
// its claimed task first, or else in the phase of the agent's project. It is empty when neither is
// known. The Usage part counts the turn's tokens under it
// (docs/specs/2026-12-01-account-usage-design.md, "How Usage counts work and findings").
func TurnStage(ctx context.Context, q querier, agentID, startID string, turn int64) (string, error) {
	var stage string
	err := q.QueryRow(ctx, `
SELECT coalesce(
    (SELECT o.phase_id FROM opening_stages o WHERE o.start_id = $2 AND o.agent_id = $1 AND o.turn = $3),
    (SELECT s.phase_id FROM tasks t JOIN sprints s ON s.id = t.sprint_id
     WHERE t.holder_agent_id = $1
     ORDER BY t.state = 'claimed' DESC, s.number DESC, t.number DESC LIMIT 1),
    (SELECT ps.phase_id FROM agents a JOIN project_stages ps ON ps.project_id = a.project_id WHERE a.id = $1),
    '')`, agentID, startID, turn).Scan(&stage)
	return stage, err
}
