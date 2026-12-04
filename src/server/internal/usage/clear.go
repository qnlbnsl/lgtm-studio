package usage

import (
	"context"
	"errors"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errClearTarget   = store.NewDomainError("The account or its usage restriction has changed.")
	errNoRestriction = store.NewDomainError("The account has no current usage restriction.")
)

// ClearAccountUsageRestriction removes the observed restriction from local selection. A replay
// returns the original receipt even if a later provider refusal has restricted the account again.
func (s *Service) ClearAccountUsageRestriction(ctx context.Context, req *connect.Request[webv1.ClearAccountUsageRestrictionRequest]) (*connect.Response[webv1.ClearAccountUsageRestrictionResponse], error) {
	rowID, accountID := req.Msg.GetAccountRowId(), req.Msg.GetAccountId()
	revision, parseErr := strconv.ParseInt(req.Msg.GetObservationRevision(), 10, 64)
	if rowID == "" || len(rowID) > 128 || len(accountID) != 64 || parseErr != nil || revision <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequest)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequest)
	}
	receipt := store.Request{
		Key: keys[0], Caller: "owner", Procedure: lgtmv1connect.UsageServiceClearAccountUsageRestrictionProcedure,
		ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: fingerprint},
	}
	result, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := clearRestriction(ctx, tx, rowID, accountID, revision); err != nil {
			return nil, err
		}
		return proto.Marshal(&webv1.ClearAccountUsageRestrictionResponse{Cleared: true})
	})
	if errors.Is(err, errClearTarget) || errors.Is(err, errNoRestriction) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		return nil, findingWriteError(err)
	}
	reply := &webv1.ClearAccountUsageRestrictionResponse{}
	if err := proto.Unmarshal(result, reply); err != nil {
		return nil, usageReadError(err)
	}
	return connect.NewResponse(reply), nil
}

func clearRestriction(ctx context.Context, tx *store.Tx, rowID, accountID string, revision int64) error {
	// A removed sign-in can leave its historical usage row behind. Lock the sign-in before
	// the account, in the same order as sign-in writes that update account rows.
	if signInID, ok := signInOfSlot(rowID); ok {
		var present string
		err := tx.QueryRow(ctx, "SELECT id FROM sign_ins WHERE id = $1 FOR KEY SHARE", signInID).Scan(&present)
		if errors.Is(err, pgx.ErrNoRows) {
			return errClearTarget
		}
		if err != nil {
			return err
		}
	}
	var current int64
	err := tx.QueryRow(ctx, `SELECT observation_revision FROM usage_accounts
WHERE id = $1 AND account_id = $2 AND signed_in FOR NO KEY UPDATE`, rowID, accountID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return errClearTarget
	}
	if err != nil {
		return err
	}
	if current != revision {
		return errClearTarget
	}
	accounts, err := readAccounts(ctx, tx, "WHERE a.id = $1", rowID)
	if err != nil {
		return err
	}
	account, now := accounts[0], time.Now()
	if !account.Blocks(now, "") {
		return errNoRestriction
	}
	if _, err := tx.Exec(ctx, `
UPDATE usage_accounts SET denied = false,
    ordinary_restriction_cleared = ordinary_usage_allowed IS FALSE WHERE id = $1`, rowID); err != nil {
		return err
	}
	for _, limit := range account.Limits {
		if !limit.blocks(now) {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE usage_limits SET restriction_cleared = true
WHERE account_row = $1 AND key = $2 AND model_id = $3`, rowID, limit.Key, limit.ModelID); err != nil {
			return err
		}
	}
	return recordAccount(ctx, tx, rowID, store.Saved)
}
