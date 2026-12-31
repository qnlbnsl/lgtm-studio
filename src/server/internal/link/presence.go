package link

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	ErrUnknownMachine = store.NewDomainError("The server does not know this machine. Join it again.")
	ErrNotCurrent     = store.NewDomainError("The stream is no longer current.")
	ErrInvalidMessage = store.NewDomainError("The link message broke a rule of the contract.")
)

type State struct {
	store         *store.Store
	registry      *machines.Registry
	hub           *Hub
	afterLock     func(context.Context, string)
	activeWorkers func(context.Context, *store.Tx, string) (uint32, error)

	failedRequestLifetime time.Duration

	commandSettled       map[CommandKind]func(context.Context, *store.Tx, Settlement) error
	reportApplied        map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error
	getStartInstructions StartInstructionsHandler
	callTool             CallToolHandler
	gitRemoteReady       func(machineID, streamID string) bool
	commandPolicy        func(context.Context, *store.Tx, string, *linkv1.Command) (bool, error)
	// lifecycleHooks holds one block per registration in order, with the routes that block registered.
	lifecycleHooks []PartHooks
	// sealed freezes registration after the startup check of the owner set.
	sealed bool
}

// SetActiveWorkers supplies the count used to pace new starts.
func (s *State) SetActiveWorkers(count func(context.Context, *store.Tx, string) (uint32, error)) {
	s.activeWorkers = count
}

// SetCommandPolicy installs the last policy check under the machine lock before transport.
// A false result settles the stored command as failed without sending executable text.
func (s *State) SetCommandPolicy(check func(context.Context, *store.Tx, string, *linkv1.Command) (bool, error)) {
	s.commandPolicy = check
}

// SetGitRemoteReady connects the outbox to the capability of the machine's service stream.
func (s *State) SetGitRemoteReady(ready func(machineID, streamID string) bool) {
	s.gitRemoteReady = ready
}

func (s *State) canSendGitRemote(machineID, streamID string) bool {
	return s.gitRemoteReady != nil && s.gitRemoteReady(machineID, streamID)
}

type Stream struct {
	ID                string
	Generation        int64
	Standing          machines.Machine
	Mark              uint64
	previousMark      uint64
	replayThrough     uint64
	reset             bool
	firstFramePending bool
	ServerTime        time.Time
	ConnectionToken   string
}

func NewState(s *store.Store, r *machines.Registry, h *Hub) *State {
	return &State{
		store:                 s,
		registry:              r,
		hub:                   h,
		failedRequestLifetime: 10 * time.Minute,
		commandSettled:        make(map[CommandKind]func(context.Context, *store.Tx, Settlement) error),
		reportApplied:         make(map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error),
	}
}

