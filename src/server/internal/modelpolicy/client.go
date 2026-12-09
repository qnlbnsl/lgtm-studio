package modelpolicy

import (
	"context"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func CheckClient(ctx context.Context, q Querier, machine string, generation bool) error {
	var start, text uint32
	if err := q.QueryRow(ctx, `SELECT start_agent_policy_version,generate_text_policy_version FROM link_connections WHERE machine_id=$1`, machine).Scan(&start, &text); err != nil {
		return ErrAssignment
	}
	if generation {
		start = text
	}
	if start < 1 {
		return ErrAssignment
	}
	return nil
}

func checkClientFacts(data []byte, generation bool) error {
	f := &linkv1.Hello{}
	if proto.Unmarshal(data, f) != nil {
		return ErrAssignment
	}
	version := f.StartAgentModelPolicyVersion
	if generation {
		version = f.GenerateTextModelPolicyVersion
	}
	if version < 1 {
		return ErrAssignment
	}
	return nil
}
