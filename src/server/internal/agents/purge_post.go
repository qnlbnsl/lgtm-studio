package agents

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func init() {
	board.RegisterPostWakePurger(purgePostWakes)
}

type wakeItem struct {
	AgentID string
	Number  int64
	Text    string
}

type wakeCommand struct {
	ID      string
	Payload []byte
}

// purgePostWakes replaces the copies of a post made to wake agents. The caller holds the machine
// lock, which also covers wake delivery, transfers out of the waiting queues, and agent restart.
func purgePostWakes(ctx context.Context, tx *store.Tx, machineID, postID, original, replacement string) error {
	prefix, body, reply := board.PostWakeTextParts(postID, original)
	legacy := strings.Replace(reply, "kind answer and ", "", 1)

	// An automatic resume can resend a wake without its post identifier. The generated wake
	// still names the post and carries its full body at the end, before the optional reply line.
	rows, err := tx.Query(ctx, `
SELECT i.agent_id, i.number, i.text
FROM thread_items i JOIN agents a ON a.id = i.agent_id
WHERE a.machine_id = $1 AND i.kind = 'user' AND (
    i.post_id = $2 OR (i.post_id IS NULL AND starts_with(i.text, $3)
      AND (right(i.text, length($4)) = $4 OR right(i.text, length($4 || $5)) = $4 || $5 OR right(i.text,length($4||$6))=$4||$6))
)
ORDER BY i.agent_id, i.number`, machineID, postID, prefix, body, reply, legacy)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wakeItem])
	if err != nil {
		return err
	}
	wakeTexts := make(map[string]map[string]bool)
	for _, item := range items {
		if wakeTexts[item.AgentID] == nil {
			wakeTexts[item.AgentID] = make(map[string]bool)
		}
		wakeTexts[item.AgentID][item.Text] = true
		var revision int64
		err := tx.QueryRow(ctx, `
UPDATE agents SET thread_revision = thread_revision + 1
WHERE id = $1 RETURNING thread_revision`, item.AgentID).Scan(&revision)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE thread_items SET text = $3, revision = $4 WHERE agent_id = $1 AND number = $2`,
			item.AgentID, item.Number, replacement, revision); err != nil {
			return err
		}
		if err := recordThreadItemChange(ctx, tx, item.AgentID, item.Number, revision); err != nil {
			return err
		}
	}
	// Waiting messages point at the thread items above. Waiting notices carry their own text.
	if _, err := tx.Exec(ctx, `
UPDATE agent_waiting_notices SET text = $6
WHERE machine_id = $1 AND (
    post_id = $2 OR (post_id IS NULL AND starts_with(text, $3)
      AND (right(text, length($4)) = $4 OR right(text, length($4 || $5)) = $4 || $5 OR right(text,length($4||$7))=$4||$7))
)`, machineID, postID, prefix, body, reply, replacement, legacy); err != nil {
		return err
	}

	return purgeWakeCommands(ctx, tx, machineID, prefix, wakeTexts, replacement)
}

func purgeWakeCommands(ctx context.Context, tx *store.Tx, machineID, prefix string, wakeTexts map[string]map[string]bool, replacement string) error {
	if len(wakeTexts) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT id, payload FROM link_commands
WHERE machine_id = $1 AND outcome IS NULL AND action IN ('prompt', 'steer', 'start_agent')
  AND position(convert_to($2, 'UTF8') in payload) > 0`, machineID, prefix)
	if err != nil {
		return err
	}
	commands, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wakeCommand])
	if err != nil {
		return err
	}
	for _, saved := range commands {
		var command linkv1.Command
		if err := proto.Unmarshal(saved.Payload, &command); err != nil {
			return err
		}
		if !replaceWakeCommandText(&command, wakeTexts, replacement) {
			continue
		}
		payload, err := proto.Marshal(&command)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE link_commands SET payload = $2 WHERE id = $1", saved.ID, payload); err != nil {
			return err
		}
	}
	return nil
}

func replaceWakeCommandText(command *linkv1.Command, wakeTexts map[string]map[string]bool, replacement string) bool {
	switch {
	case command.GetPrompt() != nil:
		prompt := command.GetPrompt()
		if wakeTexts[prompt.GetAgentId()][prompt.GetText()] {
			prompt.Text = replacement
			return true
		}
	case command.GetSteer() != nil:
		steer := command.GetSteer()
		if wakeTexts[steer.GetAgentId()][steer.GetText()] {
			steer.Text = replacement
			return true
		}
	case command.GetStartAgent() != nil:
		start := command.GetStartAgent()
		goal := start.GetGoal()
		for text := range wakeTexts[start.GetAgentId()] {
			goal = strings.ReplaceAll(goal, "\n\n"+text, "\n\n"+replacement)
		}
		if goal != start.GetGoal() {
			start.Goal = goal
			return true
		}
	}
	return false
}
