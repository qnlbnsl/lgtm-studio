package machinecalls

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// receiptOwner is the principal of the receipts, the one owner of the website, as AgentService has.
const receiptOwner = "owner"

// Receipts keeps a receipt for each changing call of the website under its Lgtm-Request-Key, by the
// rules of AgentService. The receipt holds the identifier of the machine call. A repeated request
// sends the machine the same identifier, and the machine answers it from its own record of the
// reply without running anything again.
type Receipts struct {
	store *store.Store
}

// NewReceipts creates the receipts of one server.
func NewReceipts(s *store.Store) *Receipts {
	return &Receipts{store: s}
}

// CallID returns the identifier of a changing call: a new one under a new key, and the receipt's
// identifier when the same request comes again under its key. A missing key gets
// `invalid_argument`, and another request under a used key gets `already_exists`.
func (r *Receipts) CallID(ctx context.Context, header http.Header, procedure string, request proto.Message) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	// An empty key would opt out of the receipt.
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequest)
	}
	// A request with no field set still has a fingerprint of its procedure.
	fingerprint = append([]byte{1}, fingerprint...)
	const version = 1
	reply, err := r.store.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: receiptOwner, Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, func(context.Context, *store.Tx) ([]byte, error) {
		id, err := store.NewID()
		return []byte(id), err
	})
	switch {
	case err == nil:
		return string(reply), nil
	case errors.Is(err, store.ErrInvalidRequestKey):
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return "", connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return "", connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	return "", publicerr.OrUnreachable(err)
}
