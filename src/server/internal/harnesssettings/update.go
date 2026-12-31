package harnesssettings

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const updateTopic = "harness_update"

var (
	errNoUpdate = store.NewDomainError("No connected machine can update this harness.")
	errNoRetry  = store.NewDomainError("This machine cannot retry the update.")
)

func RecordUpdate(tx *store.Tx, id string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: updateTopic, Scope: id, Key: id, Change: store.Saved})
}

type updateMachine struct {
	ID, Name  string
	Inventory []byte
}

// bundleVersion is the version that the machine's agents had from Studio before this update. A program
// on the machine's own search path says nothing about it, so its version is not used.
func bundleVersion(ctx context.Context, tx *store.Tx, m updateMachine, harness string) (string, error) {
	var version string
	err := tx.QueryRow(ctx, `SELECT to_version FROM harness_updates WHERE machine_id=$1 AND harness=$2 AND state=2 AND to_version<>''
 ORDER BY started_at DESC LIMIT 1`, m.ID, harness).Scan(&version)
	if !errors.Is(err, pgx.ErrNoRows) {
		return version, err
	}
	var inventory linkv1.HarnessesFound
	if err = proto.Unmarshal(m.Inventory, &inventory); err != nil {
		return "", err
	}
	for _, row := range inventory.Harnesses {
		if row.Name == harness && row.GetPath() == "" {
			return row.GetVersion(), nil
		}
	}
	return "", nil
}

func installedVersion(data []byte, harness string) (string, error) {
	var inventory linkv1.HarnessesFound
	if err := proto.Unmarshal(data, &inventory); err != nil {
		return "", err
	}
	for _, row := range inventory.Harnesses {
		if row.Name == harness && row.GetVersion() != "" {
			return row.GetVersion(), nil
		}
	}
	return "", nil
}

