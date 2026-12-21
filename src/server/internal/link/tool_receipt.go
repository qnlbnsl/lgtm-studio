package link

import (
	"context"
	"crypto/sha256"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// SaveToolReceipt records the final answer in the same transaction as its effects.
// A deferred drawing call does this after the preview returns.
func SaveToolReceipt(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest, hash []byte, reply *linkv1.CallToolResponse) error {
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(reply)
	if err != nil {
		return err
	}
	// Link refuses every call of an earlier start, so its receipts are no longer needed.
	if _, err := tx.Exec(ctx, "DELETE FROM tool_call_receipts WHERE agent_id = $1 AND start_id <> $2",
		req.GetAgentId(), req.GetStartId()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO tool_call_receipts (agent_id, start_id, call_id, request_sha256, reply) VALUES ($1, $2, $3, $4, $5)`,
		req.GetAgentId(), req.GetStartId(), req.GetCallId(), hash, encoded); err != nil {
		return err
	}
	return nil
}

// ToolRequestHash is the SHA-256 of the call's agent, start, call identifier and tool request. The
// run is left out, because Link checks it, and a repeated call of the same start keeps its run.
func ToolRequestHash(req *linkv1.CallToolRequest) ([]byte, error) {
	key := &linkv1.CallToolRequest{AgentId: req.GetAgentId(), StartId: req.GetStartId(), CallId: req.GetCallId(), Tool: req.GetTool()}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(key)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}
