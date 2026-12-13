package link

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// PendingHarnessDescription reads the command for a report from the same machine and harness.
// A command that settles loses its payload.
func PendingHarnessDescription(ctx context.Context, tx *store.Tx, machineID, harness, commandID string) (*linkv1.DescribeHarness, error) {
	var payload []byte
	err := tx.QueryRow(ctx, `
SELECT payload FROM link_commands
WHERE id = $1 AND machine_id = $2 AND action = 'describe_harness' AND outcome IS NULL`, commandID, machineID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var command linkv1.Command
	if proto.Unmarshal(payload, &command) != nil || command.GetDescribeHarness().GetHarness() != harness {
		return nil, nil
	}
	cmd := command.GetDescribeHarness()
	if cmd.GetSignInId() != "" && cmd.RegistryId == "" && cmd.AccountRevision == 0 {
		// A native account check can still be in flight when its token is
		// replaced. Its result cannot identify the new account or its models.
		var superseded bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM sign_ins s JOIN link_commands c ON c.id=$1
			WHERE s.id=$2 AND s.registry_id='' AND c.created_at<s.secret_changed_at
		)`, commandID, cmd.GetSignInId()).Scan(&superseded)
		if err != nil || superseded {
			return nil, err
		}
	}
	return cmd, nil
}

// CurrentRegistryCheck verifies both the account check and its follow-up profile
// before usage and sign-in records can change. Lock the machine's account row
// through both writes so a concurrent renewal cannot overtake the report.
func CurrentRegistryCheck(ctx context.Context, tx *store.Tx, machineID, commandID string, cmd *linkv1.DescribeHarness, revision uint64) (bool, error) {
	var current bool
	err := tx.QueryRow(ctx, `SELECT true FROM sign_ins s
JOIN sign_in_machines m ON m.sign_in_id=s.id
JOIN machines host ON host.id=m.machine_id AND host.approval='approved' AND host.runs_agents
JOIN link_commands c ON c.id=m.registry_check_id AND c.machine_id=m.machine_id
WHERE s.id=$1 AND s.harness=$2 AND s.enabled AND s.registry_id<>''
  AND m.machine_id=$3 AND c.id=$4 AND c.outcome IS NULL AND c.expires_at>now()
  AND m.session_revision=$5 AND s.document_revision=$5 AND m.state<>'signed_out'
  AND (s.registry_id=$6 OR ($6='' AND m.state='works'))
FOR NO KEY UPDATE OF m`, cmd.GetSignInId(), cmd.Harness, machineID, commandID, revision, cmd.RegistryId).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return current, err
}
