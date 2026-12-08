package app

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// signingKeyTTL is how long a machine may take to answer MakeSigningKey.
const signingKeyTTL = 10 * time.Minute

// signingMachines returns the approved machines that run agents and whose stream the server holds,
// which the server asks for their signing keys after a GitHub sign-in.
func signingMachines(ctx context.Context, tx *store.Tx, state *link.State) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM machines WHERE approval = 'approved' AND runs_agents ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	presence, err := state.Presence(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	online := ids[:0]
	for _, id := range ids {
		if presence[id].Held {
			online = append(online, id)
		}
	}
	return online, nil
}
