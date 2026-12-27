package harnesssettings

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const installTopic = "harness_install"
const installOutputLimit = 64 << 10

var errInstallEnded = errors.New("The installation ended.")

func recordInstall(tx *store.Tx, id string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: installTopic, Scope: id, Key: id, Change: store.Saved})
}

// ApplyInstallOutput appends an admitted report under the machine lock. The link sends the
// machine and harness pair, which has at most one dispatched installation awaiting settlement.
func ApplyInstallOutput(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
	report := event.GetHarnessInstallOutput()
	var id string
	err := tx.QueryRow(ctx, `
UPDATE harness_installs AS i
SET output = i.output || substring($3::bytea for $4 - octet_length(i.output))
FROM link_commands AS c
WHERE c.id = i.id AND c.dispatched AND c.outcome IS NULL
  AND c.expires_at > clock_timestamp()
  AND i.machine_id = $1 AND i.harness = $2 AND i.state = 1 AND octet_length(i.output) < $4
RETURNING i.id`, machine, report.GetHarness(), report.GetOutput(), installOutputLimit).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordInstall(tx, id)
}

// SettleInstall records whether the completed command's rescan found the harness. A description
// may say that the owner is signed out even when the pinned executable installed successfully.
func SettleInstall(ctx context.Context, tx *store.Tx, result link.Settlement) error {
	description := result.Command.GetDescribeHarness()
	if !description.GetInstall() {
		return nil
	}
	state := webv1.HarnessInstallState_HARNESS_INSTALL_STATE_FAILED
	if result.Outcome == link.OutcomeDone {
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT harnesses FROM machines WHERE id = $1", result.MachineID).Scan(&data); err != nil {
			return err
		}
		var inventory linkv1.HarnessesFound
		if err := proto.Unmarshal(data, &inventory); err != nil {
			return err
		}
		for _, harness := range inventory.GetHarnesses() {
			if harness.GetName() == description.GetHarness() && harness.GetVersion() != "" {
				state = webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED
				break
			}
		}
	}
	id := result.Command.GetId()
	if description.Harness == "opencode" && state == webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED {
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT result FROM harness_choices WHERE machine_id=$1 AND harness='opencode' AND describe_command_id=$2`, result.MachineID, id).Scan(&raw)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var choice webv1.HarnessChoice
		if proto.Unmarshal(raw, &choice) != nil || !choice.GetDescription().GetSignedIn() {
			state = webv1.HarnessInstallState_HARNESS_INSTALL_STATE_FAILED
		}
	}
	tag, err := tx.Exec(ctx, "UPDATE harness_installs SET state = $2 WHERE id = $1 AND state = 1", id, int16(state))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordInstall(tx, id)
}

func readInstall(ctx context.Context, tx *store.ReadTx, id string) (*webv1.FollowHarnessInstallResponse, error) {
	response := &webv1.FollowHarnessInstallResponse{}
	var state int16
	err := tx.QueryRow(ctx, "SELECT state, output FROM harness_installs WHERE id = $1", id).Scan(&state, &response.Output)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("The installation was not found."))
	}
	response.State = webv1.HarnessInstallState(state)
	return response, err
}

func (s *Service) FollowHarnessInstall(ctx context.Context, req *connect.Request[webv1.FollowHarnessInstallRequest], stream *connect.ServerStream[webv1.FollowHarnessInstallResponse]) error {
	id := req.Msg.GetInstallId()
	if len(id) != 36 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The installation identifier is invalid."))
	}
	return serveWatch(ctx, s, installTopic, id, func(ctx context.Context, tx *store.ReadTx) (*webv1.FollowHarnessInstallResponse, error) {
		return readInstall(ctx, tx, id)
	}, func(ctx context.Context, msg watch.Message[*webv1.FollowHarnessInstallResponse]) error {
		var response *webv1.FollowHarnessInstallResponse
		if msg.Snapshot != nil {
			response = msg.Snapshot.Records[0]
		} else if msg.Saved != nil {
			response = *msg.Saved
		} else {
			return nil
		}
		if err := transport.Send(ctx, func() error { return stream.Send(response) }); err != nil {
			return err
		}
		if response.GetState() != webv1.HarnessInstallState_HARNESS_INSTALL_STATE_RUNNING {
			return errInstallEnded
		}
		return nil
	})
}
