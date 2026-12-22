package voice

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type lead struct {
	agent, level, identity, title, state string
	teamNumber                           int
	teamName                             string
}

type excerpt struct {
	number, role, text string
}

// A repository chat uses the repository's internal project. Both the agent
// and the chat must point to that same parent. A standalone chat with special
// tools must never become a Studio lead simply because its scope is global.
const leadColumns = `a.id,
       CASE WHEN a.role='global_chat' THEN 'studio'
            WHEN a.role='team_lead' THEN 'team'
            WHEN p.kind='repository' THEN 'repository' ELSE 'project' END,
       CASE WHEN a.role='global_chat' THEN 'studio'
            WHEN a.role='team_lead' THEN tm.id
            WHEN p.kind='repository' THEN r.id ELSE p.id END,
       CASE WHEN a.role='team_lead' THEN p.name || ' · ' || r.name
            ELSE coalesce(c.title, CASE WHEN p.kind='repository' THEN r.name ELSE p.name END) END,
       a.state, coalesce(tm.number, 0), coalesce(tm.name, '')`

const eligibleLead = `
FROM agents a
JOIN machines m ON m.id=a.machine_id AND m.approval='approved'
JOIN link_connections l ON l.machine_id=m.id
LEFT JOIN projects p ON p.id=a.project_id AND p.machine_id=m.id AND NOT p.archived AND NOT p.deleted
LEFT JOIN repositories r ON r.id=p.repository_id AND NOT r.removed
LEFT JOIN teams tm ON a.role='team_lead' AND tm.id=a.id AND tm.project_id=p.id AND NOT tm.deleted
LEFT JOIN chats c ON c.id=a.chat_id AND c.agent_id=a.id AND c.skills_level='' AND c.pull_review=''
    AND c.architecture_repository_id IS NULL AND c.promoted_project_id IS NULL AND c.promotion_id IS NULL
WHERE NOT a.chat_retired AND NOT a.architecture_chat
  AND a.state IN ('working','idle') AND a.start_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM agent_stop_intents s
    WHERE s.machine_id=m.id AND s.agent_id=a.id AND s.start_id=a.start_id)
  AND ((a.role='global_chat' AND c.scope='global' AND a.project_id='')
    OR (r.id IS NOT NULL AND (
        (a.role='lead' AND p.lead_agent_id=a.id AND a.chat_id IS NULL)
        OR (a.role='team_lead' AND tm.id IS NOT NULL AND a.chat_id IS NULL AND coalesce(p.kind,'work') IN ('work','import'))
        OR (a.role='repository_chat' AND c.scope='repository' AND p.kind='repository' AND c.repository_id=r.id)
        OR (a.role='project_chat' AND c.scope='project' AND coalesce(p.kind,'work') IN ('work','import') AND c.project_id=p.id))))`

func scanLead(row pgx.Row) (lead, error) {
	var l lead
	err := row.Scan(&l.agent, &l.level, &l.identity, &l.title, &l.state, &l.teamNumber, &l.teamName)
	if err == nil && l.level == "team" {
		label := "Team " + strconv.Itoa(l.teamNumber)
		if !strings.EqualFold(label, strings.TrimSpace(l.teamName)) {
			label += " · " + l.teamName
		}
		l.title = label + " · " + l.title
	}
	return l, err
}

func readLead(ctx context.Context, tx *store.ReadTx, agent string) (lead, error) {
	return scanLead(tx.QueryRow(ctx, "SELECT "+leadColumns+eligibleLead+" AND a.id=$1", agent))
}

func lookupLead(ctx context.Context, db *store.Store, agent string) (lead, error) {
	var l lead
	err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		l, err = readLead(ctx, tx, agent)
		return err
	})
	return l, err
}

// Revalidate the speaker in the same snapshot that supplies the evidence.
// Titles and activity may change while the call is in progress.
func checkLead(ctx context.Context, tx *store.ReadTx, source lead) error {
	current, err := readLead(ctx, tx, source.agent)
	if err != nil {
		return err
	}
	if current.level != source.level || current.identity != source.identity {
		return errors.New("voice conversation changed")
	}
	return nil
}

