package signins

import (
	"context"
	"regexp"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var renewalNonce = regexp.MustCompile("^[0-9a-f]{32}$")

// The caller holds the sign-in row lock. Never hold a transaction across
// harness startup. A retried fetch can recover its own lease after reconnect.
func deliverClaude(ctx context.Context, tx *store.Tx, r record, machine, nonce string, material []byte) (*linkv1.GetSignInResponse, error) {
	doc, ok := registryhome.Decode(material)
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	}
	if r.renewAfter == nil {
		if err := scheduleClaudeRenewal(ctx, tx, r.id, material); err != nil {
			return nil, err
		}
	}
	result := &linkv1.GetSignInResponse{Revision: uint64(r.documentRevision), LoginRevision: uint64(r.revision)}
	file := doc.Files[registryhome.ClaudeProfile]
	session, parsed := registryhome.ReadClaudeSession(file)
	if parsed && session.HasAccess() && session.RefreshToken != "" {
		now := time.Now()
		if nonce != "" && session.ExpiresAt > 0 && session.ExpiresAt <= now.Add(2*time.Minute).UnixMilli() {
			if !renewalNonce.MatchString(nonce) {
				return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
			}
			var owner, key string
			var base, until int64
			err := tx.QueryRow(ctx, "SELECT machine_id,renewal_id,base_revision,expires_ms FROM sign_in_renewals WHERE sign_in_id=$1", r.id).Scan(&owner, &key, &base, &until)
			if err != nil && !isNoRows(err) {
				return nil, err
			}
			if err == nil && base == r.documentRevision && until > now.UnixMilli() {
				if owner != machine || key != nonce {
					result.RenewalPending = true
					return result, nil
				}
			} else {
				if _, err = tx.Exec(ctx, `INSERT INTO sign_in_renewals(sign_in_id,machine_id,renewal_id,base_revision,expires_ms) VALUES($1,$2,$3,$4,$5)
          ON CONFLICT(sign_in_id) DO UPDATE SET machine_id=excluded.machine_id,renewal_id=excluded.renewal_id,
          base_revision=excluded.base_revision,expires_ms=excluded.expires_ms`, r.id, machine, nonce, r.documentRevision, now.Add(90*time.Second).UnixMilli()); err != nil {
					return nil, err
				}
			}
			result.RenewalId = nonce
		}
	}
	body, valid := doc.ClaudeDelivery(result.RenewalId != "")
	if !valid {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	}
	result.Material = &linkv1.GetSignInResponse_SessionDocument{SessionDocument: body}
	return result, nil
}

// Reject late writes even if a replacement worker has not yet claimed the lease.
func finishClaudeRenewal(ctx context.Context, tx *store.Tx, r record, machine string, req *linkv1.PutSignInRequest) error {
	doc, _ := registryhome.Decode(req.GetSessionDocument())
	session, _ := registryhome.ReadClaudeSession(doc.Files[registryhome.ClaudeProfile])
	now := time.Now()
	if req.RenewalId == "" || session.RefreshToken == "" || session.ExpiresAt <= now.Add(2*time.Minute).UnixMilli() {
		return connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM sign_in_renewals WHERE sign_in_id=$1 AND machine_id=$2
 AND renewal_id=$3 AND base_revision=$4 AND expires_ms>$5`, r.id, machine, req.RenewalId, r.documentRevision, now.UnixMilli())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	}
	return scheduleClaudeRenewal(ctx, tx, r.id, req.GetSessionDocument())
}

// Only the due time is stored outside the vault. Zero means this grant
// cannot be refreshed. A null schedule is backfilled on the first sweep.
func scheduleClaudeRenewal(ctx context.Context, tx *store.Tx, id string, material []byte) error {
	doc, ok := registryhome.Decode(material)
	if !ok || doc.Agent != "claude-acp" {
		return nil
	}
	session, _ := registryhome.ReadClaudeSession(doc.Files[registryhome.ClaudeProfile])
	var due int64
	if session.HasAccess() && session.RefreshToken != "" && session.ExpiresAt > 0 {
		due = max(int64(1), session.ExpiresAt-(2*time.Minute).Milliseconds())
	}
	_, err := tx.Exec(ctx, `UPDATE sign_ins SET renew_after_ms=$1 WHERE id=$2`, due, id)
	return err
}
