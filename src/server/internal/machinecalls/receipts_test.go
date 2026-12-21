package machinecalls

import (
	"errors"
	"net/http"
	"regexp"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

var lowercaseUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// A changing call requires Lgtm-Request-Key. The same request under the same key gets the call
// identifier of its receipt, so the machine answers it from its record; another request under the
// key is refused.
func TestReceiptKeepsTheCallIdentifier(t *testing.T) {
	t.Parallel()
	receipts := NewReceipts(migrated.NewStore(t, "machinecalls_receipts"))
	header := func(keys ...string) http.Header {
		h := http.Header{}
		for _, key := range keys {
			h.Add("Lgtm-Request-Key", key)
		}
		return h
	}
	commit := &lgtmv1.CommitChangesRequest{Checkout: &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: "a1"}}, Message: "one"}
	const procedure = "/lgtm.v1.GitService/CommitChanges"

	first, err := receipts.CallID(t.Context(), header("k1"), procedure, commit)
	if err != nil || !lowercaseUUID.MatchString(first) {
		t.Fatalf("The first call got %q and %v, want a new lowercase identifier.", first, err)
	}
	again, err := receipts.CallID(t.Context(), header("k1"), procedure, commit)
	if err != nil || again != first {
		t.Fatalf("The repeated call got %q and %v, want the receipt's identifier %q.", again, err, first)
	}
	other, err := receipts.CallID(t.Context(), header("k2"), procedure, commit)
	if err != nil || other == first {
		t.Fatalf("A new key got %q and %v, want a new identifier.", other, err)
	}

	changed := &lgtmv1.CommitChangesRequest{Checkout: commit.Checkout, Message: "two"}
	_, err = receipts.CallID(t.Context(), header("k1"), procedure, changed)
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeAlreadyExists {
		t.Fatalf("Another request under a used key got %v, want already_exists.", err)
	}
	for _, h := range []http.Header{header(), header(""), header("a", "b")} {
		_, err = receipts.CallID(t.Context(), h, procedure, commit)
		if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
			t.Fatalf("A call without one request key got %v, want invalid_argument.", err)
		}
	}
}