func relatedLeads(ctx context.Context, db *store.Store, source lead) ([]lead, error) {
	var out []lead
	err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLead(ctx, tx, source); err != nil {
			return err
		}
		if source.level == "team" {
			return nil
		}
		// Show the canonical lead if available. When it is offline, retain
		// each open repository chat so the owner can choose the exact thread.
		// Each team has its own lead and must not compete with its project.
		rows, err := tx.Query(ctx, `
WITH targets(agent,level,identity_key,title,state,team_number,team_name,priority) AS (
    SELECT `+leadColumns+`,
           rank() OVER (PARTITION BY p.id,tm.id ORDER BY CASE WHEN a.role='lead' THEN 0 ELSE 1 END)
    `+eligibleLead+`
      AND a.id<>$1 AND a.role IN ('lead','repository_chat','team_lead')
      AND ($2='studio' OR ($2='repository' AND r.id=$3 AND coalesce(p.kind,'work') IN ('work','import'))
           OR ($2='project' AND p.id=$3 AND a.role='team_lead'))
) SELECT agent,level,identity_key,title,state,team_number,team_name FROM targets
WHERE priority=1 ORDER BY team_number,level DESC,identity_key,agent`,
			source.agent, source.level, source.identity)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			l, err := scanLead(rows)
			if err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func messages(ctx context.Context, db *store.Store, source lead, limit int) ([]excerpt, error) {
	const maxChars = 1200
	var out []excerpt
	err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLead(ctx, tx, source); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
        SELECT number,kind,substr(text,1,$2)
        FROM thread_items
        WHERE agent_id=$1 AND terminal_turn_id IS NULL AND request_id IS NULL
          AND (kind='agent' OR (kind='user' AND coalesce(origin,'owner')='owner'
               AND coalesce(delivery,'sent')<>'not_delivered'))
        ORDER BY number DESC LIMIT $3`, source.agent, maxChars+1, max(0, min(limit, 12)))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item excerpt
			var n int64
			if err := rows.Scan(&n, &item.role, &item.text); err != nil {
				return err
			}
			item.number = strconv.FormatInt(n, 10)
			if chars := []rune(item.text); len(chars) > maxChars {
				item.text = string(chars[:maxChars]) + "…"
			}
			if strings.TrimSpace(item.text) != "" {
				out = append(out, item)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

// A voice question may join an existing turn. Only take a marked answer
// after that exact stored message, from that lead and the same turn.
func questionAnswer(ctx context.Context, db *store.Store, l lead, item uint64, question string) (*excerpt, error) {
	if item == 0 || int64(item) < 0 {
		return nil, nil
	}
	var result *excerpt
	err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLead(ctx, tx, l); err != nil {
			return err
		}
		var n int64
		var text string
		err := tx.QueryRow(ctx, `SELECT a.number,substr(a.text,1,1200)
FROM thread_items q JOIN thread_items a ON a.agent_id=q.agent_id AND a.turn=q.turn AND a.number>q.number
WHERE q.agent_id=$1 AND q.number=$2 AND q.kind='user' AND q.text=$3
  AND coalesce(q.origin,'owner')='owner' AND coalesce(q.delivery,'sent')<>'not_delivered'
  AND a.kind='agent' AND a.terminal_turn_id IS NULL AND a.request_id IS NULL
  AND lower(trim(a.text)) LIKE 'voice answer:%'
ORDER BY a.number LIMIT 1`, l.agent, int64(item), question).Scan(&n, &text)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, body, ok := strings.Cut(text, ":"); ok && strings.TrimSpace(body) != "" {
			result = &excerpt{number: strconv.FormatInt(n, 10), role: "agent", text: strings.TrimSpace(body)}
		}
		return nil
	})
	return result, err
}
