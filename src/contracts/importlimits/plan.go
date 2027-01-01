package importlimits

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"unicode"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	PlanVersion    = 1
	InventoryBytes = 32 << 20
	PlanBytes      = 32 << 20
)

// ValidOperation checks the transfer envelope. The assigned runner interprets its payload.
func ValidOperation(op *link.ImportOperation) bool {
	if op.GetVersion() != PlanVersion || op.LeaseGeneration == 0 || op.InventorySize == 0 || op.InventorySize > InventoryBytes || len(op.InventorySha256) != sha256.Size || len(op.ProtoReflect().GetUnknown()) != 0 {
		return false
	}
	if op.Review && op.Drawing || op.Apply && !op.Drawing || op.CheckoutGeneration == 0 || op.ExpiresUnixMs <= 0 || len(op.Prerequisites) > 1024 {
		return false
	}
	for _, sum := range op.Prerequisites {
		if len(sum) != sha256.Size {
			return false
		}
	}
	for _, id := range []string{op.ProjectId, op.AttemptId, op.RunnerId, op.AssignmentId, op.OperationId, op.ScopeRevision, op.SourceCommit} {
		if id == "" || len(id) > 256 || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func MatchesInventory(op *link.ImportOperation, data []byte) bool {
	if !ValidOperation(op) || uint64(len(data)) != op.InventorySize {
		return false
	}
	sum := sha256.Sum256(data)
	return bytes.Equal(sum[:], op.InventorySha256)
}

func MatchesPlan(op *link.ImportOperation, receipt *link.ImportReceipt, data []byte) bool {
	if !ValidOperation(op) || !proto.Equal(op, receipt.GetOperation()) || len(data) == 0 || len(data) > PlanBytes || uint64(len(data)) != receipt.PlanSize || len(receipt.ProtoReflect().GetUnknown()) != 0 {
		return false
	}
	sum := sha256.Sum256(data)
	return bytes.Equal(sum[:], receipt.PlanSha256)
}
