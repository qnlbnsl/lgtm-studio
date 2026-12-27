package modelpolicy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func CheckRunner(ctx context.Context, q Querier, machine string, generation bool) error {
	var start, text uint32
	if err := q.QueryRow(ctx, `SELECT start_agent_policy_version,generate_text_policy_version FROM link_connections WHERE machine_id=$1`, machine).Scan(&start, &text); err != nil {
		return noConnection(err)
	}
	if generation {
		if text < 2 {
			return ErrAssignment
		}
		return nil
	}
	if start < 1 {
		return ErrAssignment
	}
	return nil
}

// Version 2 accepts the harness default only. Never drop the owner's explicit
// options to make an older runner accept a start.
func CheckOwnerOptions(ctx context.Context, q Querier, machine string, explicit bool) error {
	var version uint32
	if err := q.QueryRow(ctx, "SELECT start_agent_policy_version FROM link_connections WHERE machine_id=$1", machine).Scan(&version); err != nil {
		return noConnection(err)
	}
	if version < 2 || explicit && version < 3 {
		return ErrAssignment
	}
	return nil
}

// noConnection refuses a machine without a connection. An error of the database stays what it is.
func noConnection(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssignment
	}
	return err
}

func checkRunnerFacts(data []byte, generation bool) error {
	f := &linkv1.Hello{}
	if proto.Unmarshal(data, f) != nil {
		return ErrAssignment
	}
	version := f.StartAgentModelPolicyVersion
	if generation {
		if f.GenerateTextModelPolicyVersion < 2 {
			return ErrAssignment
		}
		return nil
	}
	if version < 1 {
		return ErrAssignment
	}
	return nil
}