func (s *Service) UpdateHarness(ctx context.Context, req *connect.Request[webv1.UpdateHarnessRequest]) (*connect.Response[webv1.UpdateHarnessResponse], error) {
	response := &webv1.UpdateHarnessResponse{}
	err := s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceUpdateHarnessProcedure, req.Msg, response, func(ctx context.Context, tx *store.Tx) error {
		harness := req.Msg.Harness
		if harness == "opencode" || !slices.Contains(harnesses, harness) || s.options.CheckInstall == nil || s.options.Install == nil {
			return errNoUpdate
		}
		// Lock the machines in the same order as a pause before checking for an existing update.
		rows, err := tx.Query(ctx, `SELECT id,name,harnesses FROM machines WHERE approval='approved' AND runs_agents ORDER BY id FOR NO KEY UPDATE`)
		if err != nil {
			return err
		}
		machines, err := pgx.CollectRows(rows, pgx.RowToStructByPos[updateMachine])
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT update_id FROM harness_updates WHERE harness=$1 AND state=1 LIMIT 1`, harness).Scan(&response.UpdateId)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id, err := store.NewID()
		if err != nil {
			return err
		}
		found := false
		for _, m := range machines {
			if err = s.options.CheckInstall(ctx, tx, m.ID, harness, true); connect.CodeOf(err) == connect.CodeFailedPrecondition {
				continue
			} else if err != nil {
				return err
			}
			version, err := installedVersion(m.Inventory, harness)
			if err != nil {
				return err
			}
			if version == "" {
				continue
			}
			if version, err = bundleVersion(ctx, tx, m, harness); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO harness_updates(update_id,harness,machine_id,machine_name,from_version,started_at)
      VALUES($1,$2,$3,$4,$5,clock_timestamp())`, id, harness, m.ID, m.Name, version); err != nil {
				return err
			}
			if err = s.queueUpdate(ctx, tx, id, m.ID, harness); err != nil {
				return err
			}
			found = true
		}
		if !found {
			return errNoUpdate
		}
		response.UpdateId = id
		return RecordUpdate(tx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) queueUpdate(ctx context.Context, tx *store.Tx, id, machine, harness string) error {
	var refused bool
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		command, err := s.options.Install(ctx, child, machine, harness, "")
		if err != nil {
			refused = true
			return err
		}
		if _, err = child.Exec(ctx, `INSERT INTO harness_installs(id,machine_id,harness) VALUES ($1,$2,$3)`, command, machine, harness); err != nil {
			return err
		}
		_, err = child.Exec(ctx, `UPDATE harness_updates SET command_id=$3 WHERE update_id=$1 AND machine_id=$2`, id, machine, command)
		return err
	})
	if !refused || ctx.Err() != nil || store.Retryable(err) {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE harness_updates SET state=3,ended_at=clock_timestamp() WHERE update_id=$1 AND machine_id=$2`, id, machine)
	return err
}

func (s *Service) RetryHarnessUpdate(ctx context.Context, req *connect.Request[webv1.RetryHarnessUpdateRequest]) (*connect.Response[webv1.RetryHarnessUpdateResponse], error) {
	response := &webv1.RetryHarnessUpdateResponse{}
	err := s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceRetryHarnessUpdateProcedure, req.Msg, response, func(ctx context.Context, tx *store.Tx) error {
		id, machine := req.Msg.UpdateId, req.Msg.RunnerId
		var harness string
		err := tx.QueryRow(ctx, `SELECT harness FROM harness_updates WHERE update_id=$1 AND machine_id=$2 AND state=3`, id, machine).Scan(&harness)
		if errors.Is(err, pgx.ErrNoRows) || s.options.CheckInstall == nil || s.options.Install == nil {
			return errNoRetry
		}
		if err != nil {
			return err
		}
		if err = s.options.CheckInstall(ctx, tx, machine, harness, true); connect.CodeOf(err) == connect.CodeFailedPrecondition {
			return errNoRetry
		} else if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE harness_updates SET state=1,step=1,command_id=NULL,started_at=clock_timestamp(),downloaded_at=NULL,
   bundle_since=NULL,models_checked_at=NULL,ended_at=NULL,download_percent=NULL,to_version='',agents_total=0,agents_restarted=0
   WHERE update_id=$1 AND machine_id=$2 AND state=3 AND NOT EXISTS
    (SELECT 1 FROM harness_updates WHERE harness=$3 AND state=1 AND update_id<>$1)`, id, machine, harness)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNoRetry
		}
		if err = s.queueUpdate(ctx, tx, id, machine, harness); err != nil {
			return err
		}
		return RecordUpdate(tx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func timestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func readUpdate(ctx context.Context, tx *store.ReadTx, id string) (*webv1.FollowHarnessUpdateResponse, error) {
	rows, err := tx.Query(ctx, `SELECT machine_id,machine_name,state,step,from_version,to_version,started_at,downloaded_at,
 models_checked_at,ended_at,download_percent,agents_total,agents_restarted,statement_timestamp()
 FROM harness_updates WHERE update_id=$1 ORDER BY lower(machine_name), machine_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	response := &webv1.FollowHarnessUpdateResponse{}
	for rows.Next() {
		m := &webv1.HarnessMachineUpdate{}
		var started, downloaded, checked, ended, now *time.Time
		var state, step int32
		if err = rows.Scan(&m.RunnerId, &m.MachineName, &state, &step, &m.FromVersion, &m.ToVersion, &started, &downloaded, &checked, &ended, &m.DownloadPercent, &m.AgentsTotal, &m.AgentsRestarted, &now); err != nil {
			return nil, err
		}
		m.State, m.Step = webv1.HarnessUpdateState(state), webv1.HarnessUpdateStep(step)
		m.StartedAt, m.DownloadedAt, m.ModelsCheckedAt, m.EndedAt = timestamp(started), timestamp(downloaded), timestamp(checked), timestamp(ended)
		response.ServerTime = timestamp(now)
		response.Machines = append(response.Machines, m)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(response.Machines) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("The update was not found."))
	}
	return response, nil
}

func (s *Service) FollowHarnessUpdate(ctx context.Context, req *connect.Request[webv1.FollowHarnessUpdateRequest], stream *connect.ServerStream[webv1.FollowHarnessUpdateResponse]) error {
	id := req.Msg.UpdateId
	if len(id) != 36 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The update identifier is invalid."))
	}
	return serveWatch(ctx, s, updateTopic, id, func(ctx context.Context, tx *store.ReadTx) (*webv1.FollowHarnessUpdateResponse, error) {
		return readUpdate(ctx, tx, id)
	}, func(ctx context.Context, msg watch.Message[*webv1.FollowHarnessUpdateResponse]) error {
		var response *webv1.FollowHarnessUpdateResponse
		if msg.Snapshot != nil {
			response = msg.Snapshot.Records[0]
		} else if msg.Saved != nil {
			response = *msg.Saved
		} else {
			return nil
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
}
