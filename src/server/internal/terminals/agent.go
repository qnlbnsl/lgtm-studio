package terminals

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// sentenceAgentInputClosed refuses a page's input once the owner stopped the agent. Nobody holds an
// agent's terminal, so the sentence names no holder.
const sentenceAgentInputClosed = "The agent's terminal no longer takes keys."

var errBelongsToAgent = store.NewDomainError("The terminal belongs to an agent.")

// AdmitAgent records a native terminal only after the server's current start proved readiness.
// Nobody holds an agent's terminal: it takes the input of a page from its admission, under the
// writer fence of its start (rule 1 of the interactive parity design).
func AdmitAgent(ctx context.Context, tx *store.Tx, id, agentID, machineID string, fence int64) error {
	tag, err := tx.Exec(ctx, `
INSERT INTO terminals (id, name, place_kind, place_id, checkout_kind, checkout_id, machine_id,
    folder_label, state, opened_at, agent_id, owner_revision)
SELECT $1, left(a.name, 16), 'project', a.project_id, 'agent', a.id, a.machine_id,
    a.name, 'open', clock_timestamp(), a.id, $4
FROM agents a JOIN projects p ON a.project_id = p.id AND NOT p.deleted
WHERE a.id = $2 AND a.machine_id = $3 AND a.terminal_id = $1
ON CONFLICT (id) DO NOTHING`, id, agentID, machineID, fence)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Key: id, Change: store.Saved})
}

// RevokeAgentInput refuses the input of every page from now, when the owner stops the agent.
func RevokeAgentInput(ctx context.Context, tx *store.Tx, id, agentID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE terminals SET owner_revision = -abs(owner_revision)
WHERE id = $1 AND agent_id = $2 AND state = 'open' AND owner_revision > 0`, id, agentID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Key: id, Change: store.Saved})
}

// EndAgent removes input eligibility and ends the terminal after its keeper exits.
func EndAgent(ctx context.Context, tx *store.Tx, id, agentID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE terminals SET owner_revision = -abs(owner_revision), state = 'ended', ended_at = now()
WHERE id = $1 AND agent_id = $2 AND state <> 'ended'`, id, agentID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Key: id, Change: store.Saved})
}

// applyOwnerRevision takes the input from the page that held it when the terminal's revision moved,
// even when two changes of the revision arrived between reads.
func (t *live) applyOwnerRevision(revision int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	current, received := t.ownerRevision, revision
	if current < 0 {
		current = -current
	}
	if received < 0 {
		received = -received
	}
	if received > current || revision < t.ownerRevision && received == current {
		t.ownerRevision = revision
		t.holder = ""
		t.changed()
	}
}

// withAgentInput holds the terminal's row across the machine operation. A stop of the agent and
// the end of its keeper revoke the input (RevokeAgentInput, EndAgent). Each waits for an operation
// that is under way, and no later operation passes it.
func (t *live) withAgentInput(ctx context.Context, run func(context.Context) error) error {
	if t.agentID == nil {
		return run(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, t.s.limits.InputOrder)
	defer cancel()
	var refusal error
	err := t.s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var revision int64
		err := tx.QueryRow(ctx, `
SELECT owner_revision FROM terminals WHERE id = $1 AND agent_id = $2 AND state = 'open' FOR SHARE`,
			t.id, *t.agentID).Scan(&revision)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		t.applyOwnerRevision(revision)
		if revision <= 0 {
			refusal = refuse(connect.CodeFailedPrecondition, sentenceAgentInputClosed)
			return nil
		}
		refusal = run(ctx)
		return nil
	})
	if err != nil {
		return publicError(err)
	}
	return refusal
}

func (s *Service) followAgentTerminals(ctx context.Context) {
	if s.follower == nil {
		return
	}
	source := watch.Source[record]{
		Topic:     topic,
		Authorize: func(context.Context, *store.ReadTx) error { return nil },
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]record, error) {
			rows, err := tx.Query(ctx, "SELECT "+recordColumns+" FROM terminals WHERE agent_id IS NOT NULL")
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, func(row pgx.CollectableRow) (record, error) { return scanRecord(row) })
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (record, bool, error) {
			r, err := readRecord(ctx, tx, key)
			if errors.Is(err, pgx.ErrNoRows) {
				return record{}, false, nil
			}
			return r, err == nil, err
		},
	}
	update := func(r record) {
		if t := s.lookup(r.id); t != nil && t.agentID != nil {
			t.applyOwnerRevision(r.ownerRevision)
		}
	}
	for ctx.Err() == nil {
		_ = watch.Serve(ctx, s.store, s.follower, source, func(_ context.Context, change watch.Message[record]) error {
			if change.Snapshot != nil {
				for _, r := range change.Snapshot.Records {
					update(r)
				}
			} else if change.Saved != nil {
				update(*change.Saved)
			} else if t := s.lookup(change.RemovedKey); t != nil && t.agentID != nil {
				t.mu.Lock()
				if t.ownerRevision > 0 {
					t.ownerRevision = -t.ownerRevision
				}
				t.holder = ""
				t.changed()
				t.mu.Unlock()
			}
			return nil
		})
		select {
		case <-ctx.Done():
		case <-time.After(retryWait):
		}
	}
}

func (t *live) agentTerminalEnded(ctx context.Context) bool {
	var ended bool
	err := t.s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT NOT EXISTS (SELECT FROM terminals WHERE id = $1 AND state = 'open')", t.id).Scan(&ended)
	})
	return err == nil && ended
}
