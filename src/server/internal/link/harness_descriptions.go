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
	return command.GetDescribeHarness(), nil
}