func (s *State) BecomeCurrent(ctx context.Context, machineID, streamID, address string, announcement RunAnnouncement) (Stream, error) {
	var stream Stream
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		ctx = withFeedRefresh(ctx)
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if err == machines.ErrNoMachine {
			return ErrUnknownMachine
		}
		if err != nil {
			return err
		}
		s.locked(ctx, machineID)
		run, err := classifyRun(ctx, tx, machineID, announcement)
		if err != nil {
			return err
		}
		stream = Stream{
			ID: streamID, Standing: machine, Mark: max(uint64(run.mark), announcement.AcknowledgedEventNumber),
			previousMark: uint64(run.mark), replayThrough: uint64(run.replayThrough),
		}
		if machine.Approval == machines.ApprovalApproved {
			var token [32]byte
			rand.Read(token[:])
			stream.ConnectionToken = base64.RawURLEncoding.EncodeToString(token[:])
		}
		err = tx.QueryRow(ctx, `
INSERT INTO link_machines (machine_id, stream_generation, admitted_run_id, event_mark) VALUES ($1, 1, $2, $3)
ON CONFLICT (machine_id) DO UPDATE SET
    stream_generation = link_machines.stream_generation + 1, admitted_run_id = EXCLUDED.admitted_run_id,
    event_mark = EXCLUDED.event_mark
RETURNING stream_generation, clock_timestamp()`, machineID, announcement.ID, int64(stream.Mark)).
			Scan(&stream.Generation, &stream.ServerTime)
		if err != nil {
			return err
		}
		if run.unseen {
			if _, err := tx.Exec(ctx, `
INSERT INTO link_runs (machine_id, run_id, replay_through) VALUES ($1, $2, $3)`,
				machineID, announcement.ID, run.replayThrough); err != nil {
				return err
			}
		}
		// Only an inventory above both sides' last numbers can describe this connection.
		freshReportAfter := max(announcement.LastEventNumber, stream.Mark)
		_, err = tx.Exec(ctx, `
INSERT INTO link_connections (machine_id, stream_id, generation, connected_at, last_heard_at, address, fresh_report_after)
VALUES ($1, $2, $3, $4, $4, $5, $6)
ON CONFLICT (machine_id) DO UPDATE SET
    stream_id = EXCLUDED.stream_id, generation = EXCLUDED.generation,
    connected_at = EXCLUDED.connected_at, last_heard_at = EXCLUDED.last_heard_at,
    address = EXCLUDED.address, cpu_percent = NULL, memory_percent = NULL, load_at = NULL, disk_pressure_percent=NULL, reserved_threads=0, worker_cores=0, resource_window=2,
    facts_received = false, harnesses_received = false,
    fresh_report_after = EXCLUDED.fresh_report_after,
    agent_starts_received = false, repository_root_received = false`,
			machineID, streamID, stream.Generation, stream.ServerTime, address, int64(freshReportAfter))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE link_connections SET start_agent_policy_version=$2,generate_text_policy_version=$3 WHERE machine_id=$1`, machineID, announcement.StartAgentPolicyVersion, announcement.GenerateTextPolicyVersion); err != nil {
			return err
		}
		stream.reset, err = s.reconcileHistory(ctx, tx, machineID, stream.Mark, run, announcement)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
UPDATE link_machines
SET history_first_frame_pending = history_first_frame_pending OR $2
WHERE machine_id = $1
RETURNING history_first_frame_pending`, machineID, stream.reset).Scan(&stream.firstFramePending); err != nil {
			return err
		}
		ready := stream.Mark >= stream.replayThrough
		if err := s.dispatchAdmission(ctx, tx, Admission{
			ServerRestored: stream.Mark > stream.previousMark,
			MachineID:      machineID, StreamID: streamID, RunID: announcement.ID,
			FirstEventNumber: announcement.FirstEventNumber, Ready: ready,
		}); err != nil {
			return err
		}
		if ready {
			promotion, err := readRunPromotion(ctx, tx, machineID, stream.Mark)
			if err != nil {
				return err
			}
			if err := s.promoteRun(ctx, tx, promotion); err != nil {
				return err
			}
		}
		return s.registry.Touch(ctx, tx, machineID)
	})
	if err != nil {
		return Stream{}, err
	}
	return stream, nil
}

func (s *State) clearFirstFrameWait(ctx context.Context, machineID, streamID string) error {
	return s.writeStream(ctx, machineID, streamID, 0, func(ctx context.Context, tx *store.Tx, _ machines.Machine) error {
		_, err := tx.Exec(ctx, `UPDATE link_machines SET history_first_frame_pending = false WHERE machine_id = $1`, machineID)
		return err
	})
}

func (s *State) CheckCurrent(ctx context.Context, machineID, streamID string) (machines.Approval, error) {
	var approval machines.Approval
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		machine, err := s.registry.Get(ctx, tx, machineID)
		if err == machines.ErrNoMachine {
			return ErrUnknownMachine
		}
		if err != nil {
			return err
		}
		if err := checkCurrentStream(ctx, tx, machineID, streamID); err != nil {
			return err
		}
		approval = machine.Approval
		return nil
	})
	if err != nil {
		return "", err
	}
	return approval, nil
}

