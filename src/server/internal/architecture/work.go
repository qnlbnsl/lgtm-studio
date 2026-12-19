package architecture

import (
	"context"
	"strconv"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of what a graph reads of the work of a repository's teams.
const (
	// maxWorkCommits is the most commits of finished tasks that one build reads.
	maxWorkCommits = 2000
	// maxWorkSentence is the most bytes of what the person asked for and of what was done.
	maxWorkSentence = 400
)

// teamWorkOf reads the work of a repository's teams when the server holds the Board part.
func (s *Service) teamWorkOf(ctx context.Context, q querier, repositoryID string) ([]graph.Work, error) {
	if !s.teamWork {
		return nil, nil
	}
	return readWork(ctx, q, repositoryID)
}

// sinceRevision is the commit of the newest graph of a repository that keeps its scan, which the
// next graph compares with. It is empty without one, or when it cannot be read: the recent work
// is an extra, and a scan without its list of commits still draws the map.
func (s *Service) sinceRevision(ctx context.Context, repositoryID string) string {
	var revision string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `
SELECT revision FROM architecture_graphs WHERE repository_id = $1 AND scan IS NOT NULL
ORDER BY seq DESC LIMIT 1`, repositoryID).Scan(&revision)
	})
	if err != nil {
		return ""
	}
	return revision
}

// readWork reads the tasks of the repository's teams with the commits that their finishes
// recorded, for the recent work of a graph. Architecture only reads the tables of the Board part
// and changes nothing in them. A task belongs to the repository through its sprint, so a task of
// another repository never appears. A review task is left out, because its finish names the commit
// of the task that it reviewed.
//
// The newest finishes are read first only to bound the read. Which change a task explains is
// decided by its commits alone, in the graph.
//
// The owner decided on 2026-12-19 that what the person asked for stays empty unless the records
// hold the person's own words, so the sprint goal, which is the lead's words, never stands for it.
// The parity work of 2026-12-19 chose the one record that holds such words today: the brief of a
// task that the person added on the Board. A task that a lead planned has no request, and the page
// shows no line for it. The goal and the whole summary are read only so that a note of a card that
// copies them is refused.
func readWork(ctx context.Context, q querier, repositoryID string) ([]graph.Work, error) {
	rows, err := q.Query(ctx, `
SELECT t.id, s.number, t.number, t.title, substr(s.goal, 1, 1200), substr(t.summary, 1, 1200), e.commit,
    CASE WHEN t.added_by_owner THEN substr(t.brief, 1, 1200) ELSE '' END
FROM task_events e
JOIN tasks t ON t.id = e.task_id
JOIN sprints s ON s.id = t.sprint_id
WHERE s.repository_id = $1 AND e.kind = 5 AND e.commit IS NOT NULL AND t.kind <> 3
ORDER BY e.at DESC, e.task_id, e.number DESC
LIMIT $2`, repositoryID, maxWorkCommits)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var work []graph.Work
	index := map[string]int{}
	for rows.Next() {
		var id, title, goal, summary, commit, brief string
		var sprint, number int64
		if err := rows.Scan(&id, &sprint, &number, &title, &goal, &summary, &commit, &brief); err != nil {
			return nil, err
		}
		at, known := index[id]
		if !known {
			at = len(work)
			index[id] = at
			work = append(work, graph.Work{
				TaskID: id, Label: strconv.FormatInt(sprint, 10) + "." + strconv.FormatInt(number, 10),
				Title: cleanSentence(title, 256), Asked: firstSentence(brief), Done: firstSentence(summary),
				Goal: cleanSentence(goal, 1200), Summary: cleanSentence(summary, 1200),
			})
		}
		work[at].Commits = append(work[at].Commits, commit)
	}
	return work, rows.Err()
}

// firstSentence cuts a text that a person or an agent wrote to its first sentence, cleaned as
// every sentence of the page is.
func firstSentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	for i := 0; i+1 < len(text); i++ {
		if (text[i] == '.' || text[i] == '!' || text[i] == '?') && text[i+1] == ' ' {
			text = text[:i+1]
			break
		}
	}
	return cleanSentence(text, maxWorkSentence)
}
