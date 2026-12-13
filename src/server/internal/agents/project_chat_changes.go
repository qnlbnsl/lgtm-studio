package agents

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// recordProjectChatChanges writes a passive note in the lead's thread. Sending
// the paths as a message would start a turn and feed filenames to the model.
// The accepted turn and its note commit together, so a replay adds no duplicate.
func recordProjectChatChanges(ctx context.Context, tx *store.Tx, report *linkv1.TurnEnded) error {
	if len(report.ProjectChatChangedPaths) == 0 && !report.ProjectChatChangesIncomplete {
		return nil
	}
	var leadID string
	var turn int64
	err := tx.QueryRow(ctx, `
SELECT l.id, l.last_turn FROM agents c
JOIN projects p ON p.id = c.project_id AND p.lead_agent_id = c.started_by_agent_id
JOIN agents l ON l.id = p.lead_agent_id AND l.project_id = p.id AND l.machine_id = c.machine_id
WHERE c.id = $1 AND c.role = 'project_chat' AND NOT c.chat_retired AND l.role = 'lead'`,
		report.AgentId).Scan(&leadID, &turn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return appendLeadNoteWithSubject(ctx, tx, leadID, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_PROJECT_CHAT_CHANGES,
		projectChatSubject(report), link.UseFeedRefresh(ctx))
}

func projectChatSubject(report *linkv1.TurnEnded) string {
	const omitted = "…"
	var paths []string
	remaining := maxNoteSubject - len(omitted)
	incomplete := report.ProjectChatChangesIncomplete
	for _, path := range report.ProjectChatChangedPaths {
		if !checkouts.ValidReferencePath(path) {
			incomplete = true
			continue
		}
		quoted := strconv.QuoteToGraphic(path)
		remaining -= len(quoted) + len(", ")
		if remaining < 0 {
			incomplete = true
			break
		}
		paths = append(paths, quoted)
	}
	if incomplete {
		paths = append(paths, omitted)
	}
	return strings.Join(paths, ", ")
}