func (s *State) noteWelcome(ctx context.Context, machineID, streamID string) error {
	return s.writeStream(ctx, machineID, streamID, 0, func(ctx context.Context, tx *store.Tx, _ machines.Machine) error {
		return s.registry.Touch(ctx, tx, machineID)
	})
}

func checkCurrentStream(ctx context.Context, q machines.Querier, machineID, streamID string) error {
	var current bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM link_connections WHERE machine_id = $1 AND stream_id = $2)`, machineID, streamID).Scan(&current); err != nil {
		return err
	}
	if !current {
		return ErrNotCurrent
	}
	return nil
}

// Heartbeat records presence and reports approval from the same locked snapshot.
func (s *State) Heartbeat(ctx context.Context, machineID, streamID string, hb *linkv1.Heartbeat) (bool, error) {
	var approved bool
	err := s.writeStream(ctx, machineID, streamID, 0, func(ctx context.Context, tx *store.Tx, machine machines.Machine) error {
		approved = machine.Approval == machines.ApprovalApproved
		if hb == nil || hb.GetCpuPercent() > 100 || hb.GetMemoryPercent() > 100 || hb.GetDiskPressurePercent() > 100 || hb.GetReservedThreads() > 65536 || hb.GetWorkerCores() > 65536 {
			return ErrInvalidMessage
		}
		pressure := machines.Pressure{CPU: hb.CpuPercent, Memory: hb.MemoryPercent, Disk: hb.DiskPressurePercent}
		var active uint32
		if s.activeWorkers != nil && hb.CpuPercent != nil && hb.MemoryPercent != nil {
			count, err := s.activeWorkers(ctx, tx, machineID)
			if err != nil {
				return err
			}
			active = count
			if err := tx.QueryRow(ctx, "SELECT resource_window FROM link_connections WHERE machine_id=$1", machineID).Scan(&pressure.Window); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
UPDATE link_connections SET cpu_percent = $2, memory_percent = $3, last_heard_at = clock_timestamp(), load_at = $4,
 disk_pressure_percent=$5, reserved_threads=$6, resource_window=$7, worker_cores=$8
WHERE machine_id = $1`, machineID, hb.CpuPercent, hb.MemoryPercent, time.Now(), hb.DiskPressurePercent, hb.ReservedThreads, pressure.Next(machine.ResourceUsage, active), hb.WorkerCores)
		if err != nil {
			return err
		}
		return s.registry.Touch(ctx, tx, machineID)
	})
	return approved, err
}

func (s *State) Disconnect(ctx context.Context, machineID, streamID string) (bool, error) {
	var changed bool
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := s.registry.TryLock(ctx, tx, machineID)
		if err == machines.ErrNoMachine {
			return nil
		}
		if err != nil {
			return err
		}
		s.locked(ctx, machineID)
		var heardAt time.Time
		var address string
		err = tx.QueryRow(ctx, `
DELETE FROM link_connections WHERE machine_id = $1 AND stream_id = $2
RETURNING last_heard_at, address`, machineID, streamID).Scan(&heardAt, &address)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.registry.NoteSeen(ctx, tx, machineID, heardAt, address); err != nil {
			return err
		}
		if err := s.dispatchStreamClosed(ctx, tx, machineID); err != nil {
			return err
		}
		changed = true
		return s.registry.Touch(ctx, tx, machineID)
	})
	return err == nil && changed, err
}

