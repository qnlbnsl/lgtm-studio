package link

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func loadFailedRequests(ctx context.Context, q machines.Querier, ids []string, presence map[string]machines.Presence) error {
	rows, err := q.Query(ctx, `
SELECT machine_id, id, action, finished_at
FROM link_commands
CROSS JOIN (SELECT clock_timestamp() AS now) AS sampled
WHERE machine_id = ANY($1) AND failed_request_until > sampled.now
ORDER BY machine_id, finished_at DESC, seq DESC`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var machineID, id, action string
		var finishedAt time.Time
		if err := rows.Scan(&machineID, &id, &action, &finishedAt); err != nil {
			return err
		}
		var kind lgtmv1.FailedClientRequestKind
		switch action {
		case "scan_harnesses":
			kind = lgtmv1.FailedClientRequestKind_FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES
		case "restart":
			kind = lgtmv1.FailedClientRequestKind_FAILED_CLIENT_REQUEST_KIND_RESTART
		default:
			continue
		}
		p := presence[machineID]
		p.FailedRequests = append(p.FailedRequests, &lgtmv1.FailedClientRequest{
			Id: id, Kind: kind, FailedAt: timestamppb.New(finishedAt),
		})
		presence[machineID] = p
	}
	return rows.Err()
}

func (s *State) runFailedRequestExpiry(ctx context.Context, report func()) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.expireFailedRequests(ctx); err != nil && ctx.Err() == nil {
			report()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

const failedRequestPage = `
SELECT failed_request_until, machine_id, seq
FROM link_commands
WHERE failed_request_until <= $1
  AND (failed_request_until, machine_id, seq) > ($2, $3, $4)
ORDER BY failed_request_until, machine_id, seq LIMIT $5`

func (s *State) expireFailedRequests(ctx context.Context) error {
	var cutoff time.Time
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&cutoff)
	}); err != nil {
		return err
	}
	after := commandSweepKey{dueAt: pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}}
	retry := make(map[string]bool)
	var firstErr error
	for ctx.Err() == nil {
		var page []commandSweepKey
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			rows, err := tx.Query(ctx, failedRequestPage, cutoff, after.dueAt, after.machineID, after.seq, commandSweepPageSize)
			if err != nil {
				return err
			}
			page, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (commandSweepKey, error) {
				var key commandSweepKey
				err := row.Scan(&key.dueAt, &key.machineID, &key.seq)
				return key, err
			})
			return err
		})
		if err != nil {
			return cmp.Or(firstErr, err)
		}
		groups := make(map[string][]int64)
		var machinesInOrder []string
		for _, ref := range page {
			if retry[ref.machineID] {
				continue
			}
			if groups[ref.machineID] == nil {
				machinesInOrder = append(machinesInOrder, ref.machineID)
			}
			groups[ref.machineID] = append(groups[ref.machineID], ref.seq)
		}
		for _, machineID := range machinesInOrder {
			if err := ctx.Err(); err != nil {
				return cmp.Or(firstErr, err)
			}
			if err := s.expireFailedRequestBatch(ctx, machineID, groups[machineID], cutoff); err != nil {
				retry[machineID] = true
				var dbErr *store.Error
				if !errors.As(err, &dbErr) || dbErr.SQLState != "55P03" {
					firstErr = cmp.Or(firstErr, err)
				}
			}
		}
		if len(page) < commandSweepPageSize {
			break
		}
		after = page[len(page)-1]
	}
	return cmp.Or(firstErr, ctx.Err())
}

func (s *State) expireFailedRequestBatch(ctx context.Context, machineID string, sequences []int64, cutoff time.Time) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := s.registry.TryLock(ctx, tx, machineID); err == machines.ErrNoMachine {
			return nil
		} else if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
UPDATE link_commands SET failed_request_until = NULL
WHERE machine_id = $1 AND seq = ANY($2) AND failed_request_until <= $3`, machineID, sequences, cutoff)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return s.registry.Touch(ctx, tx, machineID)
	})
}