func (s *State) ClearConnections(ctx context.Context) error {
	type connection struct{ machineID, streamID string }
	var stale []connection
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT machine_id, stream_id FROM link_connections ORDER BY machine_id`)
		if err != nil {
			return err
		}
		stale, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (connection, error) {
			var c connection
			err := row.Scan(&c.machineID, &c.streamID)
			return c, err
		})
		return err
	})
	if err != nil {
		return err
	}
	for _, c := range stale {
		if _, err := s.Disconnect(ctx, c.machineID, c.streamID); err != nil {
			return err
		}
	}
	return nil
}

func (s *State) Presence(ctx context.Context, q machines.Querier, ids []string) (map[string]machines.Presence, error) {
	out := make(map[string]machines.Presence)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
SELECT m.machine_id, COALESCE(c.stream_id, ''), COALESCE(c.generation, 0),
       c.connected_at, c.last_heard_at, COALESCE(c.address, ''), c.cpu_percent, c.memory_percent, c.load_at,c.disk_pressure_percent,COALESCE(c.reserved_threads,0),COALESCE(c.worker_cores,0),
       COALESCE(c.facts_received, false), COALESCE(c.harnesses_received, false)
FROM link_machines m
LEFT JOIN link_connections c ON c.machine_id = m.machine_id
WHERE m.machine_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	watching := machines.WatchingPresence(ctx)
	for rows.Next() {
		var id string
		var p machines.Presence
		var connectedAt, lastHeardAt *time.Time
		if err := rows.Scan(&id, &p.StreamID, &p.Generation, &connectedAt, &lastHeardAt, &p.Address,
			&p.CPUPercent, &p.MemoryPercent, &p.LoadAt, &p.DiskPressurePercent, &p.ReservedThreads, &p.WorkerCores, &p.FactsReceived, &p.HarnessesReceived); err != nil {
			return nil, err
		}
		if p.StreamID != "" {
			p.ConnectedAt, p.LastHeardAt = *connectedAt, *lastHeardAt
			p.Held = s.hub.holds(id, p.StreamID, watching)
		}
		out[id] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if watching {
		if err := loadFailedRequests(ctx, q, ids, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *State) Forget(ctx context.Context, tx *store.Tx, machineID string) error {
	ctx = withFeedRefresh(ctx)
	commands, err := readCommandsToSettle(ctx, tx, `
WHERE machine_id = $1 AND outcome IS NULL
ORDER BY seq`, machineID)
	if err != nil {
		return err
	}
	for _, command := range commands {
		if err := s.finishCommand(ctx, tx, machineID, command, OutcomeRemoved, nil, ""); err != nil {
			return err
		}
	}
	if err := s.dispatchRemoval(ctx, tx, machineID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE link_commands SET failed_request_until = NULL
WHERE machine_id = $1 AND failed_request_until IS NOT NULL`, machineID); err != nil {
		return err
	}
	var streamID string
	err = tx.QueryRow(ctx, `DELETE FROM link_connections WHERE machine_id = $1 RETURNING stream_id`, machineID).Scan(&streamID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM link_machines WHERE machine_id = $1`, machineID); err != nil {
		return err
	}
	s.hub.recordRemoval(machineID, streamID)
	return nil
}

// CurrentRepositoryRoot returns the root that the current welcomed connection reported fresh, or empty.
// The caller holds the machine lock in the same write.
func (s *State) CurrentRepositoryRoot(ctx context.Context, tx *store.Tx, machineID string) (string, error) {
	machine, err := s.registry.Get(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return "", ErrUnknownMachine
	}
	if err != nil {
		return "", err
	}
	if machine.Approval != machines.ApprovalApproved {
		return "", nil
	}
	var streamID string
	err = tx.QueryRow(ctx, `
SELECT stream_id FROM link_connections WHERE machine_id = $1 AND repository_root_received`, machineID).Scan(&streamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if s.hub == nil || !s.hub.Holds(machineID, streamID) {
		return "", nil
	}
	root := machine.RepositoryRoot()
	if !validRepositoryRoot(root) {
		return "", nil
	}
	return *root, nil
}

func (s *State) locked(ctx context.Context, machineID string) {
	if s.afterLock != nil {
		s.afterLock(ctx, machineID)
	}
}
